package merchantsettlementuc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// AcceptAuthoritativeRefund is for the authenticated Financial Core consumer,
// never for a merchant request or a public HTTP handler.
func (uc *UseCase) AcceptAuthoritativeRefund(ctx context.Context, event model.AuthoritativeMerchantRefund) error {
	const op = "merchantsettlementuc.UseCase.AcceptAuthoritativeRefund"
	ids := []string{event.EventID, event.RefundID, event.FinancialRefundRef, event.ReasonCode, event.CorrelationID}
	for _, id := range ids {
		if id == "" || id != strings.TrimSpace(id) || len(id) > maxAdjustmentKeyLength {
			return cerr.InvalidArgument(fmt.Errorf("%s: invalid refund identity", op))
		}
	}

	if event.ContractID.IsZero() || event.ExternalMerchantID.IsZero() || event.Revision <= 0 ||
		event.OccurredAt.IsZero() || strings.HasPrefix(event.RefundID, "late_settlement:") {
		return cerr.InvalidArgument(fmt.Errorf("%s: incomplete authoritative refund", op))
	}

	if _, err := model.AmountMinorInt64(event.RemainingGrossAmountMinor); err != nil {
		return cerr.InvalidArgument(fmt.Errorf("%s: remaining gross: %w", op, err))
	}

	now := uc.clock.Now().UTC()
	event.OccurredAt = event.OccurredAt.UTC().Truncate(time.Microsecond)
	event.CreatedAt, event.NextAttemptAt, event.AppliedAt = now, now, nil
	fingerprint, err := authoritativeRefundFingerprint(event)
	if err != nil {
		return err
	}

	event.Fingerprint = fingerprint

	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractQ := uc.contract.Tx(tx)
			contract, err := contractQ.LockByID(ctx, event.ContractID)
			if err != nil {
				return fmt.Errorf("%s: lock historical contract: %w", op, err)
			}

			planQ := uc.plan.Tx(tx)
			if _, err = planQ.LockByContractID(ctx, event.ContractID); err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return fmt.Errorf("%s: fence settlement execution: %w", op, err)
			}

			merchantQ := uc.merchantProfile.Tx(tx)
			merchant, err := merchantQ.GetByID(ctx, contract.MerchantProfileID)
			if err != nil {
				return fmt.Errorf("%s: locate contract merchant: %w", op, err)
			}

			if event.ExternalMerchantID != merchant.ExternalMerchantID || event.Currency != contract.Currency ||
				event.RemainingGrossAmountMinor >= contract.RequestedAmountMinor {
				return cerr.Conflict(fmt.Errorf("%s: refund does not match historical contract", op))
			}

			queueQ := uc.adjustment.Tx(tx)
			inserted, err := queueQ.InsertRefund(ctx, event)
			if err != nil {
				return fmt.Errorf("%s: persist refund event: %w", op, err)
			}

			if inserted {
				return nil
			}

			previous, err := queueQ.FindRefund(ctx, event)
			if err != nil {
				return fmt.Errorf("%s: find conflicting refund: %w", op, err)
			}

			if !bytes.Equal(previous.Fingerprint, event.Fingerprint) {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: refund identity was used with a different payload", op))
			}

			return nil
		})
	})
}

func authoritativeRefundFingerprint(event model.AuthoritativeMerchantRefund) ([]byte, error) {
	const op = "merchantsettlementuc.authoritativeRefundFingerprint"
	event.EventID, event.CorrelationID = "", ""
	event.CreatedAt, event.NextAttemptAt, event.AppliedAt = time.Time{}, time.Time{}, nil
	event.Fingerprint = nil
	data, err := json.Marshal(event)
	if err != nil {
		return nil, fmt.Errorf("%s: encode refund identity: %w", op, err)
	}

	digest := sha256.Sum256(data)
	return digest[:], nil
}

// ProcessAuthoritativeRefunds applies due per-contract revisions in producer
// sequence. Business and transport conflicts retain the durable event for retry.
func (uc *UseCase) ProcessAuthoritativeRefunds(ctx context.Context) error {
	const op = "merchantsettlementuc.UseCase.ProcessAuthoritativeRefunds"
	var work []model.AuthoritativeMerchantRefund
	now := uc.clock.Now().UTC()
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			queueQ := uc.adjustment.Tx(tx)
			var err error
			work, err = queueQ.DueRefunds(ctx, now, uc.settings.BatchSize)

			return err
		})
	})
	if err != nil {
		return fmt.Errorf("%s: read refund inbox: %w", op, err)
	}

	var jobsErr error
	for _, job := range work {
		err := uc.applyRefundEvent(ctx, job)
		if err == nil {
			continue
		}

		if !errors.Is(err, ErrSettlementInFlight) && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			jobsErr = errors.Join(jobsErr, fmt.Errorf("%s: apply queued refund: %w", op, err))
		}

		retryErr := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				queueQ := uc.adjustment.Tx(tx)
				return queueQ.MarkRefund(ctx, repo.MarkMerchantRefund{
					EventID: job.EventID, NextAttemptAt: now.Add(max(uc.settings.ReconcileDelay, time.Minute)),
				})
			})
		})
		if retryErr != nil {
			jobsErr = errors.Join(jobsErr, fmt.Errorf("%s: defer refund: %w", op, retryErr))
		}
	}

	return jobsErr
}

func (uc *UseCase) applyRefundEvent(ctx context.Context, job model.AuthoritativeMerchantRefund) error {
	const op = "merchantsettlementuc.UseCase.applyRefundEvent"
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractQ := uc.contract.Tx(tx)
			contract, err := contractQ.LockByID(ctx, job.ContractID)
			if err != nil {
				return fmt.Errorf("%s: lock contract before refund: %w", op, err)
			}

			queueQ := uc.adjustment.Tx(tx)
			current, err := queueQ.LockRefund(ctx, job.EventID)
			if err != nil {
				return fmt.Errorf("%s: lock refund event: %w", op, err)
			}

			if current.AppliedAt != nil {
				return nil
			}

			_, err = uc.adjustForRefundTx(ctx, tx, contract, refundRevision{
				ContractID: current.ContractID, RemainingGross: current.RemainingGrossAmountMinor,
				Key: current.RefundID, Reason: current.ReasonCode, AuthorityFingerprint: current.Fingerprint,
			})
			if err != nil {
				return err
			}

			now := uc.clock.Now().UTC()
			return queueQ.MarkRefund(ctx, repo.MarkMerchantRefund{EventID: current.EventID, NextAttemptAt: now, AppliedAt: &now})
		})
	})
}

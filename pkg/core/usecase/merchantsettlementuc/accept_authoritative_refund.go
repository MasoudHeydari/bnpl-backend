package merchantsettlementuc

import (
	"bytes"
	"context"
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

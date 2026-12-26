package merchantsettlementuc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ProcessRecoveries dispatches or reconciles durable recovery commands. Each
// command keeps its idempotency key across ambiguous results and lease expiry.
func (uc *UseCase) ProcessRecoveries(ctx context.Context) error {
	return uc.processRecoveries(ctx, false)
}

// ReconcileRecoveries observes previously claimed recovery operations without
// dispatching new financial recovery instructions.
func (uc *UseCase) ReconcileRecoveries(ctx context.Context) error {
	return uc.processRecoveries(ctx, true)
}

func (uc *UseCase) processRecoveries(ctx context.Context, observeOnly bool) error {
	const op = "merchantsettlementuc.UseCase.processRecoveries"
	var work []model.MerchantSettlementAdjustment
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			queueQ := uc.adjustment.Tx(tx)
			now := uc.clock.Now().UTC()
			var err error
			work, err = queueQ.ClaimRecoveries(ctx, repo.ClaimMerchantRecoveries{
				Now: now, LeaseUntil: now.Add(uc.settings.ClaimLease), Limit: uc.settings.BatchSize, ObserveOnly: observeOnly,
			})

			return err
		})
	})
	if err != nil {
		return fmt.Errorf("%s: claim queue: %w", op, err)
	}

	var jobsErr error
	for _, job := range work {
		dispatch := job.State == model.MerchantRecoveryPending
		if dispatch {
			authorized, err := uc.authorizeRecovery(ctx, job)
			if err != nil {
				jobsErr = errors.Join(jobsErr, fmt.Errorf("%s: authorize recovery: %w", op, err))
				continue
			}

			if !authorized {
				continue
			}
		}

		response := uc.observeRecovery(ctx, job, dispatch)
		err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				contractQ := uc.contract.Tx(tx)
				if _, err := contractQ.LockByID(ctx, job.ContractID); err != nil {
					return err
				}

				planQ := uc.plan.Tx(tx)
				if _, err := planQ.LockByID(ctx, job.PlanID); err != nil {
					return err
				}

				queueQ := uc.adjustment.Tx(tx)
				_, err := queueQ.ResolveRecovery(ctx, response)

				return err
			})
		})
		if err != nil {
			jobsErr = errors.Join(jobsErr, fmt.Errorf("%s: persist recovery outcome: %w", op, err))
		}
	}

	return jobsErr
}

func (uc *UseCase) authorizeRecovery(ctx context.Context, row model.MerchantSettlementAdjustment) (bool, error) {
	var authorized bool
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractQ := uc.contract.Tx(tx)
			if _, err := contractQ.LockByID(ctx, row.ContractID); err != nil {
				return err
			}

			planQ := uc.plan.Tx(tx)
			if _, err := planQ.LockByID(ctx, row.PlanID); err != nil {
				return err
			}

			queueQ := uc.adjustment.Tx(tx)
			now := uc.clock.Now().UTC()
			if err := queueQ.SuppressInvalidPendingRecoveries(ctx, row.PlanID, now); err != nil {
				return err
			}

			var err error
			authorized, err = queueQ.AuthorizeRecoveryDispatch(ctx, row.ID, row.ClaimGeneration, now)
			return err
		})
	})
	return authorized, err
}

func (uc *UseCase) observeRecovery(ctx context.Context, row model.MerchantSettlementAdjustment, dispatch bool) repo.ResolveMerchantRecovery {
	baseDelay := min(max(uc.settings.ReconcileDelay, time.Minute), time.Hour)
	baseDelay = min(baseDelay*(1<<min(max(row.ClaimGeneration-1, 0), 5)), time.Hour)
	result := repo.ResolveMerchantRecovery{
		ID: row.ID, ClaimGeneration: row.ClaimGeneration, State: row.State,
		FinancialAdjustmentID: row.FinancialAdjustmentID,
	}

	// The durable dispatch authorization reserves the economic operation.
	// After that boundary or ambiguous reply, retry only the observation. Without a
	// provider contract, a missing status is not proof that resending is safe.
	if !dispatch {
		if row.State == model.MerchantRecoveryPending {
			result.State = model.MerchantRecoveryUnresolved
		}

		observed, err := uc.recoveryStatus.GetRecoveryStatus(ctx, extmerchantsettlement.GetRecoveryStatusInput{
			AdjustmentID:   derefString(row.FinancialAdjustmentID),
			IdempotencyKey: row.FinancialIdempotencyKey,
		})
		now := uc.clock.Now().UTC()
		if err == nil && observed.Status != extmerchantsettlement.StatusUnknown && observed.Status != extmerchantsettlement.StatusNotFound {
			applyObservedRecovery(row, observed, now, &result)
		}

		return recoveryRetryAt(result, now, baseDelay)
	}

	now := uc.clock.Now().UTC()
	if !now.Before(row.NextAttemptAt) {
		// A later claim can still observe this reserved operation, but this
		// worker no longer owns its first dispatch window.
		result.State = model.MerchantRecoveryUnresolved

		return recoveryRetryAt(result, now, baseDelay)
	}

	amount, err := model.AmountMinorInt64(row.RecoveryDeltaAmountMinor)
	if err != nil {
		result.State = model.MerchantRecoveryManualReview
		return recoveryRetryAt(result, uc.clock.Now().UTC(), baseDelay)
	}

	response, err := uc.client.Adjust(ctx, extmerchantsettlement.AdjustInput{
		IdempotencyKey:         row.FinancialIdempotencyKey,
		SourceType:             AdjustmentSourceType,
		SourceID:               row.PlanID.String(),
		ExternalMerchantID:     row.ExternalMerchantID.String(),
		MerchantEntitlementID:  row.MerchantEntitlementID,
		Currency:               string(row.Currency),
		RecoverableAmountMinor: amount,
		ReasonCode:             row.ReasonCode,
	})
	result.State = model.MerchantRecoveryUnresolved
	if err == nil && response.Accepted && strings.TrimSpace(response.AdjustmentID) != "" && response.AdjustmentID == strings.TrimSpace(response.AdjustmentID) {
		result.State = model.MerchantRecoveryAccepted
		result.FinancialAdjustmentID = &response.AdjustmentID
	}

	return recoveryRetryAt(result, uc.clock.Now().UTC(), baseDelay)
}

func recoveryRetryAt(result repo.ResolveMerchantRecovery, now time.Time, delay time.Duration) repo.ResolveMerchantRecovery {
	result.Now = now
	result.NextAttemptAt = now.Add(delay)
	return result
}

func applyObservedRecovery(
	row model.MerchantSettlementAdjustment,
	observed extmerchantsettlement.GetRecoveryStatusResult,
	now time.Time,
	result *repo.ResolveMerchantRecovery,
) {
	if observed.AdjustmentID == "" || observed.AdjustmentID != strings.TrimSpace(observed.AdjustmentID) ||
		(row.FinancialAdjustmentID != nil && *row.FinancialAdjustmentID != observed.AdjustmentID) ||
		observed.IdempotencyKey != row.FinancialIdempotencyKey || observed.SourceType != AdjustmentSourceType ||
		observed.SourceID != row.PlanID.String() || observed.ExternalMerchantID != row.ExternalMerchantID.String() ||
		observed.MerchantEntitlementID != row.MerchantEntitlementID || observed.Currency != string(row.Currency) ||
		observed.RecoverableAmountMinor <= 0 || uint64(observed.RecoverableAmountMinor) != row.RecoveryDeltaAmountMinor {
		result.State = model.MerchantRecoveryManualReview
		return
	}

	switch observed.Status {
	case extmerchantsettlement.StatusAccepted:
		result.State = model.MerchantRecoveryAccepted

	case extmerchantsettlement.StatusSucceeded, extmerchantsettlement.StatusFailed, extmerchantsettlement.StatusCanceled:
		if observed.OccurredAt.IsZero() || observed.OccurredAt.Before(row.CreatedAt) ||
			observed.OccurredAt.After(now) || observed.ResultRef == "" ||
			observed.ResultRef != strings.TrimSpace(observed.ResultRef) {
			result.State = model.MerchantRecoveryManualReview
			return
		}

		switch {
		case observed.Status == extmerchantsettlement.StatusSucceeded && !observed.DefinitivelyNotRecovered:
			result.State = model.MerchantRecoverySucceeded

		case observed.Status != extmerchantsettlement.StatusSucceeded && observed.DefinitivelyNotRecovered:
			result.State = model.MerchantRecoveryFailed

		default:
			// An ambiguous failure label may be followed by a real success.
			// Keep its identity and continue status-only reconciliation.
			result.State = model.MerchantRecoveryUnresolved

			return
		}

		result.AuthoritativeOccurredAt = &observed.OccurredAt
		result.AuthoritativeResultRef = &observed.ResultRef

	default:
		result.State = model.MerchantRecoveryManualReview
		return
	}

	result.FinancialAdjustmentID = &observed.AdjustmentID
}

// recordLateSettlementRecoveryTx stores the incremental canceled-contract
// overpayment before that authoritative settlement transition commits.
// Cancellation may already authorize reversal in Financial Core, so the
// additional obligation stays in review until the no-double-recovery
// contract is confirmed.
func (uc *UseCase) recordLateSettlementRecoveryTx(
	ctx context.Context,
	tx repo.Tx,
	plan model.MerchantSettlementPlan,
	installment model.MerchantSettlementInstallment,
	recoverable uint64,
	now time.Time,
) error {
	const op = "merchantsettlementuc.UseCase.recordLateSettlementRecoveryTx"

	contractQ := uc.contract.Tx(tx)
	contract, err := contractQ.GetByID(ctx, plan.ContractID)
	if err != nil {
		return fmt.Errorf("%s: locate historical contract: %w", op, err)
	}

	merchantQ := uc.merchantProfile.Tx(tx)
	merchant, err := merchantQ.GetByID(ctx, plan.MerchantProfileID)
	if err != nil {
		return fmt.Errorf("%s: locate historical merchant: %w", op, err)
	}

	commissionQ := uc.commission.Tx(tx)
	commission, err := commissionQ.LockByContractID(ctx, plan.ContractID)
	if err != nil {
		return fmt.Errorf("%s: load original commission: %w", op, err)
	}

	key := "late_settlement:" + installment.ID.String()
	entitlement := entitlementString(contract.FinancialMerchantEntitlementID)
	revision := refundRevision{
		ContractID: plan.ContractID, Key: key, Reason: "late_settlement_after_cancel",
		AuthorityFingerprint: []byte(derefString(installment.FinancialSettlementInstructionID)),
	}
	fingerprint, err := revision.fingerprint(merchant.ExternalMerchantID, plan.Currency, entitlement)
	if err != nil {
		return err
	}

	adjustmentQ := uc.adjustment.Tx(tx)
	summary, err := adjustmentQ.SummaryByPlanID(ctx, plan.ID)
	if err != nil {
		return fmt.Errorf("%s: locate latest commercial revision: %w", op, err)
	}

	priorGross := plan.GrossPurchaseAmountMinor
	if summary.Latest != nil {
		priorGross = summary.Latest.RevisedGrossAmountMinor
	}

	_, err = adjustmentQ.InsertAdjustment(ctx, model.MerchantSettlementAdjustment{
		PlanID: plan.ID, ContractID: plan.ContractID, CommandKey: key, Fingerprint: fingerprint,
		ReasonCode: revision.Reason, ExternalMerchantID: merchant.ExternalMerchantID,
		MerchantEntitlementID: entitlement, Currency: plan.Currency,
		OriginalGrossAmountMinor: plan.GrossPurchaseAmountMinor,
		PriorGrossAmountMinor:    priorGross,
		CommissionRateBPS:        model.RateBPS(commission.CommissionRateBPS),
		PaidAmountMinor:          recoverable, RecoverableAmountMinor: recoverable, RecoveryDeltaAmountMinor: installment.AmountMinor,
		FinancialIdempotencyKey: AdjustmentIdempotencyKey(plan.ID, key),
		State:                   model.MerchantRecoveryManualReview, CreatedAt: now, UpdatedAt: now, NextAttemptAt: now,
	})
	if err != nil {
		return fmt.Errorf("%s: persist incremental overpayment: %w", op, err)
	}

	return nil
}

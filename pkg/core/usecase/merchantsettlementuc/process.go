package merchantsettlementuc

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ProcessResult summarizes one settlement worker run.
type ProcessResult struct {
	// Claimed is the number of installments leased by this run.
	Claimed int
	// Sent is the number of installments Financial Core accepted.
	Sent int
	// Financial outcome counters count only new authoritative FC payout statuses,
	// once the corresponding transaction commits. They are mutually exclusive
	// for a single observation; multiple transitions can occur in a worker run.
	Requested  int
	Processing int
	Unknown    int
	Succeeded  int
	Failed     int
	Cancelled  int
	Reversed   int
	// Reconciled counts installments leased for reconciliation, independently
	// of their financial outcomes or whether a new status was applied.
	Reconciled int
	// Released is the number of claims restored to the editable state without dispatch
	// (blocked contract or plan, or unsupported capability).
	Released int
	// Unresolved counts outcomes that have not been authoritatively recorded.
	Unresolved int
	// Mismatched counts invalid or incorrectly correlated Financial Core results.
	Mismatched int
	// ManualReview counts still-unresolved instructions flagged for operators.
	ManualReview int
	// NotSupported reports that Financial Core does not support settlement.
	// Nothing was marked settled locally.
	NotSupported bool
}

type executionTarget struct {
	installment        model.MerchantSettlementInstallment
	plan               model.MerchantSettlementPlan
	externalMerchantID string
	entitlementID      string
}

func (uc *UseCase) claimDue(ctx context.Context) ([]model.MerchantSettlementInstallment, error) {
	now := uc.clock.Now().UTC()

	var claimed []model.MerchantSettlementInstallment
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			installmentQ := uc.installment.Tx(tx)

			var err error
			claimed, err = installmentQ.ClaimDue(ctx, repo.ClaimDueMerchantSettlementInstallmentsParams{
				Now:        now,
				ClaimOwner: uc.settings.ClaimOwner,
				ClaimUntil: now.Add(uc.settings.ClaimLease),
				Limit:      uc.settings.BatchSize,
			})

			return err
		})
	})

	return claimed, err
}

// releaseClaim is used by callers that do not need to count the release.
func (uc *UseCase) releaseClaim(ctx context.Context, claimed model.MerchantSettlementInstallment) error {
	_, err := uc.releaseOwnedClaim(ctx, claimed)
	return err
}

// releaseOwnedClaim releases the worker's exact lease, even if it expired
// while preflight failed. It cannot revoke a successor or a committed dispatch.
func (uc *UseCase) releaseOwnedClaim(ctx context.Context, claimed model.MerchantSettlementInstallment) (bool, error) {
	return uc.releaseOwnedClaimWithPolicy(ctx, claimed, preDispatchRelease{})
}

func (uc *UseCase) releaseOwnedClaimWithPolicy(ctx context.Context, claimed model.MerchantSettlementInstallment, policy preDispatchRelease) (bool, error) {
	released := false
	var restored model.MerchantSettlementInstallment
	var plan model.MerchantSettlementPlan
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			planQ := uc.plan.Tx(tx)
			var err error
			plan, err = planQ.LockByID(ctx, claimed.PlanID)
			if err != nil {
				return err
			}

			installmentQ := uc.installment.Tx(tx)
			current, err := installmentQ.LockByID(ctx, claimed.ID)
			if err != nil {
				return err
			}

			if current.PlanID != claimed.PlanID || current.Status != model.ClaimedMerchantSettlementInstallmentStatus ||
				current.ClaimOwner == nil || claimed.ClaimOwner == nil ||
				*current.ClaimOwner != uc.settings.ClaimOwner || *claimed.ClaimOwner != uc.settings.ClaimOwner ||
				current.ClaimGeneration != claimed.ClaimGeneration {
				return nil
			}

			restored, err = uc.releaseUndispatchedClaimWithPolicyTx(ctx, installmentQ, current, policy)
			released = err == nil
			return err
		})
	})

	if err != nil {
		return false, err
	}

	if released && policy.retryReason != "" && restored.NextDispatchAt != nil {
		fields := []log.Field{
			log.TextAttr("contract_id", plan.ContractID.String()),
			log.TextAttr("merchant_profile_id", plan.MerchantProfileID.String()),
			log.TextAttr("installment_id", restored.ID.String()),
			log.TextAttr("failure_class", policy.retryReason),
			log.TextAttr("attempt_count", restored.PreDispatchAttemptCount),
			log.TextAttr("claim_generation", restored.ClaimGeneration),
			log.TextAttr("next_dispatch_at", restored.NextDispatchAt.Format(time.RFC3339Nano)),
		}
		logger := uc.logger.WithContext(ctx)
		if policy.countFailure && restored.PreDispatchAttemptCount == 8 {
			logger.Warn(log.Text("merchant_settlement.pre_dispatch_retry_long_running", "Settlement pre-dispatch retry reached maximum backoff"), fields...)
		} else {
			logger.Debug(log.Text("merchant_settlement.pre_dispatch_retry_scheduled", "Settlement pre-dispatch retry scheduled"), fields...)
		}
	}

	return released, nil
}

// releaseUndispatchedClaimTx requires the Plan and Installment row locks.
// It does not lock the financial execution: BindDispatch locks that execution
// before the Plan, so doing so here would invert the lock order. The repository
// checks for committed payout evidence under the same Plan/Installment fence.
func (uc *UseCase) releaseUndispatchedClaimTx(
	ctx context.Context,
	installmentQ repo.MerchantSettlementInstallmentTxQueryer,
	current model.MerchantSettlementInstallment,
) (model.MerchantSettlementInstallment, error) {
	return uc.releaseUndispatchedClaimWithPolicyTx(ctx, installmentQ, current, preDispatchRelease{})
}

func (uc *UseCase) releaseUndispatchedClaimWithPolicyTx(ctx context.Context, installmentQ repo.MerchantSettlementInstallmentTxQueryer, current model.MerchantSettlementInstallment, policy preDispatchRelease) (model.MerchantSettlementInstallment, error) {
	if current.Status != model.ClaimedMerchantSettlementInstallmentStatus || current.ClaimOwner == nil ||
		current.ClaimGeneration <= 0 {
		return model.MerchantSettlementInstallment{}, cerr.Conflict(ErrSettlementInFlight)
	}

	now := uc.clock.Now().UTC()
	if current.UpdatedAt.After(now) {
		now = current.UpdatedAt
	}

	var retryAt *time.Time
	if policy.retryReason != "" {
		attempt := nextPreDispatchAttempt(current.PreDispatchAttemptCount)
		at := now.Add(preDispatchRetryDelay(current.ID, attempt))
		retryAt = &at
	}

	journal := payoutJournalForInstallment(current.ID)
	return installmentQ.ReleaseUndispatchedClaim(ctx, repo.ReleaseUndispatchedMerchantSettlementClaimParams{
		ID: current.ID, ClaimOwner: *current.ClaimOwner, ClaimGeneration: current.ClaimGeneration,
		CommandID: journal.CommandID, ReceiptID: journal.ReceiptID, BindingID: payoutBindingForInstallment(current.ID),
		UpdatedAt: now, ReviewReason: policy.reviewReason, RetryReason: policy.retryReason, RetryAt: retryAt, CountFailure: policy.countFailure,
	})
}

// restoreExpiredClaimsTx is the common refund/cancellation crash recovery
// under the Plan lock. Active leases are left to their owners. Each expired
// lease is re-read under its row lock, then restored only if no committed
// financial evidence exists. A refused release leaves the operation blocked.
func (uc *UseCase) restoreExpiredClaimsTx(
	ctx context.Context,
	installmentQ repo.MerchantSettlementInstallmentTxQueryer,
	installments []model.MerchantSettlementInstallment,
) ([]model.MerchantSettlementInstallment, error) {
	now := uc.clock.Now().UTC()
	for i, installment := range installments {
		if installment.Status != model.ClaimedMerchantSettlementInstallmentStatus ||
			installment.ClaimUntil == nil || installment.ClaimUntil.After(now) {
			continue
		}

		current, err := installmentQ.LockByID(ctx, installment.ID)
		if err != nil {
			return nil, err
		}

		if current.Status == model.ClaimedMerchantSettlementInstallmentStatus &&
			current.ClaimUntil != nil && !current.ClaimUntil.After(now) {
			restored, err := uc.releaseUndispatchedClaimTx(ctx, installmentQ, current)
			if cerr.IsCode(err, cerr.CodeConflict) {
				// A committed financial journal or a stale lease is not safe
				// to rewrite. The normal in-flight checks remain authoritative.
				installments[i] = current
				continue
			}

			if err != nil {
				return nil, err
			}

			current = restored
		}

		installments[i] = current
	}

	return installments, nil
}

func (uc *UseCase) recordReconciliationMismatch(ctx context.Context, installment model.MerchantSettlementInstallment) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			installmentQ := uc.installment.Tx(tx)

			return installmentQ.RecordReconciliationMismatch(ctx, installment.ID, installment.ReconcileAttemptCount)
		})
	})
}

// recordLateSuccessAfterCancel adds a payout that Financial Core confirmed
// after the contract was canceled to the plan's recoverable amount. The
// instruction was already held by Financial Core when cancellation ran, so the
// money left; recovering it stays Financial Core-owned.
func (uc *UseCase) recordLateSuccessAfterCancel(
	ctx context.Context,
	tx repo.Tx,
	planQ repo.MerchantSettlementPlanTxQueryer,
	plan model.MerchantSettlementPlan,
	installment model.MerchantSettlementInstallment,
	now time.Time,
) error {
	const op = "merchantsettlementuc.UseCase.recordLateSuccessAfterCancel"

	installmentQ := uc.installment.Tx(tx)
	rows, err := installmentQ.ListByPlanID(ctx, plan.ID)
	if err != nil {
		return fmt.Errorf("%s: list installments: %w", op, err)
	}

	position, err := settlementFinancialPosition(plan, rows, model.MerchantSettlementAdjustmentSummary{}, true)
	if err != nil {
		return cerr.InternalError(fmt.Errorf("%s: financial position: %w", op, err))
	}

	recoverable := position.GrossOverpaymentAmountMinor

	metadata, err := appendHistory(plan.Metadata, historyEntry{
		Event:                       "late_success_after_cancel",
		At:                          now.Format(time.RFC3339Nano),
		ReasonCode:                  "contract_canceled",
		PaidAmountMinor:             installment.AmountMinor,
		RecoverableAmountMinor:      recoverable,
		RecoverableDeltaAmountMinor: installment.AmountMinor,
	})
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	_, err = planQ.UpdateStatus(ctx, repo.UpdateMerchantSettlementPlanStatusParams{
		ID:                     plan.ID,
		Status:                 plan.Status,
		RecoverableAmountMinor: &recoverable,
		Metadata:               metadata,
		UpdatedAt:              now,
	})
	if err != nil {
		return fmt.Errorf("%s: update settlement plan: %w", op, err)
	}

	return uc.recordLateSettlementRecoveryTx(ctx, tx, plan, installment, recoverable, now)
}

// completePlanIfSettled moves an open plan to completed once every
// installment is succeeded or canceled.
func (uc *UseCase) completePlanIfSettled(
	ctx context.Context,
	tx repo.Tx,
	planQ repo.MerchantSettlementPlanTxQueryer,
	installmentQ repo.MerchantSettlementInstallmentTxQueryer,
	plan model.MerchantSettlementPlan,
	now time.Time,
) error {
	if !plan.Status.CanTransitionTo(model.CompletedMerchantSettlementPlanStatus) {
		return nil
	}

	installments, err := installmentQ.ListByPlanID(ctx, plan.ID)
	if err != nil {
		return err
	}

	var reversed bool
	for _, installment := range installments {
		reversed = reversed || CurrentInstallmentPayout(installment).Status == "reversed"
		if installment.Status != model.SucceededMerchantSettlementInstallmentStatus &&
			installment.Status != model.CanceledMerchantSettlementInstallmentStatus {
			return nil
		}
	}

	if reversed {
		adjustmentQ := uc.adjustment.Tx(tx)
		summary, err := adjustmentQ.SummaryByPlanID(ctx, plan.ID)
		if err != nil {
			return err
		}

		position, err := settlementFinancialPosition(plan, installments, summary, false)
		if err != nil {
			return err
		}

		if position.OutstandingMerchantObligationAmountMinor > 0 {
			return nil
		}
	}

	_, err = planQ.UpdateStatus(ctx, repo.UpdateMerchantSettlementPlanStatusParams{
		ID:        plan.ID,
		Status:    model.CompletedMerchantSettlementPlanStatus,
		UpdatedAt: now,
	})

	return err
}

func claimedBy(
	current model.MerchantSettlementInstallment,
	claim model.MerchantSettlementInstallment,
	owner string,
	now time.Time,
) bool {
	return current.Status == model.ClaimedMerchantSettlementInstallmentStatus &&
		current.ClaimOwner != nil && *current.ClaimOwner == owner &&
		current.ClaimUntil != nil && current.ClaimUntil.After(now) &&
		current.ClaimGeneration > 0 && current.ClaimGeneration == claim.ClaimGeneration
}

func validFinancialOccurrence(at *time.Time, installment model.MerchantSettlementInstallment, now time.Time) bool {
	return at != nil && !at.IsZero() && !at.Before(installment.CreatedAt) && !at.After(now)
}

func planAllowsPayout(status model.MerchantSettlementPlanStatus) bool {
	return status == model.PendingMerchantSettlementPlanStatus ||
		status == model.AdjustedMerchantSettlementPlanStatus
}

// contractAllowsPayout reports whether the merchant is still owed payout.
// Customer repayment completion or default does not void the merchant
// payable; cancellation does.
func contractAllowsPayout(status model.ContractStatus) bool {
	switch status {
	case model.ActiveContractStatus, model.CompletedContractStatus, model.DefaultedContractStatus:
		return true

	default:
		return false
	}
}

func optionalString(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}

	return &value
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}

	return strings.TrimSpace(*value)
}

// entitlementString converts the optional typed financial identity for the legacy settlement wire contract.
func entitlementString(id *model.ExternalMerchantEntitlementID) string {
	if id == nil || id.IsZero() {
		return ""
	}

	return id.String()
}

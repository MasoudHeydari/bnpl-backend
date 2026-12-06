package merchantsettlementuc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// InstallmentSourceType is the Financial Core business source type of one
// settlement installment instruction.
const InstallmentSourceType = "merchant_settlement_installment"

// ProcessResult summarizes one settlement worker run.
type ProcessResult struct {
	// Claimed is the number of installments leased by this run.
	Claimed int
	// Sent is the number of installments Financial Core accepted.
	Sent int
	// Succeeded is the number of installments confirmed settled.
	Succeeded int
	// Failed is the number of installments Financial Core reported failed.
	Failed int
	// Released is the number of claims returned to pending without Execute
	// (blocked contract or plan, or unsupported capability).
	Released int
	// Unresolved is the number of claims left leased after an ambiguous
	// Execute outcome; they are retried with the same key after the lease.
	Unresolved int
	// Mismatched is the number of Financial Core results whose amount or
	// currency differs from the installment; they need manual review.
	Mismatched int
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

// ProcessDue claims due settlement installments, executes them against
// Financial Core outside any transaction, and reconciles sent installments.
func (uc *UseCase) ProcessDue(ctx context.Context) (ProcessResult, error) {
	const op = "merchantsettlementuc.UseCase.ProcessDue"

	var result ProcessResult

	claimed, err := uc.claimDue(ctx)
	if err != nil {
		return result, fmt.Errorf("%s: claim due installments: %w", op, err)
	}

	result.Claimed = len(claimed)

	for i, installment := range claimed {
		if err = ctx.Err(); err != nil {
			return result, err
		}

		notSupported, execErr := uc.executeClaimed(ctx, installment, &result)
		if execErr != nil {
			return result, fmt.Errorf("%s: execute installment %s: %w", op, installment.ID, execErr)
		}

		if notSupported {
			result.NotSupported = true
			uc.releaseClaims(ctx, claimed[i+1:], &result)

			return result, nil
		}
	}

	if err = uc.reconcileSent(ctx, &result); err != nil {
		return result, fmt.Errorf("%s: reconcile sent installments: %w", op, err)
	}

	return result, nil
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

// executeClaimed runs one claimed installment. It reports notSupported when
// Financial Core does not support settlement; the claim is then released.
func (uc *UseCase) executeClaimed(
	ctx context.Context,
	installment model.MerchantSettlementInstallment,
	result *ProcessResult,
) (bool, error) {
	const op = "merchantsettlementuc.UseCase.executeClaimed"

	target, ok, err := uc.prepareExecution(ctx, installment)
	if err != nil {
		return false, err
	}

	if !ok {
		result.Released++

		return false, nil
	}

	netMinor, err := model.AmountMinorInt64(target.installment.AmountMinor)
	if err != nil {
		return false, cerr.InternalError(fmt.Errorf("%s: net amount: %w", op, err))
	}

	executed, execErr := uc.client.Execute(ctx, extmerchantsettlement.ExecuteInput{
		IdempotencyKey:        target.installment.IdempotencyKey,
		SourceType:            InstallmentSourceType,
		SourceID:              target.installment.ID.String(),
		ExternalMerchantID:    target.externalMerchantID,
		Currency:              string(target.plan.Currency),
		NetAmountMinor:        netMinor,
		MerchantEntitlementID: target.entitlementID,
		DueAt:                 target.installment.DueAt,
	})

	switch {
	case errors.Is(execErr, extmerchantsettlement.ErrNotSupported):
		if releaseErr := uc.releaseClaim(ctx, target.installment); releaseErr != nil {
			return true, releaseErr
		}

		result.Released++

		return true, nil

	case errors.Is(execErr, extmerchantsettlement.ErrInFlight):
		return false, uc.markSent(ctx, target.installment, "", "", result)

	case errors.Is(execErr, extmerchantsettlement.ErrAlreadySucceeded):
		return false, uc.settleAlreadySucceeded(ctx, target.installment, result)

	case execErr != nil:
		// Timeouts and transport failures are ambiguous, never terminal. The
		// claim stays leased; after it expires the row is re-claimed and
		// executed again with the same idempotency key.
		result.Unresolved++
		uc.logger.WithContext(ctx).Warn(
			log.Text("merchant_settlement.execute.unresolved", "merchant settlement execute outcome unresolved"),
			log.TextAttr("installment_id", target.installment.ID.String()),
			log.TextAttr("error", execErr.Error()),
		)

		return false, nil

	case !executed.Accepted && strings.TrimSpace(executed.InstructionID) == "":
		result.Unresolved++

		return false, nil

	default:
		return false, uc.markSent(ctx, target.installment, executed.InstructionID, executed.AttemptID, result)
	}
}

// prepareExecution re-reads a claimed installment under the plan lock and
// loads the payout identities. Claims whose contract or plan no longer allows
// settlement are released to pending without calling Financial Core.
func (uc *UseCase) prepareExecution(
	ctx context.Context,
	claimed model.MerchantSettlementInstallment,
) (executionTarget, bool, error) {
	var (
		target executionTarget
		ok     bool
	)

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			planQ := uc.plan.Tx(tx)
			installmentQ := uc.installment.Tx(tx)
			contractQ := uc.contract.Tx(tx)
			merchantProfileQ := uc.merchantProfile.Tx(tx)

			plan, err := planQ.LockByID(ctx, claimed.PlanID)
			if err != nil {
				return err
			}

			installment, err := installmentQ.LockByID(ctx, claimed.ID)
			if err != nil {
				return err
			}

			if !claimedBy(installment, uc.settings.ClaimOwner) {
				return nil
			}

			contract, err := contractQ.GetByID(ctx, plan.ContractID)
			if err != nil {
				return err
			}

			entitlementID := ""
			if contract.FinancialMerchantEntitlementID != nil {
				entitlementID = strings.TrimSpace(*contract.FinancialMerchantEntitlementID)
			}

			if !planAllowsPayout(plan.Status) || !contractAllowsPayout(contract.Status) || entitlementID == "" {
				_, err = installmentQ.UpdateStatus(
					ctx,
					installment.ID,
					model.PendingMerchantSettlementInstallmentStatus,
					uc.clock.Now().UTC(),
				)

				return err
			}

			merchant, err := merchantProfileQ.GetByID(ctx, plan.MerchantProfileID)
			if err != nil {
				return err
			}

			target = executionTarget{
				installment:        installment,
				plan:               plan,
				externalMerchantID: merchant.ExternalMerchantID.String(),
				entitlementID:      entitlementID,
			}
			ok = true

			return nil
		})
	})

	return target, ok, err
}

func (uc *UseCase) markSent(
	ctx context.Context,
	installment model.MerchantSettlementInstallment,
	instructionID string,
	attemptID string,
	result *ProcessResult,
) error {
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			planQ := uc.plan.Tx(tx)
			if _, err := planQ.LockByID(ctx, installment.PlanID); err != nil {
				return err
			}

			installmentQ := uc.installment.Tx(tx)
			_, err := installmentQ.MarkSent(ctx, repo.MarkMerchantSettlementInstallmentSentParams{
				ID:                               installment.ID,
				ClaimOwner:                       uc.settings.ClaimOwner,
				FinancialSettlementInstructionID: optionalString(instructionID),
				FinancialSettlementAttemptID:     optionalString(attemptID),
				UpdatedAt:                        uc.clock.Now().UTC(),
			})

			return err
		})
	})
	if cerr.IsCode(err, cerr.CodeConflict) {
		// The lease expired and another worker re-claimed the row; it will
		// reuse the same idempotency key and record the outcome.
		result.Unresolved++

		return nil
	}

	if err != nil {
		return err
	}

	result.Sent++

	return nil
}

func (uc *UseCase) settleAlreadySucceeded(
	ctx context.Context,
	installment model.MerchantSettlementInstallment,
	result *ProcessResult,
) error {
	status, err := uc.client.GetStatus(ctx, extmerchantsettlement.GetStatusInput{
		IdempotencyKey: installment.IdempotencyKey,
	})
	if err != nil || status.Status != extmerchantsettlement.StatusSucceeded {
		result.Unresolved++

		return nil
	}

	return uc.applySucceeded(ctx, installment, status, result)
}

// releaseClaim returns an installment claimed by this worker to pending.
func (uc *UseCase) releaseClaim(ctx context.Context, claimed model.MerchantSettlementInstallment) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			planQ := uc.plan.Tx(tx)
			if _, err := planQ.LockByID(ctx, claimed.PlanID); err != nil {
				return err
			}

			installmentQ := uc.installment.Tx(tx)
			installment, err := installmentQ.LockByID(ctx, claimed.ID)
			if err != nil {
				return err
			}

			if !claimedBy(installment, uc.settings.ClaimOwner) {
				return nil
			}

			_, err = installmentQ.UpdateStatus(
				ctx,
				installment.ID,
				model.PendingMerchantSettlementInstallmentStatus,
				uc.clock.Now().UTC(),
			)

			return err
		})
	})
}

func (uc *UseCase) releaseClaims(
	ctx context.Context,
	claimed []model.MerchantSettlementInstallment,
	result *ProcessResult,
) {
	for _, installment := range claimed {
		if err := uc.releaseClaim(ctx, installment); err != nil {
			uc.logger.WithContext(ctx).Warn(
				log.Text("merchant_settlement.release.failed", "merchant settlement claim release failed"),
				log.TextAttr("installment_id", installment.ID.String()),
				log.TextAttr("error", err.Error()),
			)

			continue
		}

		result.Released++
	}
}

// reconcileSent asks Financial Core for the authoritative outcome of sent
// installments. Accepted and unknown outcomes stay sent.
func (uc *UseCase) reconcileSent(ctx context.Context, result *ProcessResult) error {
	updatedBefore := uc.clock.Now().UTC().Add(-uc.settings.ReconcileDelay)

	var sent []model.MerchantSettlementInstallment
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		installmentQ := uc.installment.Conn(conn)

		var err error
		sent, err = installmentQ.ListSent(ctx, updatedBefore, uc.settings.BatchSize)

		return err
	})
	if err != nil {
		return err
	}

	for _, installment := range sent {
		if err = ctx.Err(); err != nil {
			return err
		}

		status, statusErr := uc.client.GetStatus(ctx, extmerchantsettlement.GetStatusInput{
			InstructionID:  derefString(installment.FinancialSettlementInstructionID),
			IdempotencyKey: installment.IdempotencyKey,
		})
		if errors.Is(statusErr, extmerchantsettlement.ErrNotSupported) {
			result.NotSupported = true

			return nil
		}

		if statusErr != nil {
			uc.logger.WithContext(ctx).Warn(
				log.Text("merchant_settlement.status.unavailable", "merchant settlement status lookup failed"),
				log.TextAttr("installment_id", installment.ID.String()),
				log.TextAttr("error", statusErr.Error()),
			)

			continue
		}

		switch status.Status {
		case extmerchantsettlement.StatusSucceeded:
			if err = uc.applySucceeded(ctx, installment, status, result); err != nil {
				return err
			}

		case extmerchantsettlement.StatusFailed, extmerchantsettlement.StatusCanceled:
			if err = uc.applyFailed(ctx, installment, status, result); err != nil {
				return err
			}

		default:
		}
	}

	return nil
}

func (uc *UseCase) applySucceeded(
	ctx context.Context,
	installment model.MerchantSettlementInstallment,
	status extmerchantsettlement.GetStatusResult,
	result *ProcessResult,
) error {
	expectedNet, err := model.AmountMinorInt64(installment.AmountMinor)
	if err != nil {
		return cerr.InternalError(err)
	}

	if status.NetAmountMinor != expectedNet {
		result.Mismatched++
		uc.logger.WithContext(ctx).Error(
			log.Text("merchant_settlement.status.mismatch", "merchant settlement result does not match installment"),
			log.TextAttr("installment_id", installment.ID.String()),
		)

		return nil
	}

	now := uc.clock.Now().UTC()
	settledAt := now
	if status.SettledAt != nil && !status.SettledAt.IsZero() {
		settledAt = status.SettledAt.UTC()
	}

	var applied, mismatched bool
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			planQ := uc.plan.Tx(tx)
			installmentQ := uc.installment.Tx(tx)

			plan, err := planQ.LockByID(ctx, installment.PlanID)
			if err != nil {
				return err
			}

			current, err := installmentQ.LockByID(ctx, installment.ID)
			if err != nil {
				return err
			}

			if current.Status != model.SentMerchantSettlementInstallmentStatus &&
				!claimedBy(current, uc.settings.ClaimOwner) {
				return nil
			}

			if currency := strings.TrimSpace(status.Currency); currency != "" && currency != string(plan.Currency) {
				mismatched = true

				return nil
			}

			if _, err = installmentQ.MarkSucceeded(ctx, repo.MarkMerchantSettlementInstallmentSucceededParams{
				ID:                               current.ID,
				FinancialSettlementInstructionID: optionalString(status.InstructionID),
				FinancialSettlementAttemptID:     optionalString(status.AttemptID),
				SucceededAt:                      settledAt,
				UpdatedAt:                        now,
			}); err != nil {
				return err
			}

			applied = true

			if plan.Status == model.CanceledMerchantSettlementPlanStatus {
				return uc.recordLateSuccessAfterCancel(ctx, planQ, plan, current, now)
			}

			return uc.completePlanIfSettled(ctx, planQ, installmentQ, plan, now)
		})
	})
	if err != nil {
		return err
	}

	if mismatched {
		result.Mismatched++
		uc.logger.WithContext(ctx).Error(
			log.Text("merchant_settlement.status.mismatch", "merchant settlement result does not match installment"),
			log.TextAttr("installment_id", installment.ID.String()),
		)
	}

	if applied {
		result.Succeeded++
	}

	return nil
}

func (uc *UseCase) applyFailed(
	ctx context.Context,
	installment model.MerchantSettlementInstallment,
	status extmerchantsettlement.GetStatusResult,
	result *ProcessResult,
) error {
	code := strings.TrimSpace(status.FailureCode)
	if code == "" {
		code = "financial_core_" + string(status.Status)
	}

	applied := false
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			planQ := uc.plan.Tx(tx)
			if _, err := planQ.LockByID(ctx, installment.PlanID); err != nil {
				return err
			}

			installmentQ := uc.installment.Tx(tx)
			current, err := installmentQ.LockByID(ctx, installment.ID)
			if err != nil {
				return err
			}

			if current.Status != model.SentMerchantSettlementInstallmentStatus {
				return nil
			}

			if _, err = installmentQ.MarkFailed(ctx, repo.MarkMerchantSettlementInstallmentFailedParams{
				ID:        current.ID,
				ErrorCode: code,
				UpdatedAt: uc.clock.Now().UTC(),
			}); err != nil {
				return err
			}

			applied = true

			return nil
		})
	})
	if err != nil {
		return err
	}

	if applied {
		result.Failed++
	}

	return nil
}

// recordLateSuccessAfterCancel adds a payout that Financial Core confirmed
// after the contract was canceled to the plan's recoverable amount. The
// instruction was already held by Financial Core when cancellation ran, so the
// money left; recovering it stays Financial Core-owned.
func (uc *UseCase) recordLateSuccessAfterCancel(
	ctx context.Context,
	planQ repo.MerchantSettlementPlanTxQueryer,
	plan model.MerchantSettlementPlan,
	installment model.MerchantSettlementInstallment,
	now time.Time,
) error {
	const op = "merchantsettlementuc.UseCase.recordLateSuccessAfterCancel"

	recoverable, err := model.AddAmountMinor(plan.RecoverableAmountMinor, installment.AmountMinor)
	if err != nil {
		return cerr.InternalError(fmt.Errorf("%s: recoverable amount: %w", op, err))
	}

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

	return nil
}

// completePlanIfSettled moves an open plan to completed once every
// installment is succeeded or canceled.
func (uc *UseCase) completePlanIfSettled(
	ctx context.Context,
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

	for _, installment := range installments {
		if !installment.Status.IsTerminal() {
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

func claimedBy(installment model.MerchantSettlementInstallment, owner string) bool {
	return installment.Status == model.ClaimedMerchantSettlementInstallmentStatus &&
		installment.ClaimOwner != nil &&
		*installment.ClaimOwner == owner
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

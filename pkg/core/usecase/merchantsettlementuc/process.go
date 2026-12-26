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

	var executionErr error
	for i, installment := range claimed {
		if err = ctx.Err(); err != nil {
			return result, errors.Join(executionErr, err)
		}

		notSupported, execErr := uc.executeClaimed(ctx, installment, &result)
		if execErr != nil {
			result.Unresolved++
			executionErr = errors.Join(executionErr, fmt.Errorf("%s: execute installment %s: %w", op, installment.ID, execErr))

			continue
		}

		if notSupported {
			result.NotSupported = true
			uc.releaseClaims(ctx, claimed[i+1:], &result)

			break
		}
	}

	err = uc.reconcileSent(ctx, &result)
	if err != nil {
		return result, errors.Join(executionErr, fmt.Errorf("%s: reconcile sent installments: %w", op, err))
	}

	return result, executionErr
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
// Financial Core does not support settlement; the durably submitted instruction remains unresolved.
func (uc *UseCase) executeClaimed(
	ctx context.Context,
	installment model.MerchantSettlementInstallment,
	result *ProcessResult,
) (bool, error) {
	target, ok, err := uc.prepareExecution(ctx, installment)
	if err != nil {
		return false, err
	}

	if !ok {
		result.Released++

		return false, nil
	}

	return uc.executeTarget(ctx, target, result)
}

// executeTarget sends the exact payout persisted in the installment and plan.
func (uc *UseCase) executeTarget(
	ctx context.Context,
	target executionTarget,
	result *ProcessResult,
) (bool, error) {
	const op = "merchantsettlementuc.UseCase.executeTarget"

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

	switch classifyDispatch(executed, execErr) {
	case dispatchUnsupported:
		result.Unresolved++

		return true, nil

	case dispatchAccepted:
		return false, uc.markSent(ctx, target.installment, executed.InstructionID, executed.AttemptID, result)

	case dispatchPayloadConflict:
		result.Unresolved++
		result.Mismatched++
		result.ManualReview++
		uc.logger.WithContext(ctx).Error(
			log.Text("merchant_settlement.dispatch.payload_conflict", "merchant settlement payload conflict requires manual review"),
			log.TextAttr("installment_id", target.installment.ID.String()),
		)

		return false, uc.recordReconciliationMismatch(ctx, target.installment)

	default:
		result.Unresolved++
		uc.logger.WithContext(ctx).Warn(
			log.Text("merchant_settlement.execute.unresolved", "merchant settlement execute outcome unresolved"),
			log.TextAttr("installment_id", target.installment.ID.String()),
		)

		return false, nil
	}
}

type dispatchOutcome uint8

const (
	dispatchUnresolved dispatchOutcome = iota
	dispatchUnsupported
	dispatchAccepted
	dispatchPayloadConflict
)

// classifyDispatch never treats a transport or incomplete reply as definitive
// failure; the previously persisted instruction remains queued for status lookup.
func classifyDispatch(result extmerchantsettlement.ExecuteResult, err error) dispatchOutcome {
	if errors.Is(err, extmerchantsettlement.ErrNotSupported) {
		return dispatchUnsupported
	}

	if errors.Is(err, extmerchantsettlement.ErrPayloadConflict) {
		return dispatchPayloadConflict
	}

	if err != nil || !result.Accepted || strings.TrimSpace(result.InstructionID) == "" {
		return dispatchUnresolved
	}

	return dispatchAccepted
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

			if !claimedBy(installment, claimed, uc.settings.ClaimOwner, uc.clock.Now().UTC()) {
				return nil
			}

			contract, err := contractQ.GetByID(ctx, plan.ContractID)
			if err != nil {
				return err
			}

			entitlementID := ""
			if contract.FinancialMerchantEntitlementID != nil {
				entitlementID = contract.FinancialMerchantEntitlementID.String()
			}

			if contract.PointCheckoutSessionID != nil ||
				!planAllowsPayout(plan.Status) || !contractAllowsPayout(contract.Status) || entitlementID == "" {
				_, err = installmentQ.UpdateStatus(
					ctx,
					installment.ID,
					model.PendingMerchantSettlementInstallmentStatus,
					uc.clock.Now().UTC(),
				)

				return err
			}

			// A zero-value share is not a Financial Core instruction.
			if installment.AmountMinor == 0 {
				_, err = installmentQ.UpdateStatus(ctx, installment.ID, model.CanceledMerchantSettlementInstallmentStatus, uc.clock.Now().UTC())
				if err != nil {
					return err
				}

				return uc.completePlanIfSettled(ctx, planQ, installmentQ, plan, uc.clock.Now().UTC())
			}

			merchant, err := merchantProfileQ.GetByID(ctx, plan.MerchantProfileID)
			if err != nil {
				return err
			}

			now := uc.clock.Now().UTC()
			merchantID := merchant.ExternalMerchantID.String()
			if merchant.ExternalMerchantID.IsZero() {
				return cerr.ServiceUnavailable(errors.New("settlement merchant identity is unavailable"))
			}

			prepared, err := installmentQ.MarkSent(ctx, repo.MarkMerchantSettlementInstallmentSentParams{
				ID:                    installment.ID,
				ClaimOwner:            uc.settings.ClaimOwner,
				ClaimGeneration:       installment.ClaimGeneration,
				DispatchMerchantID:    merchantID,
				DispatchEntitlementID: entitlementID,
				ReconcileAt:           now.Add(max(uc.settings.ReconcileDelay, uc.settings.ClaimLease)),
				UpdatedAt:             now,
			})
			if cerr.IsCode(err, cerr.CodeConflict) {
				// An authoritative refund can arrive after batch selection.
				// Only the current still-locked pre-dispatch claim is released.
				_, err = installmentQ.UpdateStatus(ctx, installment.ID, model.PendingMerchantSettlementInstallmentStatus, now)

				return err
			}

			if err != nil {
				return err
			}

			target = executionTarget{
				installment:        prepared,
				plan:               plan,
				externalMerchantID: merchantID,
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
				ClaimGeneration:                  installment.ClaimGeneration,
				ReconcileGeneration:              installment.ReconcileAttemptCount,
				FinancialSettlementInstructionID: optionalString(instructionID),
				FinancialSettlementAttemptID:     optionalString(attemptID),
				ReconcileAt:                      uc.clock.Now().UTC().Add(uc.settings.ReconcileDelay),
				UpdatedAt:                        uc.clock.Now().UTC(),
			})

			return err
		})
	})
	if cerr.IsCode(err, cerr.CodeConflict) {
		// Another generation owns reconciliation. The late ACK cannot
		// overwrite it; authoritative lookup can still record the result.
		result.Unresolved++

		return nil
	}

	if err != nil {
		return err
	}

	result.Sent++

	return nil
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

			if !claimedBy(installment, claimed, uc.settings.ClaimOwner, uc.clock.Now().UTC()) {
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
	now := uc.clock.Now().UTC()

	var sent []model.MerchantSettlementInstallment
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			installmentQ := uc.installment.Tx(tx)

			var err error
			sent, err = installmentQ.ClaimReconciliation(
				ctx,
				now,
				uc.settings.ReconcileDelay,
				uc.settings.BatchSize,
			)

			return err
		})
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
		if statusErr != nil {
			uc.reportUnresolvedDispatch(ctx, installment, result)
			if errors.Is(statusErr, extmerchantsettlement.ErrNotSupported) {
				result.NotSupported = true

				continue
			}

			uc.logger.WithContext(ctx).Warn(
				log.Text("merchant_settlement.status.unavailable", "merchant settlement status lookup failed"),
				log.TextAttr("installment_id", installment.ID.String()),
			)

			continue
		}

		priorMismatch := result.Mismatched
		priorManualReview := result.ManualReview
		priorTerminal := result.Failed + result.Succeeded
		applyErr := uc.applyReconciliationStatus(ctx, installment, status, result)
		if result.Mismatched > priorMismatch && result.ManualReview == priorManualReview {
			applyErr = errors.Join(applyErr, uc.recordReconciliationMismatch(ctx, installment))
		}

		if result.Failed+result.Succeeded == priorTerminal {
			if result.ManualReview > priorManualReview {
				result.Unresolved++
			} else {
				uc.reportUnresolvedDispatch(ctx, installment, result)
			}
		}

		if applyErr != nil {
			uc.logger.WithContext(ctx).Warn(
				log.Text("merchant_settlement.status.apply_failed", "merchant settlement result could not be recorded"),
				log.TextAttr("installment_id", installment.ID.String()),
			)
		}
	}

	return nil
}

func (uc *UseCase) reportUnresolvedDispatch(
	ctx context.Context,
	installment model.MerchantSettlementInstallment,
	result *ProcessResult,
) {
	result.Unresolved++
	if installment.ReconcileAttemptCount < repo.MerchantSettlementManualReviewAttempts {
		return
	}

	result.ManualReview++
	uc.logger.WithContext(ctx).Warn(
		log.Text("merchant_settlement.dispatch.manual_review", "merchant settlement dispatch requires manual review"),
		log.TextAttr("installment_id", installment.ID.String()),
	)
}

func (uc *UseCase) applyReconciliationStatus(
	ctx context.Context,
	installment model.MerchantSettlementInstallment,
	status extmerchantsettlement.GetStatusResult,
	result *ProcessResult,
) error {
	switch status.Status {
	case extmerchantsettlement.StatusSucceeded:
		return uc.applySucceeded(ctx, installment, status, result)

	case extmerchantsettlement.StatusFailed, extmerchantsettlement.StatusCanceled:
		if status.DefinitivelyNotSettled {
			return uc.applyFailed(ctx, installment, status, result)
		}

	case extmerchantsettlement.StatusAccepted:
		target, matched, err := uc.reconciliationTarget(ctx, installment, status)
		if err != nil {
			return err
		}

		if !matched {
			result.Mismatched++

			return nil
		}

		if !target.installment.ID.IsZero() && target.installment.FinancialSettlementInstructionID == nil {
			return uc.markSent(ctx, target.installment, status.InstructionID, status.AttemptID, result)
		}

	case extmerchantsettlement.StatusUnknown, extmerchantsettlement.StatusNotFound:
		if !canRetryDispatch(installment, status) {
			return nil
		}

		target, _, err := uc.reconciliationTarget(ctx, installment, status)
		if err != nil {
			return err
		}

		if !target.installment.ID.IsZero() {
			// executeTarget already records its own initial transport outcome.
			// The reconciliation caller records one unresolved status per lookup.
			var retry ProcessResult
			unsupported, execErr := uc.executeTarget(ctx, target, &retry)
			result.Sent += retry.Sent
			result.Mismatched += retry.Mismatched
			result.ManualReview += retry.ManualReview
			result.NotSupported = result.NotSupported || unsupported

			return execErr
		}
	}

	return nil
}

// A raw NotFound, a lookup failure, or definitive non-settlement of an existing
// instruction never authorizes a retry. The adapter must be able to attest the
// provider's guarantee for the exact key, and no ACK may already be known.
func canRetryDispatch(
	installment model.MerchantSettlementInstallment,
	status extmerchantsettlement.GetStatusResult,
) bool {
	if status.IdempotencyKey != installment.IdempotencyKey || status.IdempotencyKey == "" ||
		status.InstructionID != "" || status.AttemptID != "" || status.DefinitivelyNotSettled ||
		installment.FinancialSettlementInstructionID != nil ||
		derefString(installment.LastErrorCode) == repo.MerchantSettlementResultMismatch {
		return false
	}

	return (status.Status == extmerchantsettlement.StatusNotFound &&
		status.DispatchRetryAuthority == extmerchantsettlement.DispatchRetryFencedAbsence) ||
		((status.Status == extmerchantsettlement.StatusUnknown || status.Status == extmerchantsettlement.StatusNotFound) &&
			status.DispatchRetryAuthority == extmerchantsettlement.DispatchRetryExactReplay)
}

// Re-read the frozen transaction before using a certified retry or recording
// discovered acceptance. The network call still happens after releasing locks.
func (uc *UseCase) reconciliationTarget(
	ctx context.Context,
	leased model.MerchantSettlementInstallment,
	status extmerchantsettlement.GetStatusResult,
) (executionTarget, bool, error) {
	var target executionTarget
	matched := true

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			planQ := uc.plan.Tx(tx)
			installmentQ := uc.installment.Tx(tx)

			plan, err := planQ.LockByID(ctx, leased.PlanID)
			if err != nil {
				return err
			}

			current, err := installmentQ.LockByID(ctx, leased.ID)
			if err != nil {
				return err
			}

			if current.Status != model.SentMerchantSettlementInstallmentStatus ||
				current.ClaimGeneration != leased.ClaimGeneration ||
				current.ReconcileAttemptCount != leased.ReconcileAttemptCount ||
				current.NextReconcileAt == nil || !current.NextReconcileAt.After(uc.clock.Now().UTC()) {
				return nil
			}

			if status.Status == extmerchantsettlement.StatusAccepted {
				matched = matchesFinancialResult(current, plan, status)
				if !matched {
					return nil
				}
			} else {
				if !canRetryDispatch(current, status) || !planAllowsPayout(plan.Status) {
					return nil
				}

				contractQ := uc.contract.Tx(tx)
				contract, err := contractQ.GetByID(ctx, plan.ContractID)
				if err != nil {
					return err
				}

				if contract.PointCheckoutSessionID != nil || !contractAllowsPayout(contract.Status) {
					return nil
				}
			}

			merchantID := derefString(current.DispatchMerchantID)
			entitlementID := derefString(current.DispatchEntitlementID)
			if merchantID == "" || entitlementID == "" || current.AmountMinor == 0 {
				return nil
			}

			target = executionTarget{
				installment:        current,
				plan:               plan,
				externalMerchantID: merchantID,
				entitlementID:      entitlementID,
			}

			return nil
		})
	})

	return target, matched, err
}

func (uc *UseCase) recordReconciliationMismatch(ctx context.Context, installment model.MerchantSettlementInstallment) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			installmentQ := uc.installment.Tx(tx)

			return installmentQ.RecordReconciliationMismatch(ctx, installment.ID, installment.ReconcileAttemptCount)
		})
	})
}

func (uc *UseCase) applySucceeded(
	ctx context.Context,
	installment model.MerchantSettlementInstallment,
	status extmerchantsettlement.GetStatusResult,
	result *ProcessResult,
) error {
	now := uc.clock.Now().UTC()
	occurredAt := status.OccurredAt
	if occurredAt == nil {
		occurredAt = status.SettledAt
	}

	var applied, mismatched bool
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			planQ := uc.plan.Tx(tx)
			installmentQ := uc.installment.Tx(tx)

			link, err := planQ.GetByID(ctx, installment.PlanID)
			if err != nil {
				return err
			}

			// A late payout can write a new adjustment referencing the
			// contract. Take the contract lock before its plan to match
			// cancellation and authoritative refund processing.
			contractQ := uc.contract.Tx(tx)
			contract, err := contractQ.LockByID(ctx, link.ContractID)
			if err != nil {
				return err
			}

			plan, err := planQ.LockByID(ctx, installment.PlanID)
			if err != nil {
				return err
			}

			current, err := installmentQ.LockByID(ctx, installment.ID)
			if err != nil {
				return err
			}

			if current.Status != model.SentMerchantSettlementInstallmentStatus {
				return nil
			}

			if status.Status != extmerchantsettlement.StatusSucceeded ||
				!matchesFinancialResult(current, plan, status) ||
				!validFinancialOccurrence(occurredAt, current, now) ||
				(status.SettledAt != nil && !status.SettledAt.Equal(*occurredAt)) {
				mismatched = true

				return nil
			}

			settled, err := installmentQ.MarkSucceeded(ctx, repo.MarkMerchantSettlementInstallmentSucceededParams{
				ID:                               current.ID,
				FinancialSettlementInstructionID: optionalString(status.InstructionID),
				FinancialSettlementAttemptID:     optionalString(status.AttemptID),
				SucceededAt:                      occurredAt.UTC(),
				UpdatedAt:                        now,
			})
			if err != nil {
				return err
			}

			applied = true

			if contract.Status == model.CanceledContractStatus || plan.Status == model.CanceledMerchantSettlementPlanStatus {
				return uc.recordLateSuccessAfterCancel(
					ctx,
					tx,
					planQ,
					plan,
					settled,
					now,
				)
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

	var applied, mismatched bool
	now := uc.clock.Now().UTC()
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			planQ := uc.plan.Tx(tx)
			plan, err := planQ.LockByID(ctx, installment.PlanID)
			if err != nil {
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

			if (status.Status != extmerchantsettlement.StatusFailed && status.Status != extmerchantsettlement.StatusCanceled) ||
				!status.DefinitivelyNotSettled ||
				!matchesFinancialResult(current, plan, status) ||
				!validFinancialOccurrence(status.OccurredAt, current, now) {
				mismatched = true

				return nil
			}

			if _, err = installmentQ.MarkFailed(ctx, repo.MarkMerchantSettlementInstallmentFailedParams{
				ID:                               current.ID,
				ErrorCode:                        code,
				UpdatedAt:                        now,
				FailedAt:                         status.OccurredAt.UTC(),
				FinancialSettlementInstructionID: status.InstructionID,
				FinancialSettlementAttemptID:     status.AttemptID,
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

	if mismatched {
		result.Mismatched++
		uc.logger.WithContext(ctx).Error(
			log.Text("merchant_settlement.status.mismatch", "merchant settlement result does not match installment"),
			log.TextAttr("installment_id", installment.ID.String()),
		)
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
	tx repo.Tx,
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

	return uc.recordLateSettlementRecoveryTx(ctx, tx, plan, installment, recoverable, now)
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
		if installment.Status != model.SucceededMerchantSettlementInstallmentStatus &&
			installment.Status != model.CanceledMerchantSettlementInstallmentStatus {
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

func matchesFinancialResult(
	current model.MerchantSettlementInstallment,
	plan model.MerchantSettlementPlan,
	result extmerchantsettlement.GetStatusResult,
) bool {
	net, err := model.AmountMinorInt64(current.AmountMinor)
	if err != nil {
		return false
	}

	instructionID := strings.TrimSpace(result.InstructionID)
	merchantID := derefString(current.DispatchMerchantID)
	entitlementID := derefString(current.DispatchEntitlementID)

	return instructionID != "" && (current.FinancialSettlementInstructionID == nil ||
		instructionID == derefString(current.FinancialSettlementInstructionID)) &&
		(current.FinancialSettlementAttemptID == nil || result.AttemptID == derefString(current.FinancialSettlementAttemptID)) &&
		result.IdempotencyKey == current.IdempotencyKey &&
		result.SourceType == InstallmentSourceType && result.SourceID == current.ID.String() &&
		merchantID != "" && result.ExternalMerchantID == merchantID &&
		entitlementID != "" && result.MerchantEntitlementID == entitlementID &&
		result.Currency != "" && result.Currency == string(plan.Currency) &&
		result.NetAmountMinor == net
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

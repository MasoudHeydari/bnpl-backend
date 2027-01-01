package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// payoutJournalForInstallment derives exactly one independent request and
// receipt identity from the durable installment, never from a worker lease.
func payoutJournalForInstallment(id model.MerchantSettlementInstallmentID) SettlementJournalKey {
	return SettlementJournalKey{
		CommandID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.merchant-settlement.request.v1:"+id.String())),
		ReceiptID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.merchant-settlement.receipt.v1:"+id.String())),
	}
}

func payoutBindingForInstallment(id model.MerchantSettlementInstallmentID) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.merchant-settlement.installment.v1:"+id.String()))
}

// payoutIntent derives the destination solely from the successful recognition
// command. It never consults a newly changed merchant payout destination.
func (w *SettlementLifecycle) payoutIntent(ctx context.Context, target executionTarget) (SettlementPayoutIntent, error) {
	const op = "merchantsettlementuc.SettlementLifecycle.payoutIntent"
	var zero SettlementPayoutIntent
	merchant, err := model.ParseExternalMerchantID(target.externalMerchantID)
	if err != nil {
		return zero, cerr.InvalidArgument(err)
	}
	entitlement, err := model.ParseExternalMerchantEntitlementID(target.entitlementID)
	if err != nil {
		return zero, cerr.InvalidArgument(err)
	}
	amount, err := model.AmountMinorInt64(target.installment.AmountMinor)
	if err != nil {
		return zero, cerr.InvalidArgument(err)
	}
	intent := SettlementPayoutIntent{
		Journal: payoutJournalForInstallment(target.installment.ID), MerchantID: merchant,
		ContractID: target.plan.ContractID, EntitlementID: entitlement, InstallmentID: target.installment.ID,
		Currency: target.plan.Currency, AmountMinor: amount,
	}
	// Recovery starts from the immutable, already-dispatched journal. In
	// particular it cannot create a new destination or Position observation.
	saved, found, err := readImmutableReceipt[settlementPayoutCommandEvidence](ctx, w, intent.Journal.CommandID, settlementPayoutCommand)
	if err != nil {
		return zero, err
	}
	if found {
		intent.Destination = saved.Intent.Destination
		want, err := commandreceipt.Fingerprint(intent)
		if err != nil {
			return zero, err
		}
		actual, err := commandreceipt.Fingerprint(saved.Intent)
		if err != nil {
			return zero, err
		}
		if actual != want {
			return zero, cerr.IdempotencyConflict(fmt.Errorf("%s: durable installment differs from dispatched intent", op))
		}
		return intent, nil
	}
	if target.installment.Status == model.SentMerchantSettlementInstallmentStatus {
		return zero, cerr.Conflict(extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentConflict, fmt.Errorf("%s: sent installment has no immutable command journal", op)))
	}
	// First dispatch requires exact successful entitlement evidence. Recheck
	// under the shared execution fence immediately before the network send.
	err = w.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			row, err := commandreceipt.SuccessfulFinancialExecutionTx(ctx, tx, w.executions, commandreceipt.MerchantEntitlementCommandID(intent.ContractID), commandreceipt.MerchantEntitlementOperation)
			if err != nil {
				return err
			}
			var input extcheckoutpayment.RecordMerchantEntitlementInput
			if err := json.Unmarshal(row.ImmutableInput, &input); err != nil {
				return cerr.ServiceUnavailable(extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentInvalidInput, fmt.Errorf("%s: malformed entitlement input: %w", op, err)))
			}
			if input.SettlementDestination == nil || !input.SettlementDestination.IsValid() {
				return cerr.ServiceUnavailable(extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, fmt.Errorf("%s: confirmed entitlement has no pinned settlement destination", op)))
			}
			gross, grossErr := model.AmountMinorInt64(target.plan.GrossPurchaseAmountMinor)
			fee, feeErr := model.AmountMinorInt64(target.plan.CommissionAmountMinor)
			net, netErr := model.AmountMinorInt64(target.plan.NetSettlementAmountMinor)
			if grossErr != nil || feeErr != nil || netErr != nil || input.MerchantPayableAmountMinor != gross ||
				input.MerchantTransactionFeeAmountMinor != fee || gross-fee != net || intent.AmountMinor <= 0 || intent.AmountMinor > net {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: settlement schedule differs from recognized economics", op))
			}
			intent.Destination = *input.SettlementDestination
			return commandreceipt.MerchantEntitlementPrerequisite(intent.ContractID, intent.MerchantID, intent.EntitlementID, &intent.Destination, intent.Currency).Validate(row)
		})
	})
	return intent, err
}

// loadSharedClaim locks the local schedule and revalidates the business scope.
// This read does not mark the installment sent. The financial execution claim
// and the MarkSent write must commit together, before RequestSettlement.
func (uc *UseCase) loadSharedClaim(ctx context.Context, tx repo.Tx, claimed model.MerchantSettlementInstallment) (executionTarget, error) {
	const op = "merchantsettlementuc.UseCase.loadSharedClaim"
	var zero executionTarget
	planQ, installmentQ := uc.plan.Tx(tx), uc.installment.Tx(tx)
	plan, err := planQ.LockByID(ctx, claimed.PlanID)
	if err != nil {
		return zero, err
	}
	current, err := installmentQ.LockByID(ctx, claimed.ID)
	if err != nil {
		return zero, err
	}
	if current.PlanID != plan.ID || !claimedBy(current, claimed, uc.settings.ClaimOwner, uc.clock.Now().UTC()) {
		return zero, cerr.Conflict(fmt.Errorf("%s: settlement claim is no longer owned", op))
	}
	contractQ := uc.contract.Tx(tx)
	contract, err := contractQ.GetByID(ctx, plan.ContractID)
	if err != nil {
		return zero, err
	}
	if !planAllowsPayout(plan.Status) || !contractAllowsPayout(contract.Status) || current.AmountMinor == 0 {
		return zero, cerr.Conflict(fmt.Errorf("%s: contract or settlement schedule does not allow dispatch", op))
	}

	completed, err := installmentQ.LockCommercialCompletion(ctx, current.ID)
	if err != nil {
		return zero, err
	}

	if !completed {
		return zero, cerr.Conflict(fmt.Errorf("%s: commercial checkout completion is not eligible for new dispatch", op))
	}

	if contract.FinancialMerchantEntitlementID == nil ||
		contract.FinancialMerchantEntitlementID.IsZero() || contract.MerchantProfileID != plan.MerchantProfileID ||
		contract.Currency != plan.Currency {
		return zero, cerr.Conflict(extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, fmt.Errorf("%s: contract settlement evidence or scope is incomplete", op)))
	}
	merchantProfileQ := uc.merchantProfile.Tx(tx)
	merchant, err := merchantProfileQ.GetByID(ctx, plan.MerchantProfileID)
	if err != nil {
		return zero, err
	}
	if merchant.ExternalMerchantID.IsZero() {
		return zero, cerr.ServiceUnavailable(extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, fmt.Errorf("%s: settlement merchant identity unavailable", op)))
	}
	return executionTarget{installment: current, plan: plan, externalMerchantID: merchant.ExternalMerchantID.String(), entitlementID: contract.FinancialMerchantEntitlementID.String()}, nil
}

// dispatchSharedClaim sends one due share through the official shared FC
// lifecycle. The legacy Execute method is never used by this path.
func (uc *UseCase) dispatchSharedClaim(ctx context.Context, w *SettlementLifecycle, claimed model.MerchantSettlementInstallment, result *ProcessResult) (retErr error) {
	// All errors before a committed MarkSent must relinquish the claim, not
	// hold up refund/cancellation until a lease expires. After dispatch the
	// status and financial evidence fence make the same cleanup a no-op.
	defer func() {
		if retErr == nil {
			return
		}

		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		policy := classifyPreDispatchRelease(ctx, retErr)
		released, err := uc.releaseOwnedClaimWithPolicy(cleanupCtx, claimed, policy)
		if released {
			result.Released++
			if policy.reviewReason != "" {
				result.ManualReview++
			}
		}

		if err != nil {
			retErr = errors.Join(retErr, err)
		}
	}()
	var target executionTarget
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var err error
			target, err = uc.loadSharedClaim(ctx, tx, claimed)
			return err
		})
	})
	if err != nil {
		return err
	}
	intent, err := w.payoutIntent(ctx, target)
	if err != nil {
		return err
	}
	validateNewOperation := func(ctx context.Context, tx repo.Tx) error {
		current, err := uc.loadSharedClaim(ctx, tx, claimed)
		if err != nil {
			return err
		}
		if current.plan.ID != target.plan.ID || current.plan.ContractID != intent.ContractID || current.plan.Currency != intent.Currency ||
			current.installment.AmountMinor != target.installment.AmountMinor || current.externalMerchantID != intent.MerchantID.String() ||
			current.entitlementID != intent.EntitlementID.String() {
			return cerr.Conflict(fmt.Errorf("settlement economics changed before dispatch"))
		}

		return nil
	}
	accepted, err := w.requestSettlement(ctx, intent, validateNewOperation, func(ctx context.Context, tx repo.Tx) error {
		if err := validateNewOperation(ctx, tx); err != nil {
			return err
		}

		now := uc.clock.Now().UTC()
		installmentQ := uc.installment.Tx(tx)
		_, err := installmentQ.MarkSent(ctx, repo.MarkMerchantSettlementInstallmentSentParams{
			ID: claimed.ID, ClaimOwner: uc.settings.ClaimOwner, ClaimGeneration: claimed.ClaimGeneration,
			DispatchMerchantID: intent.MerchantID.String(), DispatchEntitlementID: intent.EntitlementID.String(),
			ReconcileAt: now.Add(max(uc.settings.ReconcileDelay, uc.settings.ClaimLease)), UpdatedAt: now,
		})
		return err
	})
	if err != nil {
		return err
	}
	uc.logger.WithContext(ctx).Info(log.Text("merchant_settlement.request.accepted", "Financial Core accepted settlement request"),
		log.TextAttr("contract_id", intent.ContractID.String()), log.TextAttr("merchant_id", intent.MerchantID.String()),
		log.TextAttr("entitlement_id", intent.EntitlementID.String()), log.TextAttr("installment_id", intent.InstallmentID.String()),
		log.TextAttr("request_id", intent.Journal.CommandID.String()), log.TextAttr("allocation_id", accepted.AllocationID),
		log.TextAttr("payout_id", accepted.PayoutID), log.TextAttr("payout_attempt_id", accepted.PayoutAttemptID))
	return uc.recordSharedAcceptance(ctx, w, claimed, accepted, result)
}

// recordSharedAcceptance projects the durable FC acceptance onto the existing
// installment read model. Allocation identity lives in the exact receipt and
// is not recreated when the ACK is recovered after a crash.
func (uc *UseCase) recordSharedAcceptance(ctx context.Context, w *SettlementLifecycle, installment model.MerchantSettlementInstallment, accepted extmerchantsettlement.SettlementAcceptance, result *ProcessResult) error {
	accepted, valid := accepted.Normalize()
	if !valid {
		return cerr.ServiceUnavailable(fmt.Errorf("incomplete settlement acceptance"))
	}
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			key := payoutJournalForInstallment(installment.ID)
			execution, err := commandreceipt.SuccessfulFinancialExecutionTx(ctx, tx, w.executions, key.CommandID, settlementPayoutCommand)
			if err != nil {
				return err
			}
			var persisted extmerchantsettlement.SettlementAcceptance
			if err := json.Unmarshal(execution.Result, &persisted); err != nil || persisted != accepted {
				return cerr.IdempotencyConflict(fmt.Errorf("merchantsettlementuc.recordSharedAcceptance: execution differs from accepted payout"))
			}
			planQ := uc.plan.Tx(tx)
			if _, err := planQ.LockByID(ctx, installment.PlanID); err != nil {
				return err
			}
			now := uc.clock.Now().UTC()
			installmentQ := uc.installment.Tx(tx)
			_, err = installmentQ.MarkSent(ctx, repo.MarkMerchantSettlementInstallmentSentParams{
				ID: installment.ID, ClaimGeneration: installment.ClaimGeneration, ReconcileGeneration: installment.ReconcileAttemptCount,
				FinancialSettlementAllocationID: &accepted.AllocationID, FinancialSettlementInstructionID: &accepted.PayoutID,
				FinancialSettlementAttemptID: &accepted.PayoutAttemptID, ReconcileAt: now.Add(uc.settings.ReconcileDelay), UpdatedAt: now,
			})
			return err
		})
	})
	if cerr.IsCode(err, cerr.CodeConflict) && !errors.Is(err, commandreceipt.ErrFinancialEvidenceConflict) {
		// The exact receipt is already journaled. A successor can recover it.
		result.Unresolved++
		return nil
	}
	if err != nil {
		return err
	}
	result.Sent++
	return nil
}

// recoverSharedDispatch recovers only the original command for an installment
// whose send was already durably fenced. Commercial cancellation or refund
// may block new settlement but must not erase the existing command's evidence.
func (uc *UseCase) recoverSharedDispatch(ctx context.Context, w *SettlementLifecycle, leased model.MerchantSettlementInstallment, result *ProcessResult) error {
	const op = "merchantsettlementuc.UseCase.recoverSharedDispatch"
	var target executionTarget
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			planQ := uc.plan.Tx(tx)
			plan, err := planQ.LockByID(ctx, leased.PlanID)
			if err != nil {
				return err
			}
			installmentQ := uc.installment.Tx(tx)
			current, err := installmentQ.LockByID(ctx, leased.ID)
			if err != nil {
				return err
			}
			if !ownsSharedReconciliation(current, leased, uc.clock.Now().UTC()) || current.FinancialSettlementInstructionID != nil || current.PlanID != plan.ID {
				return cerr.Conflict(fmt.Errorf("%s: recovery lease or payout state changed", op))
			}
			target = executionTarget{installment: current, plan: plan, externalMerchantID: derefString(current.DispatchMerchantID), entitlementID: derefString(current.DispatchEntitlementID)}
			return nil
		})
	})
	if err != nil {
		return err
	}
	intent, err := w.payoutIntent(ctx, target)
	if err != nil {
		return err
	}
	// A persisted matching success can be projected locally even after the
	// automatic write budget or rejection fence has stopped dispatch.
	accepted, recovered, err := w.recoverAcceptedPayout(ctx, intent)
	if err != nil {
		return err
	}
	if recovered {
		return uc.recordSharedAcceptance(ctx, w, leased, accepted, result)
	}
	if strings.HasPrefix(derefString(target.installment.LastErrorCode), "manual_review_") {
		return nil // bounded scheduler may inspect local evidence, never resend
	}
	accepted, err = w.requestSettlement(ctx, intent, nil, func(ctx context.Context, tx repo.Tx) error {
		planQ := uc.plan.Tx(tx)
		if _, err := planQ.LockByID(ctx, leased.PlanID); err != nil {
			return err
		}
		installmentQ := uc.installment.Tx(tx)
		current, err := installmentQ.LockByID(ctx, leased.ID)
		if err != nil {
			return err
		}
		if !ownsSharedReconciliation(current, leased, uc.clock.Now().UTC()) || current.FinancialSettlementInstructionID != nil ||
			current.PlanID != leased.PlanID || current.AmountMinor != target.installment.AmountMinor ||
			derefString(current.DispatchMerchantID) != intent.MerchantID.String() || derefString(current.DispatchEntitlementID) != intent.EntitlementID.String() {
			return cerr.Conflict(fmt.Errorf("%s: immutable payout or reconciliation ownership changed", op))
		}
		return nil
	})
	if err != nil {
		return err
	}
	return uc.recordSharedAcceptance(ctx, w, leased, accepted, result)
}

func ownsSharedReconciliation(current, leased model.MerchantSettlementInstallment, now time.Time) bool {
	return current.Status == model.SentMerchantSettlementInstallmentStatus && current.ClaimGeneration == leased.ClaimGeneration &&
		current.ReconcileAttemptCount == leased.ReconcileAttemptCount && current.NextReconcileAt != nil && current.NextReconcileAt.After(now)
}

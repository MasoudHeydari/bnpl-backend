package merchantsettlementuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ErrSettlementInFlight is returned when a settlement installment of the
// contract is claimed by a worker or awaiting a Financial Core outcome, so the
// plan cannot safely change.
var ErrSettlementInFlight = errors.New("merchant settlement: installment execution in flight")

// ErrRecoveryCancellationOverlap indicates a previously dispatched recovery may
// cover the same payout as the requested cancellation. Financial Core must
// reconcile how that coverage affects reversal before BNPL initiates either again.
var ErrRecoveryCancellationOverlap = errors.New("merchant settlement: prior recovery may overlap cancellation")

// CancelOutcome reports whether the settlement plan was canceled.
type CancelOutcome struct {
	// Blocked reports that a worker currently holds an installment claim; no
	// change was written and the caller should retry later.
	Blocked bool
	// Reason explains a blocked outcome.
	Reason string
}

// EnsureCancelableTx rejects starting a contract cancellation while any
// settlement installment of the contract is claimed or sent. It must run in
// the transaction that marks the contract canceling, after the contract lock.
func (uc *UseCase) EnsureCancelableTx(ctx context.Context, tx repo.Tx, contractID model.ContractID) error {
	const op = "merchantsettlementuc.UseCase.EnsureCancelableTx"

	planQ := uc.plan.Tx(tx)
	plan, err := planQ.LockByContractID(ctx, contractID)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("%s: lock settlement plan: %w", op, err)
	}

	installmentQ := uc.installment.Tx(tx)
	installments, err := installmentQ.ListByPlanID(ctx, plan.ID)
	if err != nil {
		return fmt.Errorf("%s: list settlement installments: %w", op, err)
	}

	installments, err = uc.restoreExpiredClaimsTx(ctx, installmentQ, installments)
	if err != nil {
		return err
	}

	if countInFlight(installments) > 0 {
		return cerr.Conflict(fmt.Errorf("%s: %w", op, ErrSettlementInFlight))
	}

	adjustmentQ := uc.adjustment.Tx(tx)
	recovery, err := adjustmentQ.SummaryByPlanID(ctx, plan.ID)
	if err != nil {
		return fmt.Errorf("%s: read recovery exposure: %w", op, err)
	}

	if recovery.CancellationRequiresReview {
		return cerr.Conflict(fmt.Errorf("%s: %w", op, ErrRecoveryCancellationOverlap))
	}

	return nil
}

// CancelForContractTx cancels the unpaid settlement of a contract whose
// cancellation Financial Core accepted. Pending, adjusted, and failed
// installments are canceled; succeeded installments stay as history and
// their total is recorded as recoverable on the plan. Financial Core owns the
// entitlement reversal through the contract cancellation it accepted, so no
// separate entitlement reversal is requested here.
//
// When a worker holds a claim the outcome is Blocked and nothing is written,
// so the caller can retry the whole step after the claim resolves.
func (uc *UseCase) CancelForContractTx(
	ctx context.Context,
	tx repo.Tx,
	contractID model.ContractID,
) (CancelOutcome, error) {
	const op = "merchantsettlementuc.UseCase.CancelForContractTx"

	planQ := uc.plan.Tx(tx)
	plan, err := planQ.LockByContractID(ctx, contractID)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return CancelOutcome{}, nil
	}

	if err != nil {
		return CancelOutcome{}, fmt.Errorf("%s: lock settlement plan: %w", op, err)
	}

	if plan.Status == model.CanceledMerchantSettlementPlanStatus {
		return CancelOutcome{}, nil
	}

	commissionQ := uc.commission.Tx(tx)
	commission, err := commissionQ.LockByContractID(ctx, contractID)
	if err != nil {
		return CancelOutcome{}, fmt.Errorf("%s: lock commission: %w", op, err)
	}

	// A completed plan is historical payout evidence. The commission
	// disposition also provides an idempotent commercial cancellation marker.
	if commission.Status == model.CanceledMerchantCommissionStatus {
		return CancelOutcome{}, nil
	}

	installmentQ := uc.installment.Tx(tx)
	installments, err := installmentQ.ListByPlanID(ctx, plan.ID)
	if err != nil {
		return CancelOutcome{}, fmt.Errorf("%s: list settlement installments: %w", op, err)
	}

	installments, err = uc.restoreExpiredClaimsTx(ctx, installmentQ, installments)
	if err != nil {
		return CancelOutcome{}, err
	}

	for _, installment := range installments {
		if installment.Status == model.ClaimedMerchantSettlementInstallmentStatus {
			return CancelOutcome{
				Blocked: true,
				Reason:  fmt.Sprintf("settlement installment %s is claimed by a worker", installment.ID),
			}, nil
		}
	}

	now := uc.clock.Now().UTC()

	position, err := settlementFinancialPosition(plan, installments, model.MerchantSettlementAdjustmentSummary{}, true)
	if err != nil {
		return CancelOutcome{}, cerr.InternalError(fmt.Errorf("%s: financial position: %w", op, err))
	}
	paid := position.AuthoritativelyPaidAmountMinor
	var (
		canceled int
		inFlight int
	)

	for _, installment := range installments {
		switch installment.Status {
		case model.PendingMerchantSettlementInstallmentStatus,
			model.AdjustedMerchantSettlementInstallmentStatus:
			if _, err = installmentQ.MarkCanceled(ctx, installment.ID, now); err != nil {
				return CancelOutcome{}, fmt.Errorf("%s: cancel installment %d: %w", op, installment.Sequence, err)
			}

			canceled++

		case model.SentMerchantSettlementInstallmentStatus:
			// Financial Core already holds the instruction; reconciliation
			// keeps recording its authoritative outcome.
			inFlight++

		default:
		}
	}

	entry := historyEntry{
		Event:                  "canceled",
		At:                     now.Format(time.RFC3339Nano),
		ReasonCode:             "contract_canceled",
		PaidAmountMinor:        paid,
		RecoverableAmountMinor: paid,
		CanceledInstallments:   canceled,
		InFlightInstallments:   inFlight,
	}

	planMetadata, err := appendHistory(plan.Metadata, entry)
	if err != nil {
		return CancelOutcome{}, fmt.Errorf("%s: %w", op, err)
	}

	nextStatus := plan.Status
	if plan.Status.CanTransitionTo(model.CanceledMerchantSettlementPlanStatus) {
		nextStatus = model.CanceledMerchantSettlementPlanStatus
	}

	if _, err = planQ.UpdateStatus(ctx, repo.UpdateMerchantSettlementPlanStatusParams{
		ID:                     plan.ID,
		Status:                 nextStatus,
		RecoverableAmountMinor: &paid,
		Metadata:               planMetadata,
		UpdatedAt:              now,
	}); err != nil {
		return CancelOutcome{}, fmt.Errorf("%s: cancel settlement plan: %w", op, err)
	}

	if !commission.Status.CanTransitionTo(model.CanceledMerchantCommissionStatus) {
		return CancelOutcome{}, nil
	}

	commissionMetadata, err := appendHistory(commission.Metadata, entry)
	if err != nil {
		return CancelOutcome{}, fmt.Errorf("%s: %w", op, err)
	}

	if _, err = commissionQ.UpdateStatus(ctx, repo.UpdateMerchantCommissionStatusParams{
		ID:        commission.ID,
		Status:    model.CanceledMerchantCommissionStatus,
		Metadata:  commissionMetadata,
		UpdatedAt: now,
	}); err != nil {
		return CancelOutcome{}, fmt.Errorf("%s: cancel commission: %w", op, err)
	}

	adjustmentQ := uc.adjustment.Tx(tx)
	if err = adjustmentQ.SuppressInvalidPendingRecoveries(ctx, plan.ID, now); err != nil {
		return CancelOutcome{}, fmt.Errorf("%s: suppress pending recoveries: %w", op, err)
	}

	return CancelOutcome{}, nil
}

func countInFlight(installments []model.MerchantSettlementInstallment) int {
	count := 0
	for _, installment := range installments {
		if installment.Status == model.ClaimedMerchantSettlementInstallmentStatus ||
			installment.Status == model.SentMerchantSettlementInstallmentStatus {
			count++
		}
	}

	return count
}

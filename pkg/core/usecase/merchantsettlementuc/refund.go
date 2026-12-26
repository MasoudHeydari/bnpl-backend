package merchantsettlementuc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// AdjustmentSourceType is the Financial Core business source type of a
// settlement recovery adjustment.
const AdjustmentSourceType = "merchant_settlement_plan"

const maxAdjustmentKeyLength = 128

// AdjustForRefundInput revises a settlement plan after a purchase refund.
type AdjustForRefundInput struct {
	// ContractID identifies the refunded contract.
	ContractID model.ContractID
	// RemainingGrossAmountMinor is the purchase gross that remains after the
	// refund. It must not exceed the gross of any earlier revision.
	RemainingGrossAmountMinor uint64
	// AdjustmentKey is a stable caller identity of the refund (for example
	// the refund id). Replays with the same key are idempotent.
	AdjustmentKey string
	// ReasonCode is a stable machine reason recorded in history.
	ReasonCode string
}

// AdjustForRefundOutput reports the revised settlement economics.
type AdjustForRefundOutput struct {
	// AlreadyApplied reports that the adjustment key was applied earlier.
	AlreadyApplied bool
	// RevisedCommissionAmountMinor is ApplyBPS(remaining gross, original rate).
	RevisedCommissionAmountMinor uint64
	// RevisedNetAmountMinor is remaining gross minus revised commission.
	RevisedNetAmountMinor uint64
	// PaidAmountMinor is authoritative effective paid at the immutable revision instant.
	PaidAmountMinor uint64
	// RecoverableAmountMinor is the gross overpayment snapshot before prior recoveries.
	RecoverableAmountMinor uint64
	// RecoverableDeltaAmountMinor is the overpayment added by this adjustment.
	RecoverableDeltaAmountMinor uint64
	// RecoverySubmitted reports that Financial Core accepted the recovery.
	RecoverySubmitted bool
}

// AdjustForRefund records a commercial revision and enqueues any required
// recovery in one transaction. Only the worker may send the instruction.
func (uc *UseCase) AdjustForRefund(ctx context.Context, input AdjustForRefundInput) (AdjustForRefundOutput, error) {
	const op = "merchantsettlementuc.UseCase.AdjustForRefund"

	key := strings.TrimSpace(input.AdjustmentKey)
	reason := strings.TrimSpace(input.ReasonCode)
	if reason == "" {
		reason = "purchase_refund"
	}

	if input.ContractID.IsZero() || key == "" || len(key) > maxAdjustmentKeyLength || len(reason) > maxAdjustmentKeyLength || strings.HasPrefix(key, "late_settlement:") {
		return AdjustForRefundOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid adjustment identity", op))
	}

	var output AdjustForRefundOutput
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractQ := uc.contract.Tx(tx)
			contract, err := contractQ.LockByID(ctx, input.ContractID)
			if err != nil {
				return fmt.Errorf("%s: lock contract: %w", op, err)
			}

			output, err = uc.adjustForRefundTx(ctx, tx, contract, refundRevision{
				ContractID:     input.ContractID,
				RemainingGross: input.RemainingGrossAmountMinor,
				Key:            key,
				Reason:         reason,
			})

			return err
		})
	})
	if err != nil {
		return AdjustForRefundOutput{}, err
	}

	return output, nil
}

type refundRevision struct {
	ContractID           model.ContractID
	RemainingGross       uint64
	Key                  string
	Reason               string
	AuthorityFingerprint []byte
}

func (in refundRevision) fingerprint(merchant model.ExternalMerchantID, currency model.Currency, entitlement string) ([]byte, error) {
	const op = "merchantsettlementuc.refundRevision.fingerprint"
	data, err := json.Marshal(struct {
		Revision    refundRevision
		Merchant    model.ExternalMerchantID
		Currency    model.Currency
		Entitlement string
	}{Revision: in, Merchant: merchant, Currency: currency, Entitlement: entitlement})
	if err != nil {
		return nil, fmt.Errorf("%s: encode adjustment identity: %w", op, err)
	}

	digest := sha256.Sum256(data)
	return digest[:], nil
}

func refundOutput(row model.MerchantSettlementAdjustment, replay bool) AdjustForRefundOutput {
	return AdjustForRefundOutput{
		AlreadyApplied:               replay,
		RevisedCommissionAmountMinor: row.RevisedCommissionAmountMinor,
		RevisedNetAmountMinor:        row.RevisedNetAmountMinor,
		PaidAmountMinor:              row.PaidAmountMinor,
		RecoverableAmountMinor:       row.RecoverableAmountMinor,
		RecoverableDeltaAmountMinor:  row.RecoveryDeltaAmountMinor,
		RecoverySubmitted:            row.State == model.MerchantRecoveryAccepted || row.State == model.MerchantRecoverySucceeded,
	}
}

// adjustForRefundTx requires its caller to lock the contract before any
// settlement row, matching cancellation before writing financial adjustments.
func (uc *UseCase) adjustForRefundTx(
	ctx context.Context,
	tx repo.Tx,
	contract model.Contract,
	in refundRevision,
) (AdjustForRefundOutput, error) {
	const op = "merchantsettlementuc.UseCase.adjustForRefundTx"

	contractID, remainingGross, key, reason := in.ContractID, in.RemainingGross, in.Key, in.Reason
	adjustmentQ := uc.adjustment.Tx(tx)

	planQ := uc.plan.Tx(tx)
	commissionQ := uc.commission.Tx(tx)
	installmentQ := uc.installment.Tx(tx)
	merchantProfileQ := uc.merchantProfile.Tx(tx)

	plan, err := planQ.LockByContractID(ctx, contractID)
	if err != nil {
		return AdjustForRefundOutput{}, fmt.Errorf("%s: lock settlement plan: %w", op, err)
	}

	commission, err := commissionQ.LockByContractID(ctx, contractID)
	if err != nil {
		return AdjustForRefundOutput{}, fmt.Errorf("%s: lock commission: %w", op, err)
	}

	merchant, err := merchantProfileQ.GetByID(ctx, plan.MerchantProfileID)
	if err != nil {
		return AdjustForRefundOutput{}, fmt.Errorf("%s: load merchant: %w", op, err)
	}

	entitlement := entitlementString(contract.FinancialMerchantEntitlementID)
	previous, err := adjustmentQ.FindAdjustment(ctx, key)
	if err == nil {
		fingerprint, err := in.fingerprint(previous.ExternalMerchantID, previous.Currency, previous.MerchantEntitlementID)
		if err != nil {
			return AdjustForRefundOutput{}, err
		}

		if !bytes.Equal(previous.Fingerprint, fingerprint) {
			return AdjustForRefundOutput{}, cerr.IdempotencyConflict(fmt.Errorf("%s: adjustment payload differs from the original", op))
		}

		return refundOutput(previous, true), nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return AdjustForRefundOutput{}, fmt.Errorf("%s: find existing adjustment: %w", op, err)
	}

	fingerprint, err := in.fingerprint(merchant.ExternalMerchantID, plan.Currency, entitlement)
	if err != nil {
		return AdjustForRefundOutput{}, err
	}

	summary, err := adjustmentQ.SummaryByPlanID(ctx, plan.ID)
	if err != nil {
		return AdjustForRefundOutput{}, fmt.Errorf("%s: read immutable commercial history: %w", op, err)
	}

	currentGross := plan.GrossPurchaseAmountMinor
	if summary.Latest != nil {
		currentGross = summary.Latest.RevisedGrossAmountMinor
	}

	// A completed plan can be the immutable history of a canceled contract.
	// Commercial cancellation is independent of that historical execution result.
	canceled := contract.Status == model.CanceledContractStatus ||
		commission.Status == model.CanceledMerchantCommissionStatus ||
		plan.Status == model.CanceledMerchantSettlementPlanStatus
	if canceled && len(in.AuthorityFingerprint) == 0 {
		return AdjustForRefundOutput{}, cerr.Conflict(fmt.Errorf("%s: settlement plan is canceled", op))
	}

	if !canceled && contract.Status == model.CancelingContractStatus {
		return AdjustForRefundOutput{}, cerr.Conflict(fmt.Errorf("%s: %w", op, ErrSettlementInFlight))
	}

	if remainingGross >= currentGross {
		return AdjustForRefundOutput{}, cerr.InvalidArgument(
			fmt.Errorf("%s: remaining gross must decrease from the current revision", op),
		)
	}

	installments, err := installmentQ.ListByPlanID(ctx, plan.ID)
	if err != nil {
		return AdjustForRefundOutput{}, fmt.Errorf("%s: list settlement installments: %w", op, err)
	}

	installments, err = uc.restoreExpiredClaimsTx(ctx, installmentQ, installments)
	if err != nil {
		return AdjustForRefundOutput{}, fmt.Errorf("%s: restore expired undispatched claims: %w", op, err)
	}

	position, err := settlementFinancialPosition(plan, installments, summary, canceled)
	if err != nil {
		return AdjustForRefundOutput{}, cerr.InternalError(fmt.Errorf("%s: financial position: %w", op, err))
	}

	paid := position.AuthoritativelyPaidAmountMinor
	var (
		failed bool
		unpaid []model.MerchantSettlementInstallment
	)

	for _, installment := range installments {
		switch installment.Status {
		case model.ClaimedMerchantSettlementInstallmentStatus,
			model.SentMerchantSettlementInstallmentStatus:
			if !canceled {
				return AdjustForRefundOutput{}, cerr.Conflict(fmt.Errorf("%s: %w", op, ErrSettlementInFlight))
			}

		case model.SucceededMerchantSettlementInstallmentStatus:
			failed = failed || CurrentInstallmentPayout(installment).Status == "reversed"

		case model.FailedMerchantSettlementInstallmentStatus:
			failed = true

		case model.PendingMerchantSettlementInstallmentStatus, model.AdjustedMerchantSettlementInstallmentStatus:
			unpaid = append(unpaid, installment)

		default:
		}
	}

	revisedCommission, err := model.ApplyBPS(remainingGross, model.RateBPS(commission.CommissionRateBPS))
	if err != nil {
		return AdjustForRefundOutput{}, cerr.InternalError(fmt.Errorf("%s: revised commission: %w", op, err))
	}

	revisedNet, err := model.SubtractAmountMinor(remainingGross, revisedCommission)
	if err != nil {
		return AdjustForRefundOutput{}, cerr.InternalError(fmt.Errorf("%s: revised net: %w", op, err))
	}

	var remainingNet, recoverable uint64
	if revisedNet >= paid {
		remainingNet = revisedNet - paid
	} else {
		recoverable = paid - revisedNet
	}

	var manualPayable uint64
	if canceled {
		remainingNet = 0
	}

	// FC allocation capacity is consumed on acceptance, including a failed
	// payout. A refund may shrink a genuinely unallocated scheduled share,
	// but may not move the already allocated failure into a fresh request.
	var unallocated uint64
	for _, installment := range unpaid {
		unallocated, err = model.AddAmountMinor(unallocated, installment.AmountMinor)
		if err != nil {
			return AdjustForRefundOutput{}, cerr.InternalError(fmt.Errorf("%s: unallocated settlement amount: %w", op, err))
		}
	}
	if remainingNet > unallocated {
		if !failed {
			return AdjustForRefundOutput{}, cerr.Conflict(fmt.Errorf("%s: payable exceeds unallocated schedule", op))
		}
		manualPayable = remainingNet - unallocated
		remainingNet = unallocated
	}

	amounts, err := distributeByShare(remainingNet, unpaid)
	if err != nil {
		return AdjustForRefundOutput{}, cerr.InternalError(fmt.Errorf("%s: %w", op, err))
	}

	now := uc.clock.Now().UTC()
	open := 0

	for i, installment := range unpaid {
		if amounts[i] == 0 {
			if _, err = installmentQ.MarkCanceled(ctx, installment.ID, now); err != nil {
				return AdjustForRefundOutput{}, fmt.Errorf("%s: cancel installment %d: %w", op, installment.Sequence, err)
			}

			continue
		}

		open++

		if amounts[i] == installment.AmountMinor && installment.Status == model.AdjustedMerchantSettlementInstallmentStatus {
			continue
		}

		// A concurrent claim wins the row lock first; AdjustAmount then
		// reports a conflict and the whole revision rolls back.
		if _, err = installmentQ.AdjustAmount(ctx, installment.ID, amounts[i], now); err != nil {
			return AdjustForRefundOutput{}, fmt.Errorf("%s: adjust installment %d: %w", op, installment.Sequence, err)
		}
	}

	var delta uint64
	if !canceled && recoverable > position.GrossOverpaymentAmountMinor {
		exposure, err := model.AddAmountMinor(summary.PendingAmountMinor, summary.DispatchedExposureAmountMinor)
		if err != nil {
			return AdjustForRefundOutput{}, cerr.InternalError(fmt.Errorf("%s: recovery exposure: %w", op, err))
		}

		delta = min(recoverable-position.GrossOverpaymentAmountMinor, recoverable-min(recoverable, exposure))
		for _, installment := range installments {
			if installment.PayoutStatusConflict {
				delta = 0
				break
			}
		}
	}

	entry := historyEntry{
		Event:                        "refund_adjusted",
		At:                           now.Format(time.RFC3339Nano),
		AdjustmentKey:                key,
		ReasonCode:                   reason,
		RevisedGrossAmountMinor:      remainingGross,
		RevisedCommissionAmountMinor: revisedCommission,
		RevisedNetAmountMinor:        revisedNet,
		PaidAmountMinor:              paid,
		RecoverableAmountMinor:       recoverable,
		RecoverableDeltaAmountMinor:  delta,
		CanceledInstallments:         len(unpaid) - open,
	}

	if canceled {
		entry.Event = "refund_recorded_after_cancellation"
	}

	planMetadata, err := appendHistory(plan.Metadata, entry)
	if err != nil {
		return AdjustForRefundOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	nextPlanStatus := plan.Status
	switch {
	case open == 0 && manualPayable == 0 && summary.SucceededAmountMinor <= recoverable && plan.Status.CanTransitionTo(model.CompletedMerchantSettlementPlanStatus):
		nextPlanStatus = model.CompletedMerchantSettlementPlanStatus

	case plan.Status.CanTransitionTo(model.AdjustedMerchantSettlementPlanStatus):
		nextPlanStatus = model.AdjustedMerchantSettlementPlanStatus

	default:
	}

	planRecoverable := recoverable
	if canceled {
		planRecoverable = plan.RecoverableAmountMinor
	}

	_, err = planQ.UpdateStatus(ctx, repo.UpdateMerchantSettlementPlanStatusParams{
		ID:                     plan.ID,
		Status:                 nextPlanStatus,
		RecoverableAmountMinor: &planRecoverable,
		Metadata:               planMetadata,
		UpdatedAt:              now,
	})
	if err != nil {
		return AdjustForRefundOutput{}, fmt.Errorf("%s: update settlement plan: %w", op, err)
	}

	commissionMetadata, err := appendHistory(commission.Metadata, entry)
	if err != nil {
		return AdjustForRefundOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	nextCommission := commission.Status
	if !canceled {
		if err = commission.Status.ValidateTransitionTo(model.AdjustedMerchantCommissionStatus); err != nil {
			return AdjustForRefundOutput{}, cerr.Conflict(fmt.Errorf("%s: %w", op, err))
		}

		nextCommission = model.AdjustedMerchantCommissionStatus
	}

	_, err = commissionQ.UpdateStatus(ctx, repo.UpdateMerchantCommissionStatusParams{
		ID: commission.ID, Status: nextCommission, Metadata: commissionMetadata, UpdatedAt: now,
	})
	if err != nil {
		return AdjustForRefundOutput{}, fmt.Errorf("%s: update commission: %w", op, err)
	}

	state := model.MerchantRecoveryNotRequired
	if delta > 0 {
		if strings.TrimSpace(entitlement) == "" {
			return AdjustForRefundOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: missing financial entitlement", op))
		}

		state = model.MerchantRecoveryPending
	}

	row, err := adjustmentQ.InsertAdjustment(ctx, model.MerchantSettlementAdjustment{
		PlanID: plan.ID, ContractID: contractID, CommandKey: key, Fingerprint: fingerprint,
		ReasonCode: reason, ExternalMerchantID: merchant.ExternalMerchantID, MerchantEntitlementID: entitlement,
		Currency: plan.Currency, OriginalGrossAmountMinor: plan.GrossPurchaseAmountMinor, PriorGrossAmountMinor: currentGross,
		RevisedGrossAmountMinor: remainingGross, CommissionRateBPS: model.RateBPS(commission.CommissionRateBPS),
		RevisedCommissionAmountMinor: revisedCommission, RevisedNetAmountMinor: revisedNet, PaidAmountMinor: paid,
		RecoverableAmountMinor: recoverable, RecoveryDeltaAmountMinor: delta, ManualPayableAmountMinor: manualPayable,
		FinancialIdempotencyKey: AdjustmentIdempotencyKey(plan.ID, key), State: state,
		CreatedAt: now, UpdatedAt: now, NextAttemptAt: now,
	})
	if err != nil {
		return AdjustForRefundOutput{}, fmt.Errorf("%s: persist commercial revision and recovery: %w", op, err)
	}

	return refundOutput(row, false), nil
}

// distributeByShare splits amount across installments proportionally to
// their share_bps; the deterministic remainder goes to the last installment.
func distributeByShare(amount uint64, installments []model.MerchantSettlementInstallment) ([]uint64, error) {
	const op = "merchantsettlementuc.distributeByShare"

	out := make([]uint64, len(installments))
	if amount == 0 {
		return out, nil
	}

	if len(installments) == 0 {
		return nil, fmt.Errorf("%s: unpaid net %d has no unpaid installment", op, amount)
	}

	total := new(big.Int)
	for _, installment := range installments {
		total.Add(total, big.NewInt(int64(installment.ShareBPS)))
	}

	if total.Sign() <= 0 {
		return nil, fmt.Errorf("%s: unpaid installments have no share", op)
	}

	var allocated uint64
	for i, installment := range installments {
		if i == len(installments)-1 {
			out[i] = amount - allocated

			break
		}

		part := new(big.Int).SetUint64(amount)
		part.Mul(part, big.NewInt(int64(installment.ShareBPS)))
		part.Quo(part, total)

		out[i] = part.Uint64()
		allocated += out[i]
	}

	// Proportional rounding or a previously reduced share cannot increase
	// any individual allocation. Redistribute only within the still-unused
	// headroom of the same original shares.
	var overflow uint64
	for i, installment := range installments {
		if out[i] > installment.AmountMinor {
			overflow += out[i] - installment.AmountMinor
			out[i] = installment.AmountMinor
		}
	}
	for i, installment := range installments {
		add := min(overflow, installment.AmountMinor-out[i])
		out[i] += add
		overflow -= add
	}
	if overflow != 0 {
		return nil, fmt.Errorf("%s: payable exceeds unallocated installment capacity", op)
	}

	return out, nil
}

// AdjustmentIdempotencyKey is the Financial Core Adjust key of one refund
// revision of a settlement plan.
func AdjustmentIdempotencyKey(planID model.MerchantSettlementPlanID, adjustmentKey string) string {
	return fmt.Sprintf("%s_adjustment:%s:%s", IdempotencyKeyPrefix, planID, adjustmentKey)
}

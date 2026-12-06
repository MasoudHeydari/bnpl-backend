package merchantsettlementuc

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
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
	// PaidAmountMinor is the total of succeeded installments (never rewritten).
	PaidAmountMinor uint64
	// RecoverableAmountMinor is the plan's cumulative overpayment.
	RecoverableAmountMinor uint64
	// RecoverableDeltaAmountMinor is the overpayment added by this adjustment.
	RecoverableDeltaAmountMinor uint64
	// RecoverySubmitted reports that Financial Core accepted the recovery.
	RecoverySubmitted bool
	// RecoveryNotSupported reports that Financial Core does not support
	// recovery yet; the recoverable amount is recorded locally only.
	RecoveryNotSupported bool
}

type refundRecovery struct {
	plan               model.MerchantSettlementPlan
	externalMerchantID string
	entitlementID      string
}

// AdjustForRefund recomputes commission on the remaining gross with the
// originally assessed rate, re-distributes the remaining unpaid net over the
// unpaid installments, and records any overpayment as recoverable on the
// plan. Succeeded installment amounts are never rewritten.
//
// It fails closed with a conflict while any installment is claimed, sent, or
// failed, because their amounts are bound to an issued Financial Core key.
// Recovery is submitted to Financial Core after the transaction commits.
func (uc *UseCase) AdjustForRefund(ctx context.Context, input AdjustForRefundInput) (AdjustForRefundOutput, error) {
	const op = "merchantsettlementuc.UseCase.AdjustForRefund"

	key := strings.TrimSpace(input.AdjustmentKey)
	if key == "" || len(key) > maxAdjustmentKeyLength {
		return AdjustForRefundOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: adjustment key is required", op))
	}

	reason := strings.TrimSpace(input.ReasonCode)
	if reason == "" {
		reason = "purchase_refund"
	}

	var (
		output   AdjustForRefundOutput
		recovery refundRecovery
	)

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var err error
			output, recovery, err = uc.adjustForRefundTx(
				ctx,
				tx,
				input.ContractID,
				input.RemainingGrossAmountMinor,
				key,
				reason,
			)

			return err
		})
	})
	if err != nil {
		return AdjustForRefundOutput{}, err
	}

	if output.RecoverableDeltaAmountMinor == 0 {
		return output, nil
	}

	recoverableMinor, err := model.AmountMinorInt64(output.RecoverableDeltaAmountMinor)
	if err != nil {
		return output, cerr.InternalError(fmt.Errorf("%s: recoverable amount: %w", op, err))
	}

	_, err = uc.client.Adjust(ctx, extmerchantsettlement.AdjustInput{
		IdempotencyKey:         AdjustmentIdempotencyKey(recovery.plan.ID, key),
		SourceType:             AdjustmentSourceType,
		SourceID:               recovery.plan.ID.String(),
		ExternalMerchantID:     recovery.externalMerchantID,
		MerchantEntitlementID:  recovery.entitlementID,
		Currency:               string(recovery.plan.Currency),
		RecoverableAmountMinor: recoverableMinor,
		ReasonCode:             reason,
	})
	if errors.Is(err, extmerchantsettlement.ErrNotSupported) {
		output.RecoveryNotSupported = true

		return output, nil
	}

	if err != nil {
		// The local revision is committed; replaying the same adjustment key
		// resubmits the same recovery idempotently.
		return output, fmt.Errorf("%s: submit recovery: %w", op, err)
	}

	output.RecoverySubmitted = true

	return output, nil
}

func (uc *UseCase) adjustForRefundTx(
	ctx context.Context,
	tx repo.Tx,
	contractID model.ContractID,
	remainingGross uint64,
	key string,
	reason string,
) (AdjustForRefundOutput, refundRecovery, error) {
	const op = "merchantsettlementuc.UseCase.adjustForRefundTx"

	planQ := uc.plan.Tx(tx)
	commissionQ := uc.commission.Tx(tx)
	installmentQ := uc.installment.Tx(tx)
	contractQ := uc.contract.Tx(tx)
	merchantProfileQ := uc.merchantProfile.Tx(tx)

	plan, err := planQ.LockByContractID(ctx, contractID)
	if err != nil {
		return AdjustForRefundOutput{}, refundRecovery{}, fmt.Errorf("%s: lock settlement plan: %w", op, err)
	}

	commission, err := commissionQ.LockByContractID(ctx, contractID)
	if err != nil {
		return AdjustForRefundOutput{}, refundRecovery{}, fmt.Errorf("%s: lock commission: %w", op, err)
	}

	contract, err := contractQ.GetByID(ctx, contractID)
	if err != nil {
		return AdjustForRefundOutput{}, refundRecovery{}, fmt.Errorf("%s: load contract: %w", op, err)
	}

	merchant, err := merchantProfileQ.GetByID(ctx, plan.MerchantProfileID)
	if err != nil {
		return AdjustForRefundOutput{}, refundRecovery{}, fmt.Errorf("%s: load merchant: %w", op, err)
	}

	recovery := refundRecovery{
		plan:               plan,
		externalMerchantID: merchant.ExternalMerchantID.String(),
		entitlementID:      derefString(contract.FinancialMerchantEntitlementID),
	}

	_, history, err := readHistory(plan.Metadata)
	if err != nil {
		return AdjustForRefundOutput{}, refundRecovery{}, fmt.Errorf("%s: %w", op, err)
	}

	currentGross := plan.GrossPurchaseAmountMinor
	for _, entry := range history {
		if entry.Event != "refund_adjusted" {
			continue
		}

		if entry.AdjustmentKey == key {
			if entry.RevisedGrossAmountMinor != remainingGross {
				return AdjustForRefundOutput{}, refundRecovery{}, cerr.IdempotencyConflict(
					fmt.Errorf("%s: adjustment key was applied with a different remaining gross", op),
				)
			}

			return AdjustForRefundOutput{
				AlreadyApplied:               true,
				RevisedCommissionAmountMinor: entry.RevisedCommissionAmountMinor,
				RevisedNetAmountMinor:        entry.RevisedNetAmountMinor,
				PaidAmountMinor:              entry.PaidAmountMinor,
				RecoverableAmountMinor:       entry.RecoverableAmountMinor,
				RecoverableDeltaAmountMinor:  entry.RecoverableDeltaAmountMinor,
			}, recovery, nil
		}

		currentGross = entry.RevisedGrossAmountMinor
	}

	if plan.Status == model.CanceledMerchantSettlementPlanStatus || commission.Status == model.CanceledMerchantCommissionStatus {
		return AdjustForRefundOutput{}, refundRecovery{}, cerr.Conflict(fmt.Errorf("%s: settlement plan is canceled", op))
	}

	if remainingGross > currentGross {
		return AdjustForRefundOutput{}, refundRecovery{}, cerr.InvalidArgument(
			fmt.Errorf("%s: remaining gross exceeds the current revised gross", op),
		)
	}

	installments, err := installmentQ.ListByPlanID(ctx, plan.ID)
	if err != nil {
		return AdjustForRefundOutput{}, refundRecovery{}, fmt.Errorf("%s: list settlement installments: %w", op, err)
	}

	var (
		paid   uint64
		unpaid []model.MerchantSettlementInstallment
	)

	for _, installment := range installments {
		switch installment.Status {
		case model.ClaimedMerchantSettlementInstallmentStatus,
			model.SentMerchantSettlementInstallmentStatus,
			model.FailedMerchantSettlementInstallmentStatus:
			return AdjustForRefundOutput{}, refundRecovery{}, cerr.Conflict(fmt.Errorf("%s: %w", op, ErrSettlementInFlight))

		case model.SucceededMerchantSettlementInstallmentStatus:
			paid, err = model.AddAmountMinor(paid, installment.AmountMinor)
			if err != nil {
				return AdjustForRefundOutput{}, refundRecovery{}, cerr.InternalError(fmt.Errorf("%s: paid: %w", op, err))
			}

		case model.PendingMerchantSettlementInstallmentStatus, model.AdjustedMerchantSettlementInstallmentStatus:
			unpaid = append(unpaid, installment)

		default:
		}
	}

	revisedCommission, err := model.ApplyBPS(remainingGross, model.RateBPS(commission.CommissionRateBPS))
	if err != nil {
		return AdjustForRefundOutput{}, refundRecovery{}, cerr.InternalError(fmt.Errorf("%s: revised commission: %w", op, err))
	}

	revisedNet, err := model.SubtractAmountMinor(remainingGross, revisedCommission)
	if err != nil {
		return AdjustForRefundOutput{}, refundRecovery{}, cerr.InternalError(fmt.Errorf("%s: revised net: %w", op, err))
	}

	var remainingNet, recoverable uint64
	if revisedNet >= paid {
		remainingNet = revisedNet - paid
	} else {
		recoverable = paid - revisedNet
	}

	amounts, err := distributeByShare(remainingNet, unpaid)
	if err != nil {
		return AdjustForRefundOutput{}, refundRecovery{}, cerr.InternalError(fmt.Errorf("%s: %w", op, err))
	}

	now := uc.clock.Now().UTC()
	open := 0

	for i, installment := range unpaid {
		if amounts[i] == 0 {
			if _, err = installmentQ.MarkCanceled(ctx, installment.ID, now); err != nil {
				return AdjustForRefundOutput{}, refundRecovery{}, fmt.Errorf("%s: cancel installment %d: %w", op, installment.Sequence, err)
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
			return AdjustForRefundOutput{}, refundRecovery{}, fmt.Errorf("%s: adjust installment %d: %w", op, installment.Sequence, err)
		}
	}

	var delta uint64
	if recoverable > plan.RecoverableAmountMinor {
		delta = recoverable - plan.RecoverableAmountMinor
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

	planMetadata, err := appendHistory(plan.Metadata, entry)
	if err != nil {
		return AdjustForRefundOutput{}, refundRecovery{}, fmt.Errorf("%s: %w", op, err)
	}

	nextPlanStatus := plan.Status
	switch {
	case open == 0 && plan.Status.CanTransitionTo(model.CompletedMerchantSettlementPlanStatus):
		nextPlanStatus = model.CompletedMerchantSettlementPlanStatus

	case plan.Status.CanTransitionTo(model.AdjustedMerchantSettlementPlanStatus):
		nextPlanStatus = model.AdjustedMerchantSettlementPlanStatus

	default:
	}

	updatedPlan, err := planQ.UpdateStatus(ctx, repo.UpdateMerchantSettlementPlanStatusParams{
		ID:                     plan.ID,
		Status:                 nextPlanStatus,
		RecoverableAmountMinor: &recoverable,
		Metadata:               planMetadata,
		UpdatedAt:              now,
	})
	if err != nil {
		return AdjustForRefundOutput{}, refundRecovery{}, fmt.Errorf("%s: update settlement plan: %w", op, err)
	}

	commissionMetadata, err := appendHistory(commission.Metadata, entry)
	if err != nil {
		return AdjustForRefundOutput{}, refundRecovery{}, fmt.Errorf("%s: %w", op, err)
	}

	if err = commission.Status.ValidateTransitionTo(model.AdjustedMerchantCommissionStatus); err != nil {
		return AdjustForRefundOutput{}, refundRecovery{}, cerr.Conflict(fmt.Errorf("%s: %w", op, err))
	}

	if _, err = commissionQ.UpdateStatus(ctx, repo.UpdateMerchantCommissionStatusParams{
		ID:        commission.ID,
		Status:    model.AdjustedMerchantCommissionStatus,
		Metadata:  commissionMetadata,
		UpdatedAt: now,
	}); err != nil {
		return AdjustForRefundOutput{}, refundRecovery{}, fmt.Errorf("%s: update commission: %w", op, err)
	}

	recovery.plan = updatedPlan

	return AdjustForRefundOutput{
		RevisedCommissionAmountMinor: revisedCommission,
		RevisedNetAmountMinor:        revisedNet,
		PaidAmountMinor:              paid,
		RecoverableAmountMinor:       recoverable,
		RecoverableDeltaAmountMinor:  delta,
	}, recovery, nil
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

	return out, nil
}

// AdjustmentIdempotencyKey is the Financial Core Adjust key of one refund
// revision of a settlement plan.
func AdjustmentIdempotencyKey(planID model.MerchantSettlementPlanID, adjustmentKey string) string {
	return fmt.Sprintf("%s_adjustment:%s:%s", IdempotencyKeyPrefix, planID, adjustmentKey)
}

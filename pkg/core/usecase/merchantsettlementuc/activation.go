package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	settlementpolicy "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// ErrFinancialCoreFeeNotEnabled is returned before the Financial Core
// entitlement call when the assessed commission is non-zero but sending a
// merchant transaction fee is not enabled. Activation fails closed; the
// commission is never silently replaced by zero.
var ErrFinancialCoreFeeNotEnabled = errors.New(
	"merchant settlement: non-zero merchant transaction fee is not enabled for financial core",
)

// IdempotencyKeyPrefix prefixes every settlement installment Execute key.
const IdempotencyKeyPrefix = "bnpl:merchant_settlement"

// ActivationQuote is the commission assessed for one contract before the
// Financial Core entitlement call, plus the settlement schedule template that
// is applied once the activation instant is known.
//
// The zero value is an unassessed quote: a zero merchant transaction fee and
// no settlement plan.
type ActivationQuote struct {
	assessed   bool
	settlement settlementpolicy.Evaluator

	// ContractID is the contract being activated.
	ContractID model.ContractID
	// MerchantProfileID identifies the merchant BNPL profile.
	MerchantProfileID model.MerchantProfileID
	// PurchaseChannel drove the commission rate selection.
	PurchaseChannel model.PurchaseChannel
	// FinancingPlanCode is the optional plan identity used in policy facts.
	FinancingPlanCode string
	// GrossAmountMinor is the full purchase amount including upfront cash.
	GrossAmountMinor uint64
	// CommissionRateBPS is the assessed commission rate.
	CommissionRateBPS model.RateBPS
	// CommissionAmountMinor is ApplyBPS(gross, rate).
	CommissionAmountMinor uint64
	// CommissionUsedDefault reports that default_rate_bps applied.
	CommissionUsedDefault bool
	// Currency is the contract currency.
	Currency model.Currency
	// CommissionPolicy identifies the merchant_commission policy version.
	CommissionPolicy policy.Ref
	// SettlementPolicy identifies the merchant_settlement policy version.
	SettlementPolicy policy.Ref
}

// Assessed reports whether commission was assessed for this activation.
func (q ActivationQuote) Assessed() bool { return q.assessed }

// MerchantTransactionFeeAmountMinor is the Option A merchant transaction fee
// sent with the merchant entitlement.
func (q ActivationQuote) MerchantTransactionFeeAmountMinor() uint64 {
	if !q.assessed {
		return 0
	}

	return q.CommissionAmountMinor
}

// QuoteActivation assesses merchant commission for a contract that is about to
// be recognized by Financial Core. It runs in a short transaction and never
// calls Financial Core.
//
// The first assessment is pinned before it is returned, so every retry of the
// entitlement call (and the later activation record) replays the exact fee and
// settlement policy version Financial Core may already have recognized, even
// when the current policy has since changed or been withdrawn. A pin is
// honored even when assessment has been disabled in the meantime.
//
// A missing or invalid policy fails closed. A non-zero commission while the
// Financial Core fee gate is closed returns ErrFinancialCoreFeeNotEnabled
// (service unavailable) so the entitlement call is never made.
func (uc *UseCase) QuoteActivation(ctx context.Context, contract model.Contract) (ActivationQuote, error) {
	const op = "merchantsettlementuc.UseCase.QuoteActivation"

	if contract.ID.IsZero() || contract.MerchantProfileID.IsZero() || contract.DecisionID.IsZero() {
		return ActivationQuote{}, cerr.InternalError(fmt.Errorf("%s: contract identities are required", op))
	}

	if err := model.ValidatePositiveAmountMinor(contract.RequestedAmountMinor); err != nil {
		return ActivationQuote{}, cerr.InternalError(fmt.Errorf("%s: gross purchase amount: %w", op, err))
	}

	var quote ActivationQuote

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			commissionQ := uc.commission.Tx(tx)
			pinned, err := commissionQ.GetQuoteByContractID(ctx, contract.ID)
			if err == nil {
				quote, err = uc.replayPinnedQuote(ctx, tx, contract, pinned)
				return err
			}

			if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return fmt.Errorf("%s: load pinned quote: %w", op, err)
			}

			if !uc.settings.AssessmentEnabled {
				return nil
			}

			quote, err = uc.assessCurrentQuote(ctx, tx, contract)
			if err != nil {
				return err
			}

			pinned, err = commissionQ.PinQuote(ctx, quote.pin(uc.clock.Now().UTC()))
			if err != nil {
				return fmt.Errorf("%s: pin quote: %w", op, err)
			}

			quote, err = uc.replayPinnedQuote(ctx, tx, contract, pinned)

			return err
		})
	})
	if err != nil {
		return ActivationQuote{}, err
	}

	return quote, nil
}

// assessCurrentQuote resolves the current merchant policies for a contract
// that has no pinned quote and checks the Financial Core fee gate.
func (uc *UseCase) assessCurrentQuote(
	ctx context.Context,
	tx repo.Tx,
	contract model.Contract,
) (ActivationQuote, error) {
	const op = "merchantsettlementuc.UseCase.assessCurrentQuote"

	allocationQ := uc.checkoutDecisionAllocation.Tx(tx)
	allocation, err := allocationQ.GetByDecisionID(ctx, contract.DecisionID)
	if err != nil {
		return ActivationQuote{}, fmt.Errorf("%s: load checkout allocation: %w", op, err)
	}

	financingPlanCode := contract.FinancingPlanCode
	if financingPlanCode == "" {
		financingPlanCode = allocation.FinancingPlanCode
	}

	if err := model.ValidateFinancingPlanCode(financingPlanCode); err != nil {
		return ActivationQuote{}, fmt.Errorf("%s: frozen financing_plan_code: %w", op, err)
	}

	quote := ActivationQuote{
		assessed:          true,
		ContractID:        contract.ID,
		MerchantProfileID: contract.MerchantProfileID,
		PurchaseChannel:   allocation.PurchaseChannel,
		FinancingPlanCode: financingPlanCode,
		GrossAmountMinor:  contract.RequestedAmountMinor,
		Currency:          contract.Currency,
	}

	commissionPolicy, commissionRef, err := uc.policies.CurrentMerchantCommission(
		ctx,
		tx,
		policymanagementuc.MerchantCommissionQuery{
			MerchantProfileID: contract.MerchantProfileID,
			PurchaseChannel:   quote.PurchaseChannel,
			FinancingPlanCode: quote.FinancingPlanCode,
		},
	)
	if err != nil {
		return ActivationQuote{}, fmt.Errorf("%s: resolve merchant commission: %w", op, err)
	}

	evaluation, err := commissionPolicy.Evaluate(quote.PurchaseChannel)
	if err != nil {
		return ActivationQuote{}, cerr.ServiceUnavailable(fmt.Errorf("%s: evaluate merchant commission: %w", op, err))
	}

	if evaluation.Currency != contract.Currency {
		return ActivationQuote{}, cerr.ServiceUnavailable(fmt.Errorf(
			"%s: merchant commission currency %q does not match contract currency %q",
			op,
			evaluation.Currency,
			contract.Currency,
		))
	}

	_, settlementRef, err := uc.policies.CurrentMerchantSettlement(
		ctx,
		tx,
		policymanagementuc.MerchantSettlementQuery{
			MerchantProfileID: contract.MerchantProfileID,
			FinancingPlanCode: quote.FinancingPlanCode,
		},
	)
	if err != nil {
		return ActivationQuote{}, fmt.Errorf("%s: resolve merchant settlement: %w", op, err)
	}

	commission, err := model.ApplyBPS(quote.GrossAmountMinor, evaluation.RateBPS)
	if err != nil {
		return ActivationQuote{}, cerr.InternalError(fmt.Errorf("%s: apply commission rate: %w", op, err))
	}

	quote.CommissionRateBPS = evaluation.RateBPS
	quote.CommissionAmountMinor = commission
	quote.CommissionUsedDefault = evaluation.UsedDefault
	quote.CommissionPolicy = commissionRef
	quote.SettlementPolicy = settlementRef

	if commission > 0 && !uc.settings.FinancialCoreFeeEnabled {
		return ActivationQuote{}, cerr.ServiceUnavailable(fmt.Errorf("%s: %w", op, ErrFinancialCoreFeeNotEnabled))
	}

	return quote, nil
}

// replayPinnedQuote rebuilds the activation quote from its pin. The settlement
// schedule is loaded by exact historical version, never from current
// assignments. The fee gate is still enforced: a pinned non-zero fee is never
// zeroed, but it is not sent while the gate is closed either.
func (uc *UseCase) replayPinnedQuote(
	ctx context.Context,
	tx repo.Tx,
	contract model.Contract,
	pinned model.MerchantCommissionQuote,
) (ActivationQuote, error) {
	const op = "merchantsettlementuc.UseCase.replayPinnedQuote"

	if pinned.MerchantProfileID != contract.MerchantProfileID ||
		pinned.GrossPurchaseAmountMinor != contract.RequestedAmountMinor ||
		pinned.Currency != contract.Currency {
		return ActivationQuote{}, cerr.Conflict(fmt.Errorf("%s: pinned quote does not match contract", op))
	}

	if pinned.CommissionAmountMinor > 0 && !uc.settings.FinancialCoreFeeEnabled {
		return ActivationQuote{}, cerr.ServiceUnavailable(fmt.Errorf("%s: %w", op, ErrFinancialCoreFeeNotEnabled))
	}

	settlementRef := policy.Ref{ID: pinned.SettlementPolicyID, Version: pinned.SettlementPolicyVersion}

	settlement, err := uc.policies.HistoricalMerchantSettlement(ctx, tx, settlementRef)
	if err != nil {
		return ActivationQuote{}, cerr.ServiceUnavailable(
			fmt.Errorf("%s: load pinned merchant settlement: %w", op, err),
		)
	}

	// Probe the schedule and allocation now so an unusable template fails
	// before Financial Core is asked to recognize the entitlement.
	schedule, err := settlement.Evaluate(uc.clock.Now())
	if err != nil {
		return ActivationQuote{}, cerr.ServiceUnavailable(fmt.Errorf("%s: evaluate merchant settlement: %w", op, err))
	}

	net, err := model.SubtractAmountMinor(pinned.GrossPurchaseAmountMinor, pinned.CommissionAmountMinor)
	if err != nil {
		return ActivationQuote{}, cerr.InternalError(fmt.Errorf("%s: net settlement amount: %w", op, err))
	}

	shares := make([]model.RateBPS, len(schedule.Items))
	for i, item := range schedule.Items {
		shares[i] = item.ShareBPS
	}

	if _, err = model.AllocateNetByShareBPS(net, shares); err != nil {
		return ActivationQuote{}, cerr.ServiceUnavailable(fmt.Errorf("%s: allocate net settlement: %w", op, err))
	}

	return ActivationQuote{
		assessed:              true,
		settlement:            settlement,
		ContractID:            pinned.ContractID,
		MerchantProfileID:     pinned.MerchantProfileID,
		PurchaseChannel:       pinned.PurchaseChannel,
		FinancingPlanCode:     pinned.FinancingPlanCode,
		GrossAmountMinor:      pinned.GrossPurchaseAmountMinor,
		CommissionRateBPS:     model.RateBPS(pinned.CommissionRateBPS),
		CommissionAmountMinor: pinned.CommissionAmountMinor,
		CommissionUsedDefault: pinned.UsedDefaultRate,
		Currency:              pinned.Currency,
		CommissionPolicy:      policy.Ref{ID: pinned.CommissionPolicyID, Version: pinned.CommissionPolicyVersion},
		SettlementPolicy:      settlementRef,
	}, nil
}

func (q ActivationQuote) pin(now time.Time) model.MerchantCommissionQuote {
	return model.MerchantCommissionQuote{
		ContractID:               q.ContractID,
		MerchantProfileID:        q.MerchantProfileID,
		PurchaseChannel:          q.PurchaseChannel,
		FinancingPlanCode:        q.FinancingPlanCode,
		GrossPurchaseAmountMinor: q.GrossAmountMinor,
		CommissionRateBPS:        int(q.CommissionRateBPS),
		CommissionAmountMinor:    q.CommissionAmountMinor,
		UsedDefaultRate:          q.CommissionUsedDefault,
		Currency:                 q.Currency,
		CommissionPolicyID:       q.CommissionPolicy.ID,
		CommissionPolicyVersion:  q.CommissionPolicy.Version,
		SettlementPolicyID:       q.SettlementPolicy.ID,
		SettlementPolicyVersion:  q.SettlementPolicy.Version,
		CreatedAt:                now,
	}
}

// RecordActivationTx persists the assessed commission, the settlement plan, and
// its installments inside the caller's activation transaction, anchored at the
// authoritative activation instant. It is idempotent per contract: an
// existing commission row means the activation was already recorded.
func (uc *UseCase) RecordActivationTx(
	ctx context.Context,
	tx repo.Tx,
	quote ActivationQuote,
	activatedAt time.Time,
) error {
	const op = "merchantsettlementuc.UseCase.RecordActivationTx"

	if !quote.assessed {
		return nil
	}

	if activatedAt.IsZero() {
		return cerr.InternalError(fmt.Errorf("%s: activation instant is required", op))
	}

	activatedAt = activatedAt.UTC()
	now := uc.clock.Now().UTC()

	commissionQ := uc.commission.Tx(tx)
	existing, err := commissionQ.GetByContractID(ctx, quote.ContractID)
	if err == nil {
		if existing.CommissionAmountMinor != quote.CommissionAmountMinor ||
			existing.GrossPurchaseAmountMinor != quote.GrossAmountMinor {
			return cerr.Conflict(fmt.Errorf("%s: recorded commission differs from the activation quote", op))
		}

		return nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return fmt.Errorf("%s: load commission: %w", op, err)
	}

	commissionMetadata, err := json.Marshal(map[string]any{
		"used_default_rate":          quote.CommissionUsedDefault,
		"financial_core_fee_enabled": uc.settings.FinancialCoreFeeEnabled,
		"amount_semantics":           "option_a",
	})
	if err != nil {
		return fmt.Errorf("%s: encode commission metadata: %w", op, err)
	}

	commission, err := commissionQ.Create(ctx, repo.CreateMerchantCommissionParams{
		ContractID:               quote.ContractID,
		MerchantProfileID:        quote.MerchantProfileID,
		PurchaseChannel:          quote.PurchaseChannel,
		FinancingPlanCode:        quote.FinancingPlanCode,
		GrossPurchaseAmountMinor: quote.GrossAmountMinor,
		CommissionRateBPS:        int(quote.CommissionRateBPS),
		CommissionAmountMinor:    quote.CommissionAmountMinor,
		Currency:                 quote.Currency,
		PolicyID:                 quote.CommissionPolicy.ID,
		PolicyVersion:            quote.CommissionPolicy.Version,
		Status:                   model.AssessedMerchantCommissionStatus,
		ActivationRecognizedAt:   activatedAt,
		Metadata:                 commissionMetadata,
		CreatedAt:                now,
	})
	if err != nil {
		return fmt.Errorf("%s: create commission: %w", op, err)
	}

	net, err := commission.NetSettlementAmountMinor()
	if err != nil {
		return cerr.InternalError(fmt.Errorf("%s: net settlement amount: %w", op, err))
	}

	schedule, err := quote.settlement.Evaluate(activatedAt)
	if err != nil {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: evaluate settlement schedule: %w", op, err))
	}

	shares := make([]model.RateBPS, len(schedule.Items))
	for i, item := range schedule.Items {
		shares[i] = item.ShareBPS
	}

	amounts, err := model.AllocateNetByShareBPS(net, shares)
	if err != nil {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: allocate net settlement: %w", op, err))
	}

	planQ := uc.plan.Tx(tx)
	plan, err := planQ.Create(ctx, repo.CreateMerchantSettlementPlanParams{
		ContractID:               quote.ContractID,
		MerchantCommissionID:     commission.ID,
		MerchantProfileID:        quote.MerchantProfileID,
		GrossPurchaseAmountMinor: quote.GrossAmountMinor,
		CommissionAmountMinor:    quote.CommissionAmountMinor,
		NetSettlementAmountMinor: net,
		Currency:                 quote.Currency,
		PolicyID:                 quote.SettlementPolicy.ID,
		PolicyVersion:            quote.SettlementPolicy.Version,
		Status:                   model.PendingMerchantSettlementPlanStatus,
		ActivationRecognizedAt:   activatedAt,
		CreatedAt:                now,
	})
	if err != nil {
		return fmt.Errorf("%s: create settlement plan: %w", op, err)
	}

	installments := make([]model.MerchantSettlementInstallment, len(schedule.Items))
	for i, item := range schedule.Items {
		installments[i] = model.MerchantSettlementInstallment{
			PlanID:         plan.ID,
			Sequence:       i + 1,
			ShareBPS:       int(item.ShareBPS),
			AmountMinor:    amounts[i],
			DueAt:          item.DueAt.UTC(),
			Status:         model.PendingMerchantSettlementInstallmentStatus,
			IdempotencyKey: InstallmentIdempotencyKey(plan.ID, i+1),
		}
	}

	if err = model.ValidateSettlementInstallmentAmounts(net, installments); err != nil {
		return cerr.InternalError(fmt.Errorf("%s: validate settlement installments: %w", op, err))
	}

	installmentQ := uc.installment.Tx(tx)
	for _, installment := range installments {
		if _, err = installmentQ.Create(ctx, repo.CreateMerchantSettlementInstallmentParams{
			PlanID:         installment.PlanID,
			Sequence:       installment.Sequence,
			ShareBPS:       installment.ShareBPS,
			AmountMinor:    installment.AmountMinor,
			DueAt:          installment.DueAt,
			Status:         installment.Status,
			IdempotencyKey: installment.IdempotencyKey,
			CreatedAt:      now,
		}); err != nil {
			return fmt.Errorf("%s: create settlement installment %d: %w", op, installment.Sequence, err)
		}
	}

	return nil
}

// InstallmentIdempotencyKey is the Financial Core Execute key of one
// settlement installment. It is derived from durable plan identity so every
// retry, replica, and process restart reuses the same key.
func InstallmentIdempotencyKey(planID model.MerchantSettlementPlanID, sequence int) string {
	return fmt.Sprintf("%s:%s:%d", IdempotencyKeyPrefix, planID, sequence)
}

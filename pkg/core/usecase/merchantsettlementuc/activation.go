package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	settlementpolicy "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// ErrFinancialCoreFeeNotEnabled rejects a new financial operation when its
// pinned non-zero merchant commission is not supported by Financial Core.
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
	assessed          bool
	settlement        settlementpolicy.Evaluator
	relativeSchedule  []model.AgreementSettlementTerm
	selectionEvidence json.RawMessage

	// ContractID is the contract being activated.
	ContractID model.ContractID
	// MerchantProfileID identifies the merchant BNPL profile.
	MerchantProfileID model.MerchantProfileID
	// AgreementID identifies the governing instrument frozen on the Contract.
	AgreementID model.AgreementID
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

// FreezeOriginationTx freezes commercial terms in the Contract creation
// transaction. The caller has already checked current merchant admission and
// holds the Agreement and policy-family fences; no external call is made.
func (uc *UseCase) FreezeOriginationTx(ctx context.Context, tx repo.Tx, contract model.Contract) error {
	if err := validateQuoteContract(contract); err != nil {
		return err
	}

	if contract.PointCheckoutSessionID != nil {
		return cerr.Conflict(errors.New("a point contract requires exact point commercial evidence"))
	}

	quote, err := uc.assessCurrentQuote(ctx, tx, contract)
	if err != nil {
		return err
	}

	return uc.pinOriginationQuote(ctx, tx, quote)
}

func (uc *UseCase) pinOriginationQuote(ctx context.Context, tx repo.Tx, quote ActivationQuote) error {
	const op = "merchantsettlementuc.UseCase.pinOriginationQuote"

	commissionQ := uc.commission.Tx(tx)
	pinned, err := commissionQ.PinQuote(ctx, quote.pin(uc.clock.Now().UTC()))
	if err != nil {
		return fmt.Errorf("%s: pin contract terms: %w", op, err)
	}

	if pinned.ContractID != quote.ContractID || pinned.MerchantProfileID != quote.MerchantProfileID ||
		pinned.PurchaseChannel != quote.PurchaseChannel || pinned.FinancingPlanCode != quote.FinancingPlanCode ||
		pinned.GrossPurchaseAmountMinor != quote.GrossAmountMinor || pinned.Currency != quote.Currency ||
		pinned.CommissionRateBPS != int(quote.CommissionRateBPS) ||
		pinned.CommissionAmountMinor != quote.CommissionAmountMinor || pinned.UsedDefaultRate != quote.CommissionUsedDefault ||
		!slices.Equal(pinned.RelativeSchedule, quote.relativeSchedule) ||
		pinned.CommissionPolicyID != quote.CommissionPolicy.ID ||
		pinned.CommissionPolicyVersion != quote.CommissionPolicy.Version ||
		pinned.SettlementPolicyID != quote.SettlementPolicy.ID ||
		pinned.SettlementPolicyVersion != quote.SettlementPolicy.Version {
		return cerr.Conflict(errors.New("pinned merchant terms differ from initial contract selection"))
	}

	return uc.requireFinancialCoreFee(op, pinned.CommissionAmountMinor)
}

func (uc *UseCase) requireFinancialCoreFee(op string, amountMinor uint64) error {
	if amountMinor > 0 && !uc.settings.FinancialCoreFeeEnabled {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: %w", op, ErrFinancialCoreFeeNotEnabled))
	}

	return nil
}

// QuoteActivation loads the terms fixed at Contract creation. Current
// assignments and issue-time Agreement policies never substitute for the pin.
func (uc *UseCase) QuoteActivation(ctx context.Context, contract model.Contract) (ActivationQuote, error) {
	const op = "merchantsettlementuc.UseCase.QuoteActivation"

	if err := validateQuoteContract(contract); err != nil {
		return ActivationQuote{}, err
	}

	var quote ActivationQuote
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			commissionQ := uc.commission.Tx(tx)
			pinned, err := commissionQ.GetQuoteByContractID(ctx, contract.ID)
			if err != nil {
				return cerr.ServiceUnavailable(fmt.Errorf("%s: load frozen merchant terms: %w", op, err))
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

func validateQuoteContract(contract model.Contract) error {
	const op = "merchantsettlementuc.validateQuoteContract"

	if contract.ID.IsZero() || contract.MerchantProfileID.IsZero() || contract.DecisionID.IsZero() ||
		contract.AgreementID.IsZero() || contract.AgreementTemplateID.IsZero() || contract.AgreementTemplateVersion < 1 ||
		contract.FinancingPlanVersionID.IsZero() || !contract.PurchaseChannel.IsValid() {
		return cerr.InternalError(fmt.Errorf("%s: contract attribution is incomplete", op))
	}

	if err := model.ValidatePositiveAmountMinor(contract.RequestedAmountMinor); err != nil {
		return cerr.InternalError(fmt.Errorf("%s: gross purchase amount: %w", op, err))
	}

	return nil
}

// assessCurrentQuote resolves the current merchant policies for a contract
// that is being originated. Financial Core capability does not affect the terms.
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

	if allocation.FinancingPlanVersionID != contract.FinancingPlanVersionID ||
		allocation.FinancingPlanCode != contract.FinancingPlanCode ||
		allocation.PurchaseChannel != contract.PurchaseChannel {
		return ActivationQuote{}, cerr.Conflict(errors.New("frozen checkout allocation differs from contract terms"))
	}

	if err := model.ValidateFinancingPlanCode(contract.FinancingPlanCode); err != nil {
		return ActivationQuote{}, fmt.Errorf("%s: frozen financing_plan_code: %w", op, err)
	}

	quote := ActivationQuote{
		assessed:          true,
		ContractID:        contract.ID,
		MerchantProfileID: contract.MerchantProfileID,
		AgreementID:       contract.AgreementID,
		PurchaseChannel:   allocation.PurchaseChannel,
		FinancingPlanCode: contract.FinancingPlanCode,
		GrossAmountMinor:  contract.RequestedAmountMinor,
		Currency:          contract.Currency,
	}

	selection, err := uc.signedQuotePolicies(
		ctx,
		tx,
		contract,
		allocation.FinancingPlanID,
		quote,
	)
	if err != nil {
		return ActivationQuote{}, fmt.Errorf("%s: resolve signed merchant policies: %w", op, err)
	}

	commission, err := model.ApplyBPS(quote.GrossAmountMinor, selection.rate.RateBPS)
	if err != nil {
		return ActivationQuote{}, cerr.InternalError(fmt.Errorf("%s: apply commission rate: %w", op, err))
	}

	quote.CommissionRateBPS = selection.rate.RateBPS
	quote.CommissionAmountMinor = commission
	quote.CommissionUsedDefault = selection.rate.UsedDefault
	quote.CommissionPolicy = selection.commission
	quote.SettlementPolicy = selection.settlement
	quote.relativeSchedule = selection.schedule
	quote.selectionEvidence = selection.evidence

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

	if pinned.ContractID != contract.ID || pinned.MerchantProfileID != contract.MerchantProfileID ||
		pinned.PurchaseChannel != contract.PurchaseChannel || pinned.FinancingPlanCode != contract.FinancingPlanCode ||
		pinned.GrossPurchaseAmountMinor != contract.RequestedAmountMinor ||
		pinned.Currency != contract.Currency {
		return ActivationQuote{}, cerr.Conflict(fmt.Errorf("%s: pinned quote does not match contract", op))
	}

	if err := uc.requireFinancialCoreFee(op, pinned.CommissionAmountMinor); err != nil {
		return ActivationQuote{}, err
	}

	if err := pinned.Validate(); err != nil {
		return ActivationQuote{}, cerr.ServiceUnavailable(fmt.Errorf("%s: validate frozen quote: %w", op, err))
	}

	commissionRef := policy.Ref{ID: pinned.CommissionPolicyID, Version: pinned.CommissionPolicyVersion}
	historicalCommission, err := uc.historicalCommission.HistoricalMerchantCommission(ctx, tx, commissionRef)
	if err != nil {
		return ActivationQuote{}, cerr.ServiceUnavailable(fmt.Errorf("%s: load pinned commission: %w", op, err))
	}

	rate, err := historicalCommission.Evaluate(pinned.PurchaseChannel)
	if err != nil {
		return ActivationQuote{}, cerr.ServiceUnavailable(fmt.Errorf("%s: evaluate pinned commission: %w", op, err))
	}

	if int(rate.RateBPS) != pinned.CommissionRateBPS || rate.Currency != pinned.Currency ||
		rate.Channel != pinned.PurchaseChannel || rate.UsedDefault != pinned.UsedDefaultRate {
		return ActivationQuote{}, cerr.Conflict(errors.New("historical commission does not match frozen terms"))
	}

	settlementRef := policy.Ref{ID: pinned.SettlementPolicyID, Version: pinned.SettlementPolicyVersion}

	settlement, err := uc.historicalSettlement.HistoricalMerchantSettlement(ctx, tx, settlementRef)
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

	if !slices.Equal(policymanagementuc.SettlementAgreementTerms(schedule), pinned.RelativeSchedule) {
		return ActivationQuote{}, cerr.Conflict(errors.New("historical settlement does not match frozen schedule"))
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
		AgreementID:           contract.AgreementID,
		PurchaseChannel:       pinned.PurchaseChannel,
		FinancingPlanCode:     pinned.FinancingPlanCode,
		GrossAmountMinor:      pinned.GrossPurchaseAmountMinor,
		CommissionRateBPS:     model.RateBPS(pinned.CommissionRateBPS),
		CommissionAmountMinor: pinned.CommissionAmountMinor,
		CommissionUsedDefault: pinned.UsedDefaultRate,
		Currency:              pinned.Currency,
		CommissionPolicy:      commissionRef,
		SettlementPolicy:      settlementRef,
		relativeSchedule:      pinned.RelativeSchedule,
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
		RelativeSchedule:         q.relativeSchedule,
		SelectionEvidence:        q.selectionEvidence,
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
		return cerr.InternalError(fmt.Errorf("%s: assessed merchant terms are required", op))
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
		AgreementID:              &quote.AgreementID,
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

	if !slices.Equal(policymanagementuc.SettlementAgreementTerms(schedule), quote.relativeSchedule) {
		return cerr.Conflict(errors.New("activation schedule does not match frozen relative terms"))
	}

	shares := make([]model.RateBPS, len(schedule.Items))
	for i, item := range schedule.Items {
		shares[i] = item.ShareBPS
	}

	amounts, err := model.AllocateNetByShareBPS(net, shares)
	if err != nil {
		return cerr.ServiceUnavailable(fmt.Errorf("%s: allocate net settlement: %w", op, err))
	}

	// Zero-value entries preserve the signed schedule and its rounding
	// allocation without creating a payable or a Financial Core success.
	zeroTransfer := json.RawMessage(`{"disposition":"zero_amount_no_transfer"}`)
	var planMetadata json.RawMessage
	if net == 0 {
		planMetadata = zeroTransfer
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
		AgreementID:              &quote.AgreementID,
		PolicyID:                 quote.SettlementPolicy.ID,
		PolicyVersion:            quote.SettlementPolicy.Version,
		Status:                   model.PendingMerchantSettlementPlanStatus,
		Metadata:                 planMetadata,
		ActivationRecognizedAt:   activatedAt,
		CreatedAt:                now,
	})
	if err != nil {
		return fmt.Errorf("%s: create settlement plan: %w", op, err)
	}

	installments := make([]model.MerchantSettlementInstallment, len(schedule.Items))
	for i, item := range schedule.Items {
		status := model.PendingMerchantSettlementInstallmentStatus
		var metadata json.RawMessage
		if amounts[i] == 0 {
			status = model.CanceledMerchantSettlementInstallmentStatus
			metadata = zeroTransfer
		}

		installments[i] = model.MerchantSettlementInstallment{
			PlanID:         plan.ID,
			Sequence:       i + 1,
			ShareBPS:       int(item.ShareBPS),
			AmountMinor:    amounts[i],
			DueAt:          item.DueAt.UTC(),
			Status:         status,
			Metadata:       metadata,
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
			Metadata:       installment.Metadata,
			IdempotencyKey: installment.IdempotencyKey,
			CreatedAt:      now,
		}); err != nil {
			return fmt.Errorf("%s: create settlement installment %d: %w", op, installment.Sequence, err)
		}
	}

	if net == 0 {
		return uc.completePlanIfSettled(ctx, tx, planQ, installmentQ, plan, now)
	}

	return nil
}

// InstallmentIdempotencyKey is the Financial Core Execute key of one
// settlement installment. It is derived from durable plan identity so every
// retry, replica, and process restart reuses the same key.
func InstallmentIdempotencyKey(planID model.MerchantSettlementPlanID, sequence int) string {
	return fmt.Sprintf("%s:%s:%d", IdempotencyKeyPrefix, planID, sequence)
}

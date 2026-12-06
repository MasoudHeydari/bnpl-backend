package model

import (
	"fmt"
	"time"
)

// MerchantCommissionQuote pins the commission assessed for a contract before
// the first Financial Core merchant entitlement call. Every retry of the
// entitlement call and the later activation record replay this exact quote, so
// a policy change, removal, or fee-gate flip between attempts can never make
// BNPL send or record a different merchant transaction fee than Financial
// Core already recognized. Rows are insert-only; the first pin wins.
type MerchantCommissionQuote struct {
	// ContractID is the contract being activated; one pin exists per contract.
	ContractID ContractID `db:"contract_id" json:"contract_id"`

	// MerchantProfileID identifies the merchant BNPL profile.
	MerchantProfileID MerchantProfileID `db:"merchant_profile_id" json:"merchant_profile_id"`

	// PurchaseChannel drove the commission rate selection.
	PurchaseChannel PurchaseChannel `db:"purchase_channel" json:"purchase_channel"`

	// FinancingPlanCode is the plan identity used in policy facts.
	FinancingPlanCode string `db:"financing_plan_code" json:"financing_plan_code"`

	// GrossPurchaseAmountMinor is the full purchase amount including upfront cash.
	GrossPurchaseAmountMinor uint64 `db:"gross_purchase_amount_minor" json:"gross_purchase_amount_minor"`

	// CommissionRateBPS is the assessed rate in basis points (0..10000).
	CommissionRateBPS int `db:"commission_rate_bps" json:"commission_rate_bps"`

	// CommissionAmountMinor is ApplyBPS(gross, rate).
	CommissionAmountMinor uint64 `db:"commission_amount_minor" json:"commission_amount_minor"`

	// UsedDefaultRate reports that the policy default_rate_bps applied.
	UsedDefaultRate bool `db:"used_default_rate" json:"used_default_rate"`

	// Currency is the contract currency.
	Currency Currency `db:"currency" json:"currency"`

	// CommissionPolicyID and CommissionPolicyVersion identify the
	// merchant_commission policy version that produced the rate.
	CommissionPolicyID      string `db:"commission_policy_id" json:"commission_policy_id"`
	CommissionPolicyVersion string `db:"commission_policy_version" json:"commission_policy_version"`

	// SettlementPolicyID and SettlementPolicyVersion identify the
	// merchant_settlement policy version whose schedule is applied at
	// activation.
	SettlementPolicyID      string `db:"settlement_policy_id" json:"settlement_policy_id"`
	SettlementPolicyVersion string `db:"settlement_policy_version" json:"settlement_policy_version"`

	// CreatedAt is when the quote was pinned.
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// Validate checks the pinned quote invariants.
func (q MerchantCommissionQuote) Validate() error {
	const op = "model.MerchantCommissionQuote.Validate"

	if q.ContractID.IsZero() || q.MerchantProfileID.IsZero() {
		return fmt.Errorf("%s: %w: contract and merchant are required", op, ErrInvalidMerchantCommission)
	}

	if !q.PurchaseChannel.IsValid() {
		return fmt.Errorf("%s: %w: purchase channel", op, ErrInvalidMerchantCommission)
	}

	if err := ValidatePositiveAmountMinor(q.GrossPurchaseAmountMinor); err != nil {
		return fmt.Errorf("%s: %w: gross: %v", op, ErrInvalidMerchantCommission, err)
	}

	rate := RateBPS(q.CommissionRateBPS)
	if err := rate.Validate(); err != nil {
		return fmt.Errorf("%s: %w: %v", op, ErrInvalidMerchantCommission, err)
	}

	expected, err := ApplyBPS(q.GrossPurchaseAmountMinor, rate)
	if err != nil || expected != q.CommissionAmountMinor {
		return fmt.Errorf("%s: %w: commission must equal rate applied to gross", op, ErrInvalidMerchantCommission)
	}

	if !q.Currency.IsValid() {
		return fmt.Errorf("%s: %w: currency", op, ErrInvalidMerchantCommission)
	}

	if q.CommissionPolicyID == "" || q.CommissionPolicyVersion == "" ||
		q.SettlementPolicyID == "" || q.SettlementPolicyVersion == "" {
		return fmt.Errorf("%s: %w: policy identities required", op, ErrInvalidMerchantCommission)
	}

	if q.CreatedAt.IsZero() {
		return fmt.Errorf("%s: %w: created at required", op, ErrInvalidMerchantCommission)
	}

	return nil
}

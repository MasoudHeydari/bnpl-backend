package model

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

// CheckoutDecisionAllocation persists the material financial result of a checkout decision.
type CheckoutDecisionAllocation struct {
	// DecisionID uniquely identifies the checkout decision this allocation belongs to.
	DecisionID DecisionID `db:"decision_id" json:"decision_id"`

	// CheckoutKey is the merchant checkout identity associated with the decision.
	CheckoutKey string `db:"checkout_key" json:"checkout_key"`

	// CustomerID is the internal customer profile primary key for this allocation.
	CustomerID CustomerID `db:"customer_id" json:"customer_id"`

	// MerchantProfileID identifies the merchant BNPL profile for this allocation.
	MerchantProfileID MerchantProfileID `db:"merchant_profile_id" json:"merchant_profile_id"`

	// MerchantOutletID optionally identifies the branch profile used for checkout.
	MerchantOutletID *MerchantOutletID `db:"merchant_outlet_id" json:"merchant_outlet_id,omitempty"`

	// PurchaseChannel is the trusted sales channel (online, pos, payment_link).
	PurchaseChannel PurchaseChannel `db:"purchase_channel" json:"purchase_channel"`

	// PurchaseSourceID is the external POS/GPS or online-store UUID used to resolve the selling point.
	PurchaseSourceID uuid.UUID `db:"purchase_source_id" json:"purchase_source_id"`

	// MerchantOrderID optionally identifies the corresponding order in the merchant online system.
	MerchantOrderID *string `db:"merchant_order_id" json:"merchant_order_id,omitempty"`

	// RequestedAmountMinor is the original checkout request amount in minor units.
	RequestedAmountMinor uint64 `db:"requested_amount_minor" json:"requested_amount_minor"`

	// ApprovedFinancedAmountMinor is the financed amount approved for the customer.
	ApprovedFinancedAmountMinor uint64 `db:"approved_financed_amount_minor" json:"approved_financed_amount_minor"`

	// UpfrontAmountMinor is the amount the customer must pay up front.
	UpfrontAmountMinor uint64 `db:"upfront_amount_minor" json:"upfront_amount_minor"`

	// AvailableCreditMinor is the evaluation-time available-credit snapshot; a Decision does not reserve exposure.
	AvailableCreditMinor uint64 `db:"available_credit_minor" json:"available_credit_minor"`

	// Currency is the currency of all monetary fields on this allocation.
	Currency Currency `db:"currency" json:"currency"`

	// InstallmentCount is the number of installments in the approved schedule.
	InstallmentCount int `db:"installment_count" json:"installment_count"`

	// CreditKind is the credit product the decision was evaluated for.
	CreditKind CreditKind `db:"credit_kind" json:"credit_kind"`

	// FinancingPlanID identifies the Financing Plan frozen for this decision.
	FinancingPlanID FinancingPlanID `db:"financing_plan_id" json:"financing_plan_id"`

	// FinancingPlanVersionID identifies the exact published plan version whose
	// terms built the offer. Later plan activations never change it.
	FinancingPlanVersionID FinancingPlanVersionID `db:"financing_plan_version_id" json:"financing_plan_version_id"`

	// FinancingPlanCode is the stable plan code snapshot used as the
	// financing_plan_code policy fact. Never re-derived from InstallmentCount.
	FinancingPlanCode string `db:"financing_plan_code" json:"financing_plan_code"`

	// InitialPaymentRequired snapshots whether the plan version's first
	// installment is due at purchase.
	InitialPaymentRequired bool `db:"initial_payment_required" json:"initial_payment_required"`

	// AgreementID freezes the merchant_cooperation Agreement effective when
	// this offer was created. Confirm revalidates this exact identity.
	AgreementID AgreementID `db:"agreement_id" json:"agreement_id"`

	// GuaranteeAgreementID pins the sponsor instrument for organizational credit.
	GuaranteeAgreementID *AgreementID `db:"guarantee_agreement_id" json:"guarantee_agreement_id,omitempty"`

	// AgreementTemplateID and AgreementTemplateVersion freeze template evidence
	// from the Agreement at offer time for identity comparison at Confirm.
	AgreementTemplateID      AgreementTemplateID `db:"agreement_template_id" json:"agreement_template_id"`
	AgreementTemplateVersion int                 `db:"agreement_template_version" json:"agreement_template_version"`

	// BusinessRuleID identifies the Checkout Business Rule that governed this decision.
	BusinessRuleID string `db:"business_rule_id" json:"business_rule_id"`

	// BusinessRuleVersion identifies the exact Checkout Business Rule version.
	BusinessRuleVersion string `db:"business_rule_version" json:"business_rule_version"`

	// ExpiresAt is when this allocation decision expires.
	ExpiresAt time.Time `db:"expires_at" json:"expires_at"`

	// CreatedAt is when the allocation row was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// CheckoutFinancingPlanFreeze is the Financing Plan identity and term snapshot
// frozen onto a checkout decision allocation and copied onto its contract.
type CheckoutFinancingPlanFreeze struct {
	// CreditKind is the credit product of the plan.
	CreditKind CreditKind

	// FinancingPlanID identifies the selected plan.
	FinancingPlanID FinancingPlanID

	// FinancingPlanVersionID identifies the published version whose terms apply.
	FinancingPlanVersionID FinancingPlanVersionID

	// FinancingPlanCode is the stable plan code.
	FinancingPlanCode string

	// InitialPaymentRequired reports whether the first installment is due at purchase.
	InitialPaymentRequired bool
}

// Validate checks that the snapshot fully identifies one plan version.
func (f CheckoutFinancingPlanFreeze) Validate() error {
	const op = "model.CheckoutFinancingPlanFreeze.Validate"

	if !f.CreditKind.IsValid() {
		return fmt.Errorf("%s: invalid credit kind %q", op, f.CreditKind)
	}

	if f.FinancingPlanID.IsZero() {
		return fmt.Errorf("%s: financing plan id is required", op)
	}

	if f.FinancingPlanVersionID.IsZero() {
		return fmt.Errorf("%s: financing plan version id is required", op)
	}

	if err := ValidateFinancingPlanCode(f.FinancingPlanCode); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	return nil
}

// FinancingPlanFreeze returns the plan snapshot stored on the allocation.
func (a CheckoutDecisionAllocation) FinancingPlanFreeze() CheckoutFinancingPlanFreeze {
	return CheckoutFinancingPlanFreeze{
		CreditKind:             a.CreditKind,
		FinancingPlanID:        a.FinancingPlanID,
		FinancingPlanVersionID: a.FinancingPlanVersionID,
		FinancingPlanCode:      a.FinancingPlanCode,
		InitialPaymentRequired: a.InitialPaymentRequired,
	}
}

// CheckoutAgreementFreeze is the merchant_cooperation Agreement identity
// frozen onto a checkout decision allocation and copied onto its contract.
type CheckoutAgreementFreeze struct {
	// GuaranteeAgreementID is nil only for personal credit.
	GuaranteeAgreementID *AgreementID

	// AgreementID identifies the effective cooperation agreement at offer time.
	AgreementID AgreementID

	// AgreementTemplateID identifies the template the agreement was rendered from.
	AgreementTemplateID AgreementTemplateID

	// AgreementTemplateVersion is the published template version number.
	AgreementTemplateVersion int
}

// Validate checks that the snapshot fully identifies one agreement.
func (f CheckoutAgreementFreeze) Validate() error {
	const op = "model.CheckoutAgreementFreeze.Validate"

	if f.AgreementID.IsZero() {
		return fmt.Errorf("%s: agreement id is required", op)
	}

	if f.AgreementTemplateID.IsZero() {
		return fmt.Errorf("%s: agreement template id is required", op)
	}

	if f.AgreementTemplateVersion <= 0 {
		return fmt.Errorf("%s: agreement template version must be positive", op)
	}

	return nil
}

// AgreementFreeze returns the cooperation agreement snapshot on the allocation.
func (a CheckoutDecisionAllocation) AgreementFreeze() CheckoutAgreementFreeze {
	return CheckoutAgreementFreeze{
		GuaranteeAgreementID:     a.GuaranteeAgreementID,
		AgreementID:              a.AgreementID,
		AgreementTemplateID:      a.AgreementTemplateID,
		AgreementTemplateVersion: a.AgreementTemplateVersion,
	}
}

// SameIdentityAs checks the exact cooperation agreement and template revision.
// A later document rendered from the same template is a distinct agreement.
func (f CheckoutAgreementFreeze) SameIdentityAs(other CheckoutAgreementFreeze) bool {
	return !f.AgreementID.IsZero() && f.AgreementID == other.AgreementID &&
		!f.AgreementTemplateID.IsZero() && f.AgreementTemplateID == other.AgreementTemplateID &&
		f.AgreementTemplateVersion > 0 && f.AgreementTemplateVersion == other.AgreementTemplateVersion
}

// SameOptionalAgreementID compares a nullable historical agreement identity.
func SameOptionalAgreementID(a, b *AgreementID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return !a.IsZero() && *a == *b
}

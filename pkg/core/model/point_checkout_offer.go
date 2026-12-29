package model

import (
	"fmt"
	"slices"

	"github.com/google/uuid"
)

// PointCheckoutSource binds a verified checkout to the precise link version
// and BNPL acceptance point. It is populated from trusted rows, not request data.
type PointCheckoutSource struct {
	SessionID            CheckoutSessionID
	CustomerID           CustomerID
	EvaluationGeneration int64
	MerchantProfileID    MerchantProfileID
	AcceptancePointID    MerchantAcceptancePointID
	PaymentLinkVersionID MerchantPaymentLinkID
}

// PointCheckoutDecisionSource is the immutable connection from an evaluated
// Decision to the exact checkout, version of the payment link, and accepted
// commercial documents. It carries no authorization to start payment.
type PointCheckoutDecisionSource struct {
	DecisionID             DecisionID
	Checkout               PointCheckoutSource
	PlanVersionID          FinancingPlanVersionID
	MasterConsentCommandID uuid.UUID
	AnnexConsentCommandID  uuid.UUID
}

// PointOfferAgreementFreeze identifies the specific published document accepted
// for this offer, including its template revision and artifact digest.
type PointOfferAgreementFreeze struct {
	ID              AgreementID
	TemplateID      AgreementTemplateID
	TemplateVersion int
	DocumentSHA256  string
}

// PointCheckoutOfferFreeze is the exact commercial evidence for a point offer.
// It neither authorizes checkout nor indicates that any money moved.
type PointCheckoutOfferFreeze struct {
	Source                 PointCheckoutSource
	Master                 PointOfferAgreementFreeze
	Annex                  PointOfferAgreementFreeze
	Currency               Currency
	AcceptedPurchaseLimits PointPurchaseLimits
	CurrentPurchaseLimits  PointPurchaseLimits
	PlanID                 FinancingPlanID
	PlanVersionID          FinancingPlanVersionID
	PlanVersion            int
	PlanCode               string
	InstallmentCount       int
	InitialPaymentRequired bool
	CommissionBPS          RateBPS
	CommissionUsedDefault  bool
	CommissionPolicy       AgreementPolicyRef
	SettlementPolicy       AgreementPolicyRef
	SettlementSchedule     []AgreementSettlementTerm
}

// PreparePointCheckoutOffer builds the evidence from the exact active Master,
// Annex and effective point policy facts. Callers must still prove link
// authority, activation, credit eligibility and lock the persisted revisions.
func (a Agreement) PreparePointCheckoutOffer(
	source PointCheckoutSource,
	check PointCommercialCheck,
) (PointCheckoutOfferFreeze, error) {
	const op = "model.Agreement.PreparePointCheckoutOffer"

	if !source.valid() || source.AcceptancePointID != check.Point.ID ||
		source.MerchantProfileID != check.Point.MerchantProfileID {
		return PointCheckoutOfferFreeze{}, fmt.Errorf("%s: %w: checkout source mismatch", op, ErrPointTermsNotCovered)
	}

	terms, err := a.RequirePointCommercialTerms(check)
	if err != nil {
		return PointCheckoutOfferFreeze{}, fmt.Errorf("%s: %w", op, err)
	}

	master, annex := freezePointOfferAgreement(check.Master), freezePointOfferAgreement(a)
	if !master.valid() || !annex.valid() {
		return PointCheckoutOfferFreeze{}, fmt.Errorf("%s: %w: published legal artifact is missing", op, ErrPointTermsNotCovered)
	}

	return PointCheckoutOfferFreeze{
		Source: source, Master: master, Annex: annex,
		Currency: check.Current.Currency, AcceptedPurchaseLimits: *terms.PointLimits, CurrentPurchaseLimits: check.Current.PurchaseLimits, PlanID: terms.PlanID, PlanVersionID: terms.PlanVersionID,
		PlanVersion: terms.PlanVersion, PlanCode: terms.PlanCode, InstallmentCount: terms.InstallmentCount,
		InitialPaymentRequired: terms.InitialPaymentRequired, CommissionBPS: check.Current.CommissionBPS,
		CommissionUsedDefault: check.Current.CommissionUsedDefault,
		CommissionPolicy:      check.Current.CommissionPolicy, SettlementPolicy: check.Current.SettlementPolicy,
		SettlementSchedule: slices.Clone(check.Current.SettlementSchedule),
	}, nil
}

// SameEvidenceAs rejects substituting another source, document, published plan
// or financial policy after an offer has been prepared.
func (f PointCheckoutOfferFreeze) SameEvidenceAs(other PointCheckoutOfferFreeze) bool {
	return f.Source.valid() && f.Master.valid() && f.Annex.valid() &&
		f.Source == other.Source && f.Master == other.Master && f.Annex == other.Annex &&
		f.Currency == other.Currency && f.AcceptedPurchaseLimits == other.AcceptedPurchaseLimits &&
		f.CurrentPurchaseLimits == other.CurrentPurchaseLimits && f.PlanID == other.PlanID && f.PlanVersionID == other.PlanVersionID &&
		f.PlanVersion == other.PlanVersion && f.PlanCode == other.PlanCode && f.InstallmentCount == other.InstallmentCount &&
		f.InitialPaymentRequired == other.InitialPaymentRequired && f.CommissionBPS == other.CommissionBPS &&
		f.CommissionUsedDefault == other.CommissionUsedDefault &&
		f.CommissionPolicy == other.CommissionPolicy && f.SettlementPolicy == other.SettlementPolicy &&
		slices.Equal(f.SettlementSchedule, other.SettlementSchedule)
}

func (s PointCheckoutSource) valid() bool {
	return !s.SessionID.IsZero() && !s.CustomerID.IsZero() && s.EvaluationGeneration > 0 &&
		!s.MerchantProfileID.IsZero() && !s.AcceptancePointID.IsZero() && !s.PaymentLinkVersionID.IsZero()
}

func freezePointOfferAgreement(a Agreement) PointOfferAgreementFreeze {
	return PointOfferAgreementFreeze{
		ID: a.ID, TemplateID: a.TemplateID, TemplateVersion: a.TemplateVersion, DocumentSHA256: a.DocumentSHA256,
	}
}

func (f PointOfferAgreementFreeze) valid() bool {
	return !f.ID.IsZero() && !f.TemplateID.IsZero() && f.TemplateVersion > 0 &&
		agreementSHA256Pattern.MatchString(f.DocumentSHA256)
}

// AllowsPurchase checks both signed authority and the current policy. Raising
// the policy ceiling cannot expand the signed Annex; reducing it is effective
// immediately for new admissions. Historical servicing does not call this.
func (f PointCheckoutOfferFreeze) AllowsPurchase(amount uint64, kind CreditKind) bool {
	accepted, current := f.AcceptedPurchaseLimits, f.CurrentPurchaseLimits
	return amount > 0 && accepted.Valid() && current.Valid() &&
		accepted.Currency == f.Currency && current.Currency == f.Currency &&
		accepted.AllowsCreditKind(kind) && current.AllowsCreditKind(kind) &&
		amount <= min(accepted.MaxPurchaseAmountMinor, current.MaxPurchaseAmountMinor)
}

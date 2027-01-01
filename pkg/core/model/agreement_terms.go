package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"
)

// AgreementSnapshotVersion identifies this canonical legal snapshot schema.
const AgreementSnapshotVersion = 1

// AgreementPartyFacts records legal identity proven by the named authority.
type AgreementPartyFacts struct {
	LegalName       string                       `json:"name"`
	RegistrationID  string                       `json:"registration_id,omitempty"`
	ExternalID      string                       `json:"authority_subject_id,omitempty"`
	Source          string                       `json:"source"`
	SourceRevision  int64                        `json:"source_revision,omitempty"`
	MerchantVersion int64                        `json:"merchant_version,omitempty"`
	MerchantLegal   *MerchantAgreementLegalFacts `json:"merchant_legal,omitempty"`
}

// MerchantAgreementLegalFacts is protected immutable evidence scoped to one
// contracting party. The opaque revision is compared for equality only.
type MerchantAgreementLegalFacts struct {
	MerchantID                ExternalMerchantID `json:"external_merchant_id"`
	SubjectID                 ExternalSubjectID  `json:"subject_id"`
	Kind                      string             `json:"kind"`
	NationalCode              string             `json:"national_code,omitempty"`
	NationalIdentifier        string             `json:"national_identifier,omitempty"`
	CompanyRegistrationNumber *string            `json:"company_registration_number,omitempty"`
	LegalAddress              *string            `json:"legal_address,omitempty"`
	PostalCode                *string            `json:"postal_code,omitempty"`
	LegalDataVersion          string             `json:"legal_data_version"`
	EvidenceReference         string             `json:"evidence_reference"`
	VerifiedAt                time.Time          `json:"verified_at"`
	ValidUntil                *time.Time         `json:"valid_until,omitempty"`
}

// AgreementPartySnapshot contains authoritative legal evidence, not client JSON.
type AgreementPartySnapshot struct {
	Schema       int                 `json:"schema"`
	Name         string              `json:"name"`
	Counterparty AgreementPartyFacts `json:"counterparty"`
	Issuer       AgreementPartyFacts `json:"issuer"`
}

// Validate checks the required legal identity and its provenance.
func (f AgreementPartyFacts) Validate() error {
	for _, field := range []string{f.LegalName, f.Source} {
		if strings.TrimSpace(field) == "" || len(field) > 512 {
			return errors.New("agreement party facts are incomplete")
		}
	}

	if f.MerchantLegal == nil {
		if strings.TrimSpace(f.ExternalID) == "" || len(f.ExternalID) > 512 || f.SourceRevision <= 0 ||
			strings.TrimSpace(f.RegistrationID) == "" || len(f.RegistrationID) > 512 {
			return errors.New("agreement party registration is incomplete")
		}
	} else {
		e := f.MerchantLegal
		if !e.validAttribution() || f.MerchantVersion <= 0 ||
			f.ExternalID != "" || f.SourceRevision != 0 ||
			f.Source != "merchant_legal_reference_v1" || f.RegistrationID != "" {
			return errors.New("merchant agreement legal snapshot is incomplete")
		}
	}

	return nil
}

func (e MerchantAgreementLegalFacts) validAttribution() bool {
	if e.MerchantID.IsZero() || e.SubjectID.IsZero() ||
		strings.TrimSpace(e.LegalDataVersion) == "" ||
		strings.TrimSpace(e.EvidenceReference) == "" || e.VerifiedAt.IsZero() ||
		(e.ValidUntil != nil && !e.ValidUntil.After(e.VerifiedAt)) {
		return false
	}

	switch e.Kind {
	case "individual":
		return agreementIdentityDigits(e.NationalCode, 10) && e.NationalIdentifier == ""

	case "company":
		return agreementIdentityDigits(e.NationalIdentifier, 11) && e.NationalCode == ""

	default:
		return false
	}
}

func agreementIdentityDigits(value string, length int) bool {
	if len(value) != length {
		return false
	}

	for i := range len(value) {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}

	return true
}

// MatchesMerchantType compares the independently observed registration category
// to the legally verified counterparty, without treating a company as a person.
func (e MerchantAgreementLegalFacts) MatchesMerchantType(kind MerchantType) bool {
	switch kind {
	case IndividualMerchantType:
		return e.Kind == "individual"
	case LegalEntityMerchantType:
		return e.Kind == "company"
	default:
		return false
	}
}

// Validate checks both legal parties and the schema.
func (p AgreementPartySnapshot) Validate() error {
	if p.Schema != AgreementSnapshotVersion || p.Name != p.Counterparty.LegalName {
		return errors.New("invalid agreement party snapshot")
	}

	return errors.Join(p.Counterparty.Validate(), p.Issuer.Validate())
}

// AgreementPolicyRef is the exact published version that supplied a line of
// the accepted agreement. It is legal provenance, not a mutable policy alias.
type AgreementPolicyRef struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// AgreementSettlementTerm is a relative Jalali month schedule line.
type AgreementSettlementTerm struct {
	MonthOffset int     `json:"month_offset"`
	DayOfMonth  int     `json:"day_of_month"`
	ShareBPS    RateBPS `json:"share_bps"`
}

// MerchantAgreementCommercialRow is one accepted plan and channel combination.
type MerchantAgreementCommercialRow struct {
	PlanID                 FinancingPlanID           `json:"plan_id"`
	PlanVersionID          FinancingPlanVersionID    `json:"plan_version_id"`
	PlanVersion            int                       `json:"plan_version"`
	PlanCode               string                    `json:"plan_code"`
	InstallmentCount       int                       `json:"installment_count"`
	InitialPaymentRequired bool                      `json:"initial_payment_required"`
	Schedule               FinancingSchedule         `json:"repayment_schedule"`
	Channel                PurchaseChannel           `json:"purchase_channel"`
	CommissionAtIssueBPS   RateBPS                   `json:"commission_at_issue_bps"`
	CommissionMinBPS       RateBPS                   `json:"commission_min_bps"`
	CommissionMaxBPS       RateBPS                   `json:"commission_max_bps"`
	CommissionPolicy       AgreementPolicyRef        `json:"commission_policy"`
	SettlementPolicy       AgreementPolicyRef        `json:"settlement_policy"`
	SettlementSchedule     []AgreementSettlementTerm `json:"settlement_schedule"`
	PointLimits            *PointPurchaseLimits      `json:"point_purchase_limits,omitempty"`
}

// AllowsFinancialTerms permits policy changes only within signed constraints.
func (r MerchantAgreementCommercialRow) AllowsFinancialTerms(rate RateBPS, schedule []AgreementSettlementTerm) bool {
	return rate.Validate() == nil && rate >= r.CommissionMinBPS && rate <= r.CommissionMaxBPS &&
		reflect.DeepEqual(schedule, r.SettlementSchedule)
}

// Validate checks the agreed plan conditions and financial limits.
func (r MerchantAgreementCommercialRow) Validate() error {
	if r.PlanID.IsZero() || r.PlanVersionID.IsZero() || r.PlanVersion <= 0 ||
		ValidateFinancingPlanCode(r.PlanCode) != nil || !r.Channel.IsValid() ||
		r.InstallmentCount <= 0 || r.Schedule.Validate(r.InstallmentCount, r.InitialPaymentRequired) != nil {
		return errors.New("invalid merchant agreement financing terms")
	}

	if r.CommissionMinBPS.Validate() != nil || r.CommissionMaxBPS.Validate() != nil ||
		r.CommissionAtIssueBPS.Validate() != nil || r.CommissionAtIssueBPS < r.CommissionMinBPS ||
		r.CommissionAtIssueBPS > r.CommissionMaxBPS || r.CommissionPolicy.ID == "" || r.CommissionPolicy.Version == "" ||
		r.SettlementPolicy.ID == "" || r.SettlementPolicy.Version == "" || len(r.SettlementSchedule) == 0 {
		return errors.New("invalid merchant agreement financial constraints")
	}

	if r.PointLimits != nil && (!r.PointLimits.Valid() || max(r.Schedule.RepaymentTenureMonths(), 1) > r.PointLimits.MaxRepaymentTenureMonths) {
		return errors.New("invalid acceptance point purchase limits")
	}

	shares := make([]RateBPS, 0, len(r.SettlementSchedule))
	for _, term := range r.SettlementSchedule {
		if term.MonthOffset < 0 || term.DayOfMonth < 1 || term.DayOfMonth > 31 {
			return errors.New("invalid merchant agreement settlement schedule")
		}

		shares = append(shares, term.ShareBPS)
	}

	_, err := AllocateByShareBPS(0, shares)
	return err
}

// MerchantAgreementTerms freezes all authorized plan/channel combinations.
type MerchantAgreementTerms struct {
	Schema   int                              `json:"schema"`
	Currency Currency                         `json:"currency"`
	Rows     []MerchantAgreementCommercialRow `json:"merchant_terms"`
}

// Validate checks every plan/channel row and rejects ambiguity.
func (t MerchantAgreementTerms) Validate() error {
	if t.Schema != AgreementSnapshotVersion || !t.Currency.IsValid() || len(t.Rows) == 0 || len(t.Rows) > 96 {
		return errors.New("invalid merchant agreement terms snapshot")
	}

	seen := make(map[string]bool, len(t.Rows))
	for _, row := range t.Rows {
		if err := row.Validate(); err != nil {
			return err
		}

		key := row.PlanID.String() + "/" + string(row.Channel)
		if seen[key] {
			return errors.New("duplicate merchant agreement plan and channel")
		}

		seen[key] = true
	}

	return nil
}

// RequireMerchantPlan checks the exact current plan or materially identical
// published revision against the signed agreement, not an independently edited
// copy. Ordinary current eligibility and attribution must still be checked.
func (a Agreement) RequireMerchantPlan(channel PurchaseChannel, currency Currency, version FinancingPlanVersion) (MerchantAgreementCommercialRow, error) {
	terms, err := a.MerchantTerms()
	if err != nil {
		return MerchantAgreementCommercialRow{}, err
	}

	if terms.Currency != currency || !version.IsPublished() {
		return MerchantAgreementCommercialRow{}, errors.New("agreement does not cover this currency or unpublished plan")
	}

	schedule, err := version.Schedule()
	if err != nil {
		return MerchantAgreementCommercialRow{}, err
	}

	for _, row := range terms.Rows {
		if row.Channel == channel && row.PlanID == version.PlanID &&
			row.InstallmentCount == version.InstallmentCount && row.InitialPaymentRequired == version.InitialPaymentRequired &&
			reflect.DeepEqual(row.Schedule, schedule) {
			return row, nil
		}
	}

	return MerchantAgreementCommercialRow{}, errors.New("agreement does not cover this channel and financing plan configuration")
}

// MerchantTerms returns validation-checked immutable commercial terms.
func (a Agreement) MerchantTerms() (MerchantAgreementTerms, error) {
	const op = "model.Agreement.MerchantTerms"

	if a.AgreementType != MerchantCooperationAgreementType {
		return MerchantAgreementTerms{}, errors.New("not a merchant cooperation agreement")
	}

	var terms MerchantAgreementTerms
	if err := json.Unmarshal(a.TermsSnapshot, &terms); err != nil {
		return MerchantAgreementTerms{}, fmt.Errorf("%s: decode merchant agreement terms: %w", op, err)
	}

	return terms, terms.Validate()
}

// GuaranteeAgreementTerms is the legal guarantee amount and narrow coverage
// consumed by the organization funding path.
type GuaranteeAgreementTerms struct {
	Schema     int      `json:"schema"`
	Currency   Currency `json:"currency"`
	LimitMinor uint64   `json:"guaranteed_limit_minor"`
	Coverage   string   `json:"coverage"`
}

// OrganizationalCreditCoverage is the currently supported contractual scope.
const OrganizationalCreditCoverage = "organizational_credit_commitments"

// Validate checks the guarantee ceiling and coverage.
func (t GuaranteeAgreementTerms) Validate() error {
	if t.Schema != AgreementSnapshotVersion || t.Coverage != OrganizationalCreditCoverage ||
		!t.Currency.IsValid() || ValidatePositiveAmountMinor(t.LimitMinor) != nil {
		return errors.New("invalid guarantee terms snapshot")
	}

	return nil
}

// MerchantAgreementAttribution reads only the protected Merchant reference
// interpretation. Historical snapshots have no official attribution.
func MerchantAgreementAttribution(snapshot []byte) (*MerchantAgreementLegalFacts, error) {
	if len(snapshot) == 0 {
		return nil, nil
	}

	var party AgreementPartySnapshot
	if err := json.Unmarshal(snapshot, &party); err != nil {
		return nil, errors.New("invalid agreement party snapshot")
	}

	return party.Counterparty.MerchantLegal, nil
}

// ErrMerchantAgreementAttributionUnconfirmed identifies incomplete immutable
// evidence or missing current authoritative identity.
var ErrMerchantAgreementAttributionUnconfirmed = errors.New("agreement contracting party attribution is unconfirmed")

// ErrMerchantAgreementAttributionMismatch identifies a known different party.
var ErrMerchantAgreementAttributionMismatch = errors.New("agreement belongs to a different merchant contracting party")

// RequireMerchantAgreementAttribution validates the complete immutable snapshot
// for a new operation. Historical parsing and completed receipts remain separate.
func RequireMerchantAgreementAttribution(snapshot []byte, merchantID ExternalMerchantID, subjectID ExternalSubjectID) error {
	var party AgreementPartySnapshot
	if err := json.Unmarshal(snapshot, &party); err != nil {
		return ErrMerchantAgreementAttributionUnconfirmed
	}

	if err := party.Validate(); err != nil {
		return ErrMerchantAgreementAttributionUnconfirmed
	}

	return CheckMerchantAgreementAttribution(party.Counterparty.MerchantLegal, merchantID, subjectID)
}

// CheckMerchantAgreementAttribution compares independently validated current
// identity with frozen Merchant evidence. It does not expire issued evidence.
func CheckMerchantAgreementAttribution(legal *MerchantAgreementLegalFacts, merchantID ExternalMerchantID, subjectID ExternalSubjectID) error {
	if legal == nil || !legal.validAttribution() || merchantID.IsZero() || subjectID.IsZero() {
		return ErrMerchantAgreementAttributionUnconfirmed
	}

	if legal.MerchantID != merchantID || legal.SubjectID != subjectID {
		return ErrMerchantAgreementAttributionMismatch
	}

	return nil
}

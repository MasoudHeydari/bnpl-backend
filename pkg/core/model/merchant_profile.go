package model

import (
	"database/sql/driver"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// ExternalMerchantID is the Merchant Service merchant identity (merchant_profiles.external_merchant_id).
// A participation request uses the Merchant-owned identity, never an operator subject ID.
type ExternalMerchantID uuid.UUID

// ParseExternalMerchantID parses a ExternalMerchantID from its canonical string form.
func ParseExternalMerchantID(value string) (ExternalMerchantID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return ExternalMerchantID{}, fmt.Errorf("parse merchant id: %w", err)
	}

	return ExternalMerchantID(id), nil
}

func (id ExternalMerchantID) UUID() uuid.UUID { return uuid.UUID(id) }

func (id ExternalMerchantID) String() string { return uuid.UUID(id).String() }

func (id ExternalMerchantID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

func (id ExternalMerchantID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

func (id *ExternalMerchantID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = ExternalMerchantID(u)

	return nil
}

func (id *ExternalMerchantID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = ExternalMerchantID(u)

	return nil
}

func (id ExternalMerchantID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// MerchantProfileID is the internal BNPL primary key for a merchant profile.
type MerchantProfileID uuid.UUID

// ParseMerchantProfileID parses a MerchantProfileID from its canonical string form.
func ParseMerchantProfileID(value string) (MerchantProfileID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return MerchantProfileID{}, fmt.Errorf("parse merchant profile id: %w", err)
	}

	return MerchantProfileID(id), nil
}

func (id MerchantProfileID) UUID() uuid.UUID { return uuid.UUID(id) }

func (id MerchantProfileID) String() string { return uuid.UUID(id).String() }

func (id MerchantProfileID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

func (id MerchantProfileID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

func (id *MerchantProfileID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = MerchantProfileID(u)

	return nil
}

func (id *MerchantProfileID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = MerchantProfileID(u)

	return nil
}

func (id MerchantProfileID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// MerchantStatus identifies the lifecycle state of a merchant's BNPL
// participation.
type MerchantStatus string

const (
	// PendingReviewMerchantStatus indicates the merchant has applied for
	// BNPL participation and is awaiting approval.
	PendingReviewMerchantStatus MerchantStatus = "pending_review"

	// ActiveMerchantStatus indicates the merchant may offer BNPL to
	// customers.
	ActiveMerchantStatus MerchantStatus = "active"

	// DeactivatedMerchantStatus indicates the merchant voluntarily or
	// administratively stopped offering BNPL.
	DeactivatedMerchantStatus MerchantStatus = "deactivated"

	// SuspendedMerchantStatus indicates the merchant is temporarily blocked
	// from BNPL activity, typically pending review.
	SuspendedMerchantStatus MerchantStatus = "suspended"

	// TerminatedMerchantStatus indicates the merchant relationship has
	// ended.
	TerminatedMerchantStatus MerchantStatus = "terminated"
)

var merchantStatusTransitions = newStatusTransitionTable(
	"merchant status",
	map[MerchantStatus][]MerchantStatus{
		PendingReviewMerchantStatus: {
			ActiveMerchantStatus,
			DeactivatedMerchantStatus,
			SuspendedMerchantStatus,
			TerminatedMerchantStatus,
		},
		ActiveMerchantStatus: {
			DeactivatedMerchantStatus,
			SuspendedMerchantStatus,
			TerminatedMerchantStatus,
		},
		DeactivatedMerchantStatus: {
			ActiveMerchantStatus,
			SuspendedMerchantStatus,
			TerminatedMerchantStatus,
		},
		SuspendedMerchantStatus: {
			ActiveMerchantStatus,
			DeactivatedMerchantStatus,
			TerminatedMerchantStatus,
		},
	},
	[]MerchantStatus{
		TerminatedMerchantStatus,
	},
)

// IsValid reports whether the merchant status is known by the domain.
func (s MerchantStatus) IsValid() bool {
	return merchantStatusTransitions.isValid(s)
}

// CanTransitionTo reports whether the merchant status may change to next.
func (s MerchantStatus) CanTransitionTo(next MerchantStatus) bool {
	return merchantStatusTransitions.canTransitionTo(s, next)
}

// ValidateTransitionTo returns an error when the merchant status may not change to next.
func (s MerchantStatus) ValidateTransitionTo(next MerchantStatus) error {
	return merchantStatusTransitions.validateTransitionTo(s, next)
}

// IsTerminal reports whether the merchant status is terminal.
func (s MerchantStatus) IsTerminal() bool {
	return merchantStatusTransitions.isTerminal(s)
}

// IsActive reports whether the merchant may offer BNPL.
func (s MerchantStatus) IsActive() bool {
	return s == ActiveMerchantStatus
}

// MerchantCommercialStatus is the Merchant-owned commercial/operational status
// projected from Merchant Reference. It is independent of the BNPL-owned
// MerchantStatus and must never be used to derive or overwrite it.
//
// The empty value means no commercial status has been projected yet.
type MerchantCommercialStatus string

const (
	// UnspecifiedMerchantCommercialStatus means no commercial status has been
	// projected from Merchant Reference yet.
	UnspecifiedMerchantCommercialStatus MerchantCommercialStatus = ""

	// ActiveMerchantCommercialStatus indicates Merchant reports the merchant as
	// commercially active.
	ActiveMerchantCommercialStatus MerchantCommercialStatus = "ACTIVE"

	// InactiveMerchantCommercialStatus indicates Merchant reports the merchant
	// as commercially inactive.
	InactiveMerchantCommercialStatus MerchantCommercialStatus = "INACTIVE"

	// SuspendedMerchantCommercialStatus indicates Merchant reports the merchant
	// as commercially suspended.
	SuspendedMerchantCommercialStatus MerchantCommercialStatus = "SUSPENDED"

	// ClosedMerchantCommercialStatus indicates Merchant reports the merchant
	// relationship as closed.
	ClosedMerchantCommercialStatus MerchantCommercialStatus = "CLOSED"
)

// IsValid reports whether the commercial status is a known value or unspecified.
func (s MerchantCommercialStatus) IsValid() bool {
	switch s {
	case UnspecifiedMerchantCommercialStatus,
		ActiveMerchantCommercialStatus,
		InactiveMerchantCommercialStatus,
		SuspendedMerchantCommercialStatus,
		ClosedMerchantCommercialStatus:
		return true

	default:
		return false
	}
}

// FundingModel identifies who provides the capital disbursed for a BNPL
// transaction.
type FundingModel string

const (
	// BankDirectFundingModel indicates a partner bank funds the transaction
	// directly.
	BankDirectFundingModel FundingModel = "bank_direct"

	// MerchantFundedFundingModel indicates the merchant funds the
	// transaction and is reimbursed through settlement.
	MerchantFundedFundingModel FundingModel = "merchant_funded"

	// PlatformFundedFundingModel indicates the BNPL platform funds the
	// transaction from its own balance sheet.
	PlatformFundedFundingModel FundingModel = "platform_funded"
)

// SettlementModel identifies how a merchant is paid for BNPL transactions.
type SettlementModel string

const (
	// DirectSettlementModel indicates the merchant is settled directly by
	// the platform.
	DirectSettlementModel SettlementModel = "direct"

	// BankSettlementModel indicates settlement is routed through a partner
	// bank.
	BankSettlementModel SettlementModel = "bank"

	// MerchantFundedSettlementModel indicates settlement reconciles against
	// funds the merchant already advanced.
	MerchantFundedSettlementModel SettlementModel = "merchant_funded"
)

// RiskTier classifies the credit risk associated with a merchant,
// used to bound BNPL exposure limits.
type RiskTier string

const (
	// LowRiskTier indicates minimal credit risk.
	LowRiskTier RiskTier = "low"

	// MediumRiskTier indicates moderate credit risk.
	MediumRiskTier RiskTier = "medium"

	// HighRiskTier indicates elevated credit risk requiring tighter limits.
	HighRiskTier RiskTier = "high"
)

// MerchantProfile represents a merchant's BNPL participation configuration.
//
// It defines whether and how a merchant offers BNPL to customers, including
// funding and settlement arrangements, exposure limits, and supported
// currencies. ExternalMerchantID is the Merchant Service merchant identity.
// DisplayName is a BNPL-owned read-only projection for Hosted Checkout/OTP
// (seeded from trade_name at provision; not the legal entity name). Outlets
// inherit financing from this profile; they do not carry financial overrides.
type MerchantProfile struct {
	// ID uniquely identifies this BNPL profile record.
	ID MerchantProfileID `db:"id" json:"id,omitempty"`

	// ExternalMerchantID references the commercial identity owned by Merchant Service.
	ExternalMerchantID ExternalMerchantID `db:"external_merchant_id" json:"external_merchant_id,omitempty"`

	// ExternalSubjectID is the Identity Service subject associated with the merchant.
	// It remains nil until an authoritative mapping is available; it is not the actor.
	ExternalSubjectID *ExternalSubjectID `db:"external_subject_id" json:"-"`

	// DisplayName is a BNPL-owned read-only projection for Hosted Checkout and
	// OTP surfaces. It is seeded from Merchant trade_name at provision time
	// and is not the legal entity name.
	DisplayName string `db:"display_name" json:"display_name,omitempty"`

	// Status is the current lifecycle state of the merchant's BNPL
	// participation.
	Status MerchantStatus `db:"status" json:"status,omitempty"`

	// CommercialStatus is the Merchant-owned commercial status last projected
	// from Merchant Reference. It never changes Status.
	CommercialStatus MerchantCommercialStatus `db:"commercial_status" json:"commercial_status,omitempty"`

	// FundingModels lists the funding arrangements available to this
	// merchant.
	FundingModels []FundingModel `db:"funding_models" json:"funding_models,omitempty"`

	// SettlementModels lists the settlement arrangements available to this
	// merchant.
	SettlementModels []SettlementModel `db:"settlement_models" json:"settlement_models,omitempty"`

	// Currencies lists the currencies this merchant may transact in.
	Currencies []Currency `db:"currencies" json:"currencies,omitempty"`

	// RiskTier is the credit risk classification used to bound BNPL exposure
	// for this merchant.
	RiskTier RiskTier `db:"risk_tier" json:"risk_tier,omitempty"`

	// MaxAmountMinor is the maximum BNPL transaction amount permitted for this
	// merchant.
	MaxAmountMinor uint64 `db:"max_amount_minor" json:"max_amount_minor,omitempty"`

	// Currency identifies the currency of MaxAmountMinor.
	Currency Currency `db:"currency" json:"currency,omitempty"`

	// MaxTenureMonths is the maximum installment tenure, in months,
	// permitted for this merchant.
	MaxTenureMonths uint `db:"max_tenure_months" json:"max_tenure_months,omitempty"`

	// Jurisdiction is the regulatory jurisdiction governing this merchant's
	// BNPL activity.
	Jurisdiction Jurisdiction `db:"jurisdiction" json:"jurisdiction,omitempty"`

	// AggregateVersion is the Merchant Reference aggregate_version last applied
	// to this local projection. Zero means unset; never apply an older version.
	AggregateVersion int64 `db:"aggregate_version" json:"aggregate_version,omitempty"`

	// CreatedAt is when the profile was created.
	CreatedAt time.Time `db:"created_at" json:"created_at,omitempty"`

	// UpdatedAt is when the profile was last modified.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at,omitempty"`
}

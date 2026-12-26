package model

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// MerchantOnboardingDraftID identifies private BNPL onboarding progress.
type MerchantOnboardingDraftID uuid.UUID

// ParseMerchantOnboardingDraftID reads the typed identifier at a transport boundary.
func ParseMerchantOnboardingDraftID(value string) (MerchantOnboardingDraftID, error) {
	const op = "model.ParseMerchantOnboardingDraftID"
	id, err := uuid.Parse(value)
	if err != nil {
		return MerchantOnboardingDraftID{}, fmt.Errorf("%s: parse draft id: %w", op, err)
	}

	return MerchantOnboardingDraftID(id), nil
}

// UUID exposes the underlying identifier at persistence boundaries.
func (id MerchantOnboardingDraftID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical identifier.
func (id MerchantOnboardingDraftID) String() string { return id.UUID().String() }

// IsZero reports a missing identifier.
func (id MerchantOnboardingDraftID) IsZero() bool { return id.UUID() == uuid.Nil }

// MarshalText encodes the draft identifier.
func (id MerchantOnboardingDraftID) MarshalText() ([]byte, error) { return id.UUID().MarshalText() }

// UnmarshalText decodes the draft identifier.
func (id *MerchantOnboardingDraftID) UnmarshalText(data []byte) error {
	var value uuid.UUID
	err := value.UnmarshalText(data)
	if err != nil {
		return err
	}

	*id = MerchantOnboardingDraftID(value)
	return nil
}

// Scan reads a PostgreSQL draft identifier.
func (id *MerchantOnboardingDraftID) Scan(src any) error {
	var value uuid.UUID
	err := value.Scan(src)
	if err != nil {
		return err
	}

	*id = MerchantOnboardingDraftID(value)
	return nil
}

// Value writes a PostgreSQL draft identifier.
func (id MerchantOnboardingDraftID) Value() (driver.Value, error) { return id.UUID().Value() }

// ErrInvalidOnboardingDraft indicates invalid draft ownership, revision or actor.
var ErrInvalidOnboardingDraft = errors.New("invalid merchant onboarding draft")

// MerchantOnboardingDraft is private progress, never a submitted participation
// request, an accepted legal agreement or evidence of credit approval.
type MerchantOnboardingDraft struct {
	ID               MerchantOnboardingDraftID
	ExternalMerchant ExternalMerchantID
	Revision         int64
	Selection        *SalesChannelSnapshot
	Submission       *MerchantOnboardingSubmissionSnapshot
	SealedAt         *time.Time
	UpdatedBy        SubjectID
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// NewMerchantOnboardingDraft creates empty progress scoped to one Merchant.
func NewMerchantOnboardingDraft(
	id MerchantOnboardingDraftID,
	owner ExternalMerchantID,
	actor SubjectID,
	at time.Time,
) (MerchantOnboardingDraft, error) {
	if id.IsZero() || owner.IsZero() || actor.IsZero() || at.IsZero() {
		return MerchantOnboardingDraft{}, ErrInvalidOnboardingDraft
	}

	return MerchantOnboardingDraft{
		ID: id, ExternalMerchant: owner, Revision: 1, UpdatedBy: actor, CreatedAt: at.UTC(), UpdatedAt: at.UTC(),
	}, nil
}

// ValidateSelection checks a trusted channel observation; it does not attest
// current registration, final submission readiness or channel ownership forever.
func (d MerchantOnboardingDraft) ValidateSelection(channel ExternalSalesChannelID, snapshot SalesChannelSnapshot) error {
	return snapshot.ValidateBinding(d.ExternalMerchant, channel)
}

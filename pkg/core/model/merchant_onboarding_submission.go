package model

import (
	"errors"
	"fmt"
	"time"
)

// MerchantOnboardingSubmissionSchema is the first internal snapshot schema.
const MerchantOnboardingSubmissionSchema = 1

var (
	// ErrOnboardingRegistrationUnknown means authoritative facts are incomplete.
	ErrOnboardingRegistrationUnknown = errors.New("merchant onboarding registration facts are incomplete")
	// ErrOnboardingRegistrationIneligible means complete facts deny initial onboarding.
	ErrOnboardingRegistrationIneligible = errors.New("merchant does not meet initial onboarding eligibility")
	// ErrOnboardingDraftChanged means the submitted revision no longer identifies this draft.
	ErrOnboardingDraftChanged = errors.New("merchant onboarding draft revision has changed")
)

// InitialMerchantRegistrationFacts contains authorized provider observations.
// Nil is unknown, not false. The source version has its own semantics; it
// does not prove atomicity with the separately read channel observation.
type InitialMerchantRegistrationFacts struct {
	Owner             ExternalMerchantID
	Individual        *bool
	BaseRegistered    *bool
	HasPhysicalOutlet *bool
	MerchantVersion   int64
	ObservedAt        time.Time
}

// MerchantOnboardingSubmissionSnapshot is the exact read evidence for a new
// application. It contains no bank information and is not sales authorization.
type MerchantOnboardingSubmissionSnapshot struct {
	Schema             int
	DraftID            MerchantOnboardingDraftID
	Revision           int64
	Merchant           ExternalMerchantID
	MerchantVersion    int64
	MerchantObservedAt time.Time
	Channel            SalesChannelSnapshot
}

// PrepareInitialSubmission verifies the current local revision and explicit
// entry facts. A caller must obtain provider observations outside a database
// transaction and must fence the draft revision when persisting submission.
func (d MerchantOnboardingDraft) PrepareInitialSubmission(
	expectedRevision int64,
	facts InitialMerchantRegistrationFacts,
	current SalesChannelSnapshot,
) (MerchantOnboardingSubmissionSnapshot, error) {
	const op = "model.MerchantOnboardingDraft.PrepareInitialSubmission"

	if d.ID.IsZero() || d.ExternalMerchant.IsZero() || expectedRevision < 1 || d.Revision != expectedRevision {
		return MerchantOnboardingSubmissionSnapshot{}, ErrOnboardingDraftChanged
	}

	if facts.Owner.IsZero() || facts.Owner != d.ExternalMerchant || facts.MerchantVersion <= 0 ||
		facts.ObservedAt.IsZero() || facts.Individual == nil || facts.BaseRegistered == nil ||
		facts.HasPhysicalOutlet == nil {
		return MerchantOnboardingSubmissionSnapshot{}, ErrOnboardingRegistrationUnknown
	}

	if !*facts.Individual || !*facts.BaseRegistered || *facts.HasPhysicalOutlet {
		return MerchantOnboardingSubmissionSnapshot{}, ErrOnboardingRegistrationIneligible
	}

	if d.Selection == nil {
		return MerchantOnboardingSubmissionSnapshot{}, ErrInvalidOnboardingDraft
	}

	err := d.ValidateSelection(d.Selection.ID, current)
	if err != nil {
		return MerchantOnboardingSubmissionSnapshot{}, fmt.Errorf("%s: selected channel is not currently valid: %w", op, err)
	}

	if current.Kind != d.Selection.Kind || current.DestinationRevision != d.Selection.DestinationRevision {
		return MerchantOnboardingSubmissionSnapshot{}, ErrSalesChannelDestinationChanged
	}

	return MerchantOnboardingSubmissionSnapshot{
		Schema: MerchantOnboardingSubmissionSchema, DraftID: d.ID, Revision: d.Revision, Merchant: d.ExternalMerchant,
		MerchantVersion: facts.MerchantVersion, MerchantObservedAt: facts.ObservedAt.UTC(), Channel: current,
	}, nil
}

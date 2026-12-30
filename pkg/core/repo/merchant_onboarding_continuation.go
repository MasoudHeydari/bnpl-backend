package repo

import (
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// OnboardingContinuationClaim is a lease of one already committed consent.
// It grants no signing, acceptance, or finance permission of its own.
type OnboardingContinuationClaim struct {
	DraftID           model.MerchantOnboardingDraftID `db:"draft_id"`
	ConsentCommandID  uuid.UUID                       `db:"consent_command_id"`
	AgreementID       model.AgreementID               `db:"agreement_id"`
	MerchantProfileID model.MerchantProfileID         `db:"merchant_profile_id"`
	Generation        int64                           `db:"generation"`
	ClaimUntil        time.Time                       `db:"claim_until"`
}

// OnboardingContinuationDisposition records why the durable application work
// stopped; only ready work and prerequisite rechecks can be claimed.
type OnboardingContinuationDisposition string

const (
	OnboardingContinuationReady                OnboardingContinuationDisposition = "ready"
	OnboardingContinuationWaitingConsent       OnboardingContinuationDisposition = "waiting_consent"
	OnboardingContinuationWaitingPlanSelection OnboardingContinuationDisposition = "waiting_plan_selection"
	OnboardingContinuationWaitingPrerequisites OnboardingContinuationDisposition = "waiting_prerequisites"
	OnboardingContinuationWaitingReview        OnboardingContinuationDisposition = "waiting_review"
	OnboardingContinuationCompleted            OnboardingContinuationDisposition = "completed"
	OnboardingContinuationRejected             OnboardingContinuationDisposition = "rejected"
	OnboardingContinuationStale                OnboardingContinuationDisposition = "stale"
)

func (d OnboardingContinuationDisposition) IsValid() bool {
	switch d {
	case OnboardingContinuationReady, OnboardingContinuationWaitingConsent, OnboardingContinuationWaitingPlanSelection,
		OnboardingContinuationWaitingPrerequisites, OnboardingContinuationWaitingReview,
		OnboardingContinuationCompleted, OnboardingContinuationRejected, OnboardingContinuationStale:
		return true
	default:
		return false
	}
}

func (d OnboardingContinuationDisposition) IsTerminal() bool {
	return d == OnboardingContinuationCompleted || d == OnboardingContinuationRejected || d == OnboardingContinuationStale
}

func (d OnboardingContinuationDisposition) IsRunnable() bool {
	return d == OnboardingContinuationReady || d == OnboardingContinuationWaitingPrerequisites
}

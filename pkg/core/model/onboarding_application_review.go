package model

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// OnboardingReviewStatus describes the exact application's exception state. It
// is not acceptance, point activation, or commercial/financial approval.
type OnboardingReviewStatus string

const (
	RetryableOnboardingReviewStatus     OnboardingReviewStatus = "retryable"
	RequiredOnboardingReviewStatus      OnboardingReviewStatus = "review_required"
	ApprovedRetryOnboardingReviewStatus OnboardingReviewStatus = "retry_approved"
	RejectedOnboardingReviewStatus      OnboardingReviewStatus = "rejected"
	ResolvedOnboardingReviewStatus      OnboardingReviewStatus = "resolved"
)

func (s OnboardingReviewStatus) BlocksAdvance() bool {
	return s == RequiredOnboardingReviewStatus || s == RejectedOnboardingReviewStatus
}

var ErrInvalidOnboardingReview = errors.New("invalid onboarding application review transition")

// OnboardingApplicationReview is an append-only event, ordered within exactly
// one sealed application. A review reason is operator audit metadata.
type OnboardingApplicationReview struct {
	DraftID    MerchantOnboardingDraftID `db:"draft_id" json:"draft_id"`
	MerchantID ExternalMerchantID        `db:"external_merchant_id" json:"merchant_id"`
	Revision   int64                     `db:"revision" json:"revision"`
	Stage      string                    `db:"stage" json:"stage"`
	Status     OnboardingReviewStatus    `db:"status" json:"status"`
	ReasonCode string                    `db:"reason_code" json:"reason_code"`
	Reason     string                    `db:"reason" json:"reason,omitempty"`
	ActorType  DecisionActorType         `db:"actor_type" json:"actor_type"`
	Actor      SubjectID                 `db:"actor_subject_id" json:"actor_subject_id"`
	Tenant     TenantID                  `db:"actor_tenant_id" json:"actor_tenant_id"`
	Context    ContextID                 `db:"actor_context_id" json:"actor_context_id"`
	DecisionID *DecisionID               `db:"decision_id" json:"decision_id,omitempty"`
	CommandID  uuid.UUID                 `db:"command_id" json:"command_id"`
	OccurredAt time.Time                 `db:"occurred_at" json:"occurred_at"`
}

// AllowsTransition keeps review decisions distinct from underlying eligibility.
// A rejection is terminal for this application, not for its Merchant or other APs.
func (s OnboardingReviewStatus) AllowsTransition(to OnboardingReviewStatus, actor DecisionActorType) bool {
	if s == RejectedOnboardingReviewStatus {
		return false
	}
	if actor == SystemDecisionActorType {
		switch to {
		case RetryableOnboardingReviewStatus, RequiredOnboardingReviewStatus:
			return s == "" || s == RetryableOnboardingReviewStatus || s == ApprovedRetryOnboardingReviewStatus || s == ResolvedOnboardingReviewStatus
		case ResolvedOnboardingReviewStatus:
			return s == RetryableOnboardingReviewStatus || s == ApprovedRetryOnboardingReviewStatus
		}
	}
	if actor == AdminDecisionActorType && (to == ApprovedRetryOnboardingReviewStatus || to == RejectedOnboardingReviewStatus) {
		return s == RetryableOnboardingReviewStatus || s == RequiredOnboardingReviewStatus
	}
	return false
}

// DecisionOutcome distinguishes meaningful application governance from
// technical retry and resolution bookkeeping.
func (event OnboardingApplicationReview) DecisionOutcome() (DecisionOutcome, bool) {
	switch event.Status {
	case RequiredOnboardingReviewStatus:
		return ConditionalDecisionOutcome, true

	case ApprovedRetryOnboardingReviewStatus:
		return ApprovedDecisionOutcome, true

	case RejectedOnboardingReviewStatus:
		return DeniedDecisionOutcome, true

	default:
		return "", false
	}
}

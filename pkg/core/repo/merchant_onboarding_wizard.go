package repo

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// OnboardingWizardSnapshot contains only scoped, durable wizard facts. It
// excludes party, signer, payment, and storage-key information.
type OnboardingWizardSnapshot struct {
	Review  *model.OnboardingApplicationReview `json:"review"`
	Draft   *OnboardingWizardDraft             `json:"draft"`
	Profile *OnboardingWizardProfile           `json:"profile"`
	Master  *OnboardingWizardDocument          `json:"master"`
	Points  []OnboardingWizardPoint            `json:"points"`
}

type OnboardingWizardDraft struct {
	ID       model.MerchantOnboardingDraftID `json:"id" swaggertype:"string" format:"uuid"`
	Revision int64                           `json:"revision"`
	Channel  model.ExternalSalesChannelID    `json:"sales_channel_id,omitempty" swaggertype:"string"`
	Sealed   bool                            `json:"sealed"`
}

type OnboardingWizardProfile struct {
	ID               model.MerchantProfileID        `json:"id" swaggertype:"string" format:"uuid"`
	Status           model.MerchantStatus           `json:"status"`
	CommercialStatus model.MerchantCommercialStatus `json:"commercial_status"`
}

type OnboardingWizardPoint struct {
	ID                     model.MerchantAcceptancePointID     `json:"id" swaggertype:"string" format:"uuid"`
	Channel                model.ExternalSalesChannelID        `json:"sales_channel_id" swaggertype:"string"`
	Status                 model.MerchantAcceptancePointStatus `json:"status"`
	LifecycleRevision      int64                               `json:"lifecycle_revision"`
	Selected               bool                                `json:"selected"`
	Eligibility            []OnboardingWizardEligibility       `json:"eligibility"`
	Annexes                []OnboardingWizardDocument          `json:"annexes"`
	ChannelSuspended       bool                                `json:"administratively_suspended"`
	ChannelActivationStale bool                                `json:"channel_activation_stale"`
	EverActivated          bool                                `json:"ever_activated"`
	PaymentLinks           OnboardingWizardPaymentLinks        `json:"payment_links"`
	// Destination is private evidence for validating the selected Point's current FC observation.
	Destination *model.SettlementDestinationReference `json:"settlement_destination"`
}

// OnboardingWizardPaymentLinks counts logical roots, not individual versions.
// A prepared link has no publication revision and cannot authorize a buyer.
type OnboardingWizardPaymentLinks struct {
	PreparedCount  int64 `json:"prepared_count"`
	PublishedCount int64 `json:"published_count"`
	// ValidPublishedCount counts current, time-valid publications independently
	// of reversible plan availability. UsablePublishedCount additionally needs a live plan.
	ValidPublishedCount  int64 `json:"valid_published_count"`
	UsablePublishedCount int64 `json:"usable_published_count"`
}

type OnboardingWizardEligibility struct {
	PlanID          model.FinancingPlanID        `json:"plan_id" swaggertype:"string" format:"uuid"`
	PlanVersionID   model.FinancingPlanVersionID `json:"plan_version_id" swaggertype:"string" format:"uuid"`
	PlanCode        string                       `json:"plan_code"`
	Status          model.EligibilityStatus      `json:"status"`
	Source          model.PointEligibilitySource `json:"source"`
	ControlRevision int64                        `json:"control_revision"`
	MerchantPaused  bool                         `json:"merchant_paused"`
	AdminSuspended  bool                         `json:"admin_suspended"`
	Revision        int64                        `json:"revision"`
	Current         bool                         `json:"current"`
	TermsAvailable  *bool                        `json:"terms_available,omitempty"`
}

type OnboardingWizardDocument struct {
	ID                       model.AgreementID             `json:"id"`
	Status                   model.AgreementStatus         `json:"status"`
	TemplateID               model.AgreementTemplateID     `json:"template_id"`
	TemplateVersion          int                           `json:"template_version"`
	Digest                   string                        `json:"document_sha256"`
	Acknowledged             bool                          `json:"acknowledged"`
	CorporateSigningRequired bool                          `json:"corporate_signing_required"`
	MasterID                 *model.AgreementID            `json:"master_id"`
	PlanVersionID            *model.FinancingPlanVersionID `json:"plan_version_id"`
	ApprovalRevision         int64                         `json:"approval_revision"`
	GoverningSince           *time.Time                    `json:"governing_since"`
	SupersededAt             *time.Time                    `json:"superseded_at"`
	ValidFrom                *time.Time                    `json:"valid_from"`
	ValidTo                  *time.Time                    `json:"valid_to"`
	TermsCurrent             *bool                         `json:"terms_current,omitempty"`
}

// OnboardingWizardListCandidate is one exact application and its scoped snapshot.
type OnboardingWizardListCandidate struct {
	MerchantID model.ExternalMerchantID
	DraftID    model.MerchantOnboardingDraftID
	CreatedAt  time.Time
	Snapshot   OnboardingWizardSnapshot
}

// OnboardingWizardListFilter narrows the indexed candidate scan before projection.
type OnboardingWizardListFilter struct {
	MerchantID *model.ExternalMerchantID
	Sealed     *bool
}

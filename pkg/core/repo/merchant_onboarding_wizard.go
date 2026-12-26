package repo

import (
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// OnboardingWizardSnapshot contains only scoped, durable wizard facts. It
// excludes party, signer, payment, and storage-key information.
type OnboardingWizardSnapshot struct {
	Draft   *OnboardingWizardDraft    `json:"draft"`
	Profile *OnboardingWizardProfile  `json:"profile"`
	Master  *OnboardingWizardDocument `json:"master"`
	Points  []OnboardingWizardPoint   `json:"points"`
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
	ID                model.MerchantAcceptancePointID     `json:"id" swaggertype:"string" format:"uuid"`
	Channel           model.ExternalSalesChannelID        `json:"sales_channel_id" swaggertype:"string"`
	Status            model.MerchantAcceptancePointStatus `json:"status"`
	LifecycleRevision int64                               `json:"lifecycle_revision"`
	Selected          bool                                `json:"selected"`
	Eligibility       []OnboardingWizardEligibility       `json:"eligibility"`
	Annexes           []OnboardingWizardDocument          `json:"annexes"`
}

type OnboardingWizardEligibility struct {
	PlanID        model.FinancingPlanID        `json:"plan_id" swaggertype:"string" format:"uuid"`
	PlanVersionID model.FinancingPlanVersionID `json:"plan_version_id" swaggertype:"string" format:"uuid"`
	PlanCode      string                       `json:"plan_code"`
	Status        model.EligibilityStatus      `json:"status"`
	Revision      int64                        `json:"revision"`
	Current       bool                         `json:"current"`
}

type OnboardingWizardDocument struct {
	ID               model.AgreementID             `json:"id"`
	Status           model.AgreementStatus         `json:"status"`
	TemplateID       model.AgreementTemplateID     `json:"template_id"`
	TemplateVersion  int                           `json:"template_version"`
	Digest           string                        `json:"document_sha256"`
	Acknowledged     bool                          `json:"acknowledged"`
	MasterID         *model.AgreementID            `json:"master_id"`
	PlanVersionID    *model.FinancingPlanVersionID `json:"plan_version_id"`
	ApprovalRevision int64                         `json:"approval_revision"`
	GoverningSince   *time.Time                    `json:"governing_since"`
	SupersededAt     *time.Time                    `json:"superseded_at"`
	ValidFrom        *time.Time                    `json:"valid_from"`
	ValidTo          *time.Time                    `json:"valid_to"`
}

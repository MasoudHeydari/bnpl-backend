//go:build development && e2e

package e2e_test

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// HTTP client-side response records deliberately use public wire names,
// not persistence models or internal UseCase output serialization.
type wireOnboardingStatus struct {
	Review                     *wireOnboardingReviewSummary `json:"application_review,omitempty"`
	OnboardingComplete         bool                         `json:"onboarding_complete"`
	CurrentStage               string                       `json:"current_stage"`
	CompletedStages            []string                     `json:"completed_stages"`
	Draft                      *wireOnboardingDraft         `json:"draft"`
	Profile                    *wireOnboardingProfile       `json:"merchant_profile"`
	Master                     *wireOnboardingDocument      `json:"master_agreement"`
	Points                     []wireOnboardingPoint        `json:"acceptance_points"`
	Readiness                  wireOnboardingReadiness      `json:"readiness"`
	Blockers                   []wireStatusBlocker          `json:"blockers"`
	NextActions                []string                     `json:"next_actions"`
	AgreementDocumentsAccess   string                       `json:"agreement_documents_access"`
	PublicationReadyPlans      []wirePublicationReadyPlan   `json:"publication_ready_plans"`
	CanIssuePaymentLink        bool                         `json:"can_issue_payment_link"`
	CanIssuePreviewPaymentLink bool                         `json:"can_issue_preview_payment_link"`
	PurchaseAvailable          bool                         `json:"purchase_available"`
	NewCommitmentAllowed       bool                         `json:"new_commitment_allowed"`
}

type wireOnboardingDocument struct {
	ID               model.AgreementID             `json:"id"`
	Status           model.AgreementStatus         `json:"status"`
	TemplateID       model.AgreementTemplateID     `json:"template_id"`
	TemplateVersion  int                           `json:"template_version"`
	Digest           string                        `json:"document_sha256,omitempty"`
	Acknowledged     bool                          `json:"acknowledged"`
	Effective        bool                          `json:"effective"`
	MasterID         *model.AgreementID            `json:"master_agreement_id,omitempty"`
	PlanVersionID    *model.FinancingPlanVersionID `json:"financing_plan_version_id,omitempty"`
	ApprovalRevision int64                         `json:"approval_revision,omitempty"`
	// TermsCurrent is omitted when current commercial terms were not evaluated.
	TermsCurrent *bool `json:"terms_current,omitempty"`
}

type wireOnboardingPoint struct {
	ID                 model.MerchantAcceptancePointID     `json:"id"`
	Channel            model.ExternalSalesChannelID        `json:"sales_channel_id"`
	Status             model.MerchantAcceptancePointStatus `json:"status"`
	LifecycleRevision  int64                               `json:"lifecycle_revision"`
	Selected           bool                                `json:"selected"`
	Eligibility        []wireOnboardingEligibility         `json:"financing_plan_eligibilities"`
	Annexes            []wireOnboardingDocument            `json:"annexes"`
	EverActivated      bool                                `json:"ever_activated"`
	OnboardingComplete bool                                `json:"onboarding_complete"`
	PaymentLinks       wireOnboardingPaymentLinks          `json:"payment_links"`
}

type wireOnboardingReadiness struct {
	CommercialTerms       string     `json:"commercial_terms"`
	PublicationCommercial string     `json:"commercial_publication_status"`
	SettlementReadiness   string     `json:"settlement_readiness"`
	SettlementObservedAt  *time.Time `json:"settlement_observed_at,omitempty"`
	OperationalReady      bool       `json:"operational_ready"`
}

type wireOnboardingDraft struct {
	ID       model.MerchantOnboardingDraftID `json:"id"`
	Revision int64                           `json:"revision"`
	Channel  model.ExternalSalesChannelID    `json:"sales_channel_id,omitempty"`
	Sealed   bool                            `json:"sealed"`
}

type wireOnboardingProfile struct {
	ID               model.MerchantProfileID        `json:"id"`
	Status           model.MerchantStatus           `json:"status"`
	CommercialStatus model.MerchantCommercialStatus `json:"commercial_status"`
}

type wireOnboardingEligibility struct {
	PlanID          model.FinancingPlanID        `json:"financing_plan_id"`
	PlanVersionID   model.FinancingPlanVersionID `json:"financing_plan_version_id"`
	PlanCode        string                       `json:"financing_plan_code"`
	Status          model.EligibilityStatus      `json:"status"`
	Source          model.PointEligibilitySource `json:"source"`
	ControlRevision int64                        `json:"control_revision"`
	MerchantPaused  bool                         `json:"merchant_paused"`
	AdminSuspended  bool                         `json:"admin_suspended"`
	Revision        int64                        `json:"revision"`
	Current         bool                         `json:"current"`
	// TermsAvailable is omitted when commercial terms were not evaluated.
	TermsAvailable *bool `json:"terms_available,omitempty"`
}

type wireOnboardingPaymentLinks struct {
	PreparedCount        int64 `json:"prepared_count"`
	PublishedCount       int64 `json:"published_count"`
	ValidPublishedCount  int64 `json:"valid_published_count"`
	UsablePublishedCount int64 `json:"usable_published_count"`
}

type wirePublicationReadyPlan struct {
	PlanID        model.FinancingPlanID        `json:"financing_plan_id"`
	PlanVersionID model.FinancingPlanVersionID `json:"financing_plan_version_id"`
}

type wireStatusBlocker struct {
	Code string `json:"code"`
}

type wireOnboardingReviewSummary struct {
	Revision   int64                        `json:"revision"`
	Stage      string                       `json:"stage"`
	Status     model.OnboardingReviewStatus `json:"status"`
	ReasonCode string                       `json:"reason_code"`
}

type wireApplicationReview struct {
	DraftID    model.MerchantOnboardingDraftID `json:"application_id"`
	MerchantID model.ExternalMerchantID        `json:"external_merchant_id"`
	Revision   int64                           `json:"revision"`
	Stage      string                          `json:"stage"`
	Status     model.OnboardingReviewStatus    `json:"status"`
	ReasonCode string                          `json:"reason_code"`
	Reason     string                          `json:"reason,omitempty"`
	ActorType  model.DecisionActorType         `json:"actor_type"`
	Actor      model.SubjectID                 `json:"actor_subject_id"`
	Tenant     model.TenantID                  `json:"actor_tenant_id"`
	Context    model.ContextID                 `json:"actor_context_id"`
	CommandID  uuid.UUID                       `json:"command_id"`
	OccurredAt time.Time                       `json:"occurred_at"`
}

type wirePointPurchaseReceipt struct {
	ID                   model.ContractID             `json:"receipt_id"`
	BuyerReference       model.CustomerID             `json:"buyer_reference"`
	MerchantDisplayName  string                       `json:"merchant_display_name"`
	PurchaseChannel      model.PurchaseChannel        `json:"purchase_channel"`
	PlanID               model.FinancingPlanID        `json:"financing_plan_id"`
	PlanVersionID        model.FinancingPlanVersionID `json:"financing_plan_version_id"`
	PlanCode             string                       `json:"financing_plan_code"`
	CreditKind           model.CreditKind             `json:"credit_kind"`
	InstallmentCount     int                          `json:"installment_count"`
	RequestedAmountMinor uint64                       `json:"requested_amount_minor"`
	// Nil expresses an unresolved/missing local payment observation, not zero received.
	UpfrontReceivedMinor *uint64                     `json:"upfront_received_amount_minor"`
	FinancedAmountMinor  uint64                      `json:"financed_amount_minor"`
	Currency             model.Currency              `json:"currency"`
	PurchasedAt          time.Time                   `json:"purchased_at"`
	CompletedAt          time.Time                   `json:"completed_at"`
	PurchaseStatus       model.CheckoutSessionStatus `json:"purchase_status"`
	ContractStatus       model.ContractStatus        `json:"contract_status"`
	Description          string                      `json:"description,omitempty"`
}

type wireApplicationReviewHistory struct {
	Events             []wireApplicationReview `json:"events"`
	NextBeforeRevision *int64                  `json:"next_before_revision,omitempty"`
}

type wireSigningAuthority struct {
	ID                model.SigningAuthorityID     `json:"id"`
	SubjectID         model.SubjectID              `json:"subject_id"`
	PartyType         model.AgreementPartyType     `json:"party_type"`
	PartyID           uuid.UUID                    `json:"party_id"`
	Title             string                       `json:"title"`
	AuthorityScope    string                       `json:"authority_scope"`
	Scope             json.RawMessage              `json:"scope"`
	EvidenceSHA256    string                       `json:"evidence_sha256,omitempty"`
	EvidenceSource    string                       `json:"evidence_source,omitempty"`
	SubmittedBy       *model.SubjectID             `json:"submitted_by,omitempty"`
	ValidatedBy       *model.SubjectID             `json:"validated_by,omitempty"`
	ValidatedAt       *time.Time                   `json:"validated_at,omitempty"`
	SupersedesID      *model.SigningAuthorityID    `json:"supersedes_authority_id,omitempty"`
	ValidFrom         time.Time                    `json:"valid_from"`
	ValidTo           *time.Time                   `json:"valid_until,omitempty"`
	EvidenceReference string                       `json:"evidence_reference"`
	Status            model.SigningAuthorityStatus `json:"status"`
	ReviewedBy        *model.SubjectID             `json:"reviewed_by,omitempty"`
	ReviewedAt        *time.Time                   `json:"reviewed_at,omitempty"`
	LastDecisionID    *model.DecisionID            `json:"last_decision_id,omitempty"`
	CreatedAt         time.Time                    `json:"created_at"`
	UpdatedAt         time.Time                    `json:"updated_at"`
}

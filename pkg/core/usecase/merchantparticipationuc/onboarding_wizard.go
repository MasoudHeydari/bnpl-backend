package merchantparticipationuc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// OnboardingWizardReader is the single read model for resumable point-based
// onboarding. It does not alter the Outlet-based participation status.
type OnboardingWizardReader struct {
	pool        repo.Pool
	clk         clock.Clock
	read        func(context.Context, repo.Conn, model.ExternalMerchantID, time.Time, model.MerchantOnboardingDraftID) (repo.OnboardingWizardSnapshot, error)
	commercial  func(context.Context, permission.AuthContext, model.MerchantAcceptancePointID, int64, []model.PointActivationPlanSelection) ([]error, error)
	destination func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error)
	annexTerms  func(context.Context, []agreementuc.EnsureOnboardingAnnexInput) (map[model.AgreementID]bool, map[model.FinancingPlanVersionID]bool, error)
}

// UsePublicationEvaluator binds the same commercial policy used by Point
// Payment Link issuance. This observation does not authorize issuance, which
// still requires its separate management permission and fresh command checks.
func (u *OnboardingWizardReader) UsePublicationEvaluator(
	commercial func(context.Context, permission.AuthContext, model.MerchantAcceptancePointID, int64, []model.PointActivationPlanSelection) ([]error, error),
) {
	u.commercial = commercial
}

// UseAnnexTermsEvaluator binds current governed legal terms to wizard status.
func (u *OnboardingWizardReader) UseAnnexTermsEvaluator(evaluate func(context.Context, []agreementuc.EnsureOnboardingAnnexInput) (map[model.AgreementID]bool, map[model.FinancingPlanVersionID]bool, error)) {
	u.annexTerms = evaluate
}

// UseSettlementReadinessEvaluator is configured only with the existing shared
// settlement runtime and official read-only FC destination capability. Missing
// or unavailable providers never imply that the Point's historical onboarding
// has been undone.
func (u *OnboardingWizardReader) UseSettlementReadinessEvaluator(
	destination func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error),
) {
	u.destination = destination
}

func NewOnboardingWizardReader(
	pool repo.Pool,
	clk clock.Clock,
	read func(context.Context, repo.Conn, model.ExternalMerchantID, time.Time, model.MerchantOnboardingDraftID) (repo.OnboardingWizardSnapshot, error),
) (*OnboardingWizardReader, error) {
	const op = "merchantparticipationuc.NewOnboardingWizardReader"

	if pool == nil || clk == nil || read == nil {
		return nil, fmt.Errorf("%s: pool, clock and scoped snapshot reader are required", op)
	}

	return &OnboardingWizardReader{pool: pool, clk: clk, read: read}, nil
}

type OnboardingWizardStatus struct {
	Review                     *OnboardingReviewSummary             `json:"application_review,omitempty"`
	AdminReview                *model.OnboardingApplicationReview   `json:"admin_review,omitempty"`
	OnboardingComplete         bool                                 `json:"onboarding_complete"`
	CurrentStage               string                               `json:"current_stage"`
	CompletedStages            []string                             `json:"completed_stages"`
	Draft                      *repo.OnboardingWizardDraft          `json:"draft"`
	Profile                    *repo.OnboardingWizardProfile        `json:"merchant_profile"`
	Master                     *OnboardingWizardDocument            `json:"master_agreement"`
	Points                     []OnboardingWizardPoint              `json:"acceptance_points"`
	Readiness                  OnboardingWizardReadiness            `json:"readiness"`
	Blockers                   []StatusBlocker                      `json:"blockers"`
	NextActions                []string                             `json:"next_actions"`
	AgreementDocumentsAccess   string                               `json:"agreement_documents_access"`
	PublicationReadyPlans      []model.PointActivationPlanSelection `json:"publication_ready_plans"`
	CanIssuePaymentLink        bool                                 `json:"can_issue_payment_link"`
	CanIssuePreviewPaymentLink bool                                 `json:"can_issue_preview_payment_link"`
	PurchaseAvailable          bool                                 `json:"purchase_available"`
	NewCommitmentAllowed       bool                                 `json:"new_commitment_allowed"`
}

// OnboardingReviewSummary exposes only stage, state and stable reason code
// to the Merchant. The operator audit is returned only from the admin read.
type OnboardingReviewSummary struct {
	DecisionID *model.DecisionID            `json:"decision_id,omitempty"`
	Revision   int64                        `json:"revision"`
	Stage      string                       `json:"stage"`
	Status     model.OnboardingReviewStatus `json:"status"`
	ReasonCode string                       `json:"reason_code"`
}

type OnboardingWizardDocument struct {
	ID                       model.AgreementID             `json:"id"`
	Status                   model.AgreementStatus         `json:"status"`
	TemplateID               model.AgreementTemplateID     `json:"template_id"`
	TemplateVersion          int                           `json:"template_version"`
	Digest                   string                        `json:"document_sha256,omitempty"`
	Acknowledged             bool                          `json:"acknowledged"`
	Effective                bool                          `json:"effective"`
	MasterID                 *model.AgreementID            `json:"master_id,omitempty"`
	PlanVersionID            *model.FinancingPlanVersionID `json:"plan_version_id,omitempty"`
	ApprovalRevision         int64                         `json:"approval_revision,omitempty"`
	TermsCurrent             *bool                         `json:"terms_current,omitempty"`
	corporateSigningRequired bool
}

type OnboardingWizardPoint struct {
	ID                     model.MerchantAcceptancePointID     `json:"id"`
	Channel                model.ExternalSalesChannelID        `json:"sales_channel_id"`
	Status                 model.MerchantAcceptancePointStatus `json:"status"`
	LifecycleRevision      int64                               `json:"lifecycle_revision"`
	Selected               bool                                `json:"selected"`
	Eligibility            []repo.OnboardingWizardEligibility  `json:"eligibility"`
	Annexes                []OnboardingWizardDocument          `json:"annexes"`
	ChannelSuspended       bool                                `json:"administratively_suspended"`
	ChannelActivationStale bool                                `json:"channel_activation_stale"`
	EverActivated          bool                                `json:"ever_activated"`
	OnboardingComplete     bool                                `json:"onboarding_complete"`
	PaymentLinks           repo.OnboardingWizardPaymentLinks   `json:"payment_links"`
}

type OnboardingWizardReadiness struct {
	CommercialTerms       string     `json:"commercial_terms"`
	PublicationCommercial string     `json:"publication_commercial"`
	SettlementReadiness   string     `json:"settlement_readiness"`
	SettlementObservedAt  *time.Time `json:"settlement_observed_at,omitempty"`
	OperationalReady      bool       `json:"operational_ready"`
}

// Get reads only the merchant associated with the verified full workspace.
func (u *OnboardingWizardReader) Get(ctx context.Context, auth permission.AuthContext, draftID model.MerchantOnboardingDraftID) (OnboardingWizardStatus, error) {
	const op = "merchantparticipationuc.OnboardingWizardReader.Get"

	owner, err := wizardMerchantFromAuth(ctx, op, auth, permission.MerchantParticipationsReadMerchant)
	if err != nil {
		return OnboardingWizardStatus{}, err
	}

	at := u.clk.Now().UTC()
	facts, err := u.readApplication(ctx, owner, draftID, at)
	if err != nil {
		return OnboardingWizardStatus{}, err
	}

	if err := u.applyAnnexTerms(ctx, owner, &facts, at); err != nil {
		return OnboardingWizardStatus{}, err
	}
	out := projectOnboardingWizard(facts, at)
	u.applyPublicationCapability(
		ctx,
		auth,
		owner,
		facts,
		&out,
	)
	out.AgreementDocumentsAccess = "available"
	if out.CurrentStage == "point_activation_pending" && !auth.HasAnyPermission(permission.MerchantParticipationsSubmitMerchant) {
		out.NextActions = []string{}
		out.addBlocker("POINT_ACTIVATION_PERMISSION_REQUIRED")
	}

	if !auth.HasAnyPermission(permission.AgreementsReadMerchant) {
		out.AgreementDocumentsAccess = "restricted"
		out.Master = nil
		for i := range out.Points {
			out.Points[i].Annexes = []OnboardingWizardDocument{}
		}

		if out.CurrentStage == "master_acceptance" || out.CurrentStage == "annex_acceptance" {
			out.NextActions = []string{}
			out.addBlocker("AGREEMENT_READ_PERMISSION_REQUIRED")
		}
	}

	if out.Review != nil && out.Review.Status.BlocksAdvance() {
		out.NextActions = []string{}
		out.CanIssuePaymentLink = false
		out.CanIssuePreviewPaymentLink = false
	}
	return out, nil
}

// readApplication shares a single scoped local snapshot for customer-facing
// and operator status. An explicit foreign or nonexistent draft is not found,
// even if the caller's own Merchant has other applications.
func (u *OnboardingWizardReader) readApplication(
	ctx context.Context,
	owner model.ExternalMerchantID,
	draftID model.MerchantOnboardingDraftID,
	at time.Time,
) (repo.OnboardingWizardSnapshot, error) {
	const op = "merchantparticipationuc.OnboardingWizardReader.readApplication"

	var facts repo.OnboardingWizardSnapshot
	err := u.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var readErr error
		facts, readErr = u.read(
			ctx,
			conn,
			owner,
			at,
			draftID,
		)
		return readErr
	})
	if err != nil {
		return repo.OnboardingWizardSnapshot{}, fmt.Errorf("%s: load wizard status: %w", op, err)
	}

	if !draftID.IsZero() && (facts.Draft == nil || facts.Draft.ID != draftID) {
		return repo.OnboardingWizardSnapshot{}, cerr.ResourceNotFound(model.ErrInvalidOnboardingDraft)
	}

	return facts, nil
}

func projectOnboardingWizard(facts repo.OnboardingWizardSnapshot, at time.Time) OnboardingWizardStatus {
	out := OnboardingWizardStatus{
		Draft: facts.Draft, Profile: facts.Profile,
		CompletedStages: []string{},
		Points:          []OnboardingWizardPoint{},
		Blockers:        []StatusBlocker{},
		NextActions:     []string{},
		Readiness: OnboardingWizardReadiness{
			CommercialTerms: "unconfirmed", PublicationCommercial: "unknown", SettlementReadiness: "unknown",
		},
	}
	if facts.Master != nil && facts.Master.Status != model.DraftAgreementStatus && facts.Master.Digest != "" {
		doc := wizardDocument(*facts.Master, at)
		out.Master = &doc
	}

	selected := -1
	for _, p := range facts.Points {
		point := OnboardingWizardPoint{
			ID: p.ID, Channel: p.Channel, Status: p.Status, LifecycleRevision: p.LifecycleRevision,
			Selected: p.Selected, Eligibility: append([]repo.OnboardingWizardEligibility{}, p.Eligibility...),
			Annexes:          []OnboardingWizardDocument{},
			EverActivated:    p.EverActivated || p.Status == model.ActiveAcceptancePointStatus,
			ChannelSuspended: p.ChannelSuspended, ChannelActivationStale: p.ChannelActivationStale,
			PaymentLinks: p.PaymentLinks,
		}
		point.OnboardingComplete = point.EverActivated
		for _, raw := range p.Annexes {
			if raw.Status != model.DraftAgreementStatus && raw.Digest != "" {
				point.Annexes = append(point.Annexes, wizardDocument(raw, at))
			}
		}

		if p.Selected {
			selected = len(out.Points)
		}

		out.Points = append(out.Points, point)
	}

	deriveWizardStage(&out, selected)
	if selected >= 0 {
		point := out.Points[selected]
		out.OnboardingComplete = point.OnboardingComplete
		// These append-only facts survive suspension or later legal changes;
		// current blockers and next actions are still derived independently.
		if point.EverActivated {
			out.complete("point_activated")
		}

		if point.PaymentLinks.PublishedCount > 0 {
			out.complete("payment_link_published")
		}
	}

	if facts.Review != nil {
		out.Review = &OnboardingReviewSummary{DecisionID: facts.Review.DecisionID, Revision: facts.Review.Revision, Stage: facts.Review.Stage, Status: facts.Review.Status, ReasonCode: facts.Review.ReasonCode}
		if facts.Review.Status.BlocksAdvance() {
			if facts.Review.Status == model.RejectedOnboardingReviewStatus {
				out.addBlocker("ONBOARDING_APPLICATION_REJECTED")
			} else {
				out.addBlocker("ONBOARDING_APPLICATION_REVIEW_REQUIRED")
			}
			out.NextActions = []string{}
		}
	}
	return out
}

func wizardDocument(raw repo.OnboardingWizardDocument, at time.Time) OnboardingWizardDocument {
	agreement := model.Agreement{
		Status: raw.Status, GoverningSince: raw.GoverningSince, SupersededAt: raw.SupersededAt,
		ValidFrom: raw.ValidFrom, ValidTo: raw.ValidTo,
	}
	return OnboardingWizardDocument{
		ID: raw.ID, Status: raw.Status, TemplateID: raw.TemplateID,
		TemplateVersion: raw.TemplateVersion, Digest: raw.Digest, Acknowledged: raw.Acknowledged,
		corporateSigningRequired: raw.CorporateSigningRequired,
		Effective:                raw.Acknowledged && raw.Digest != "" && raw.GoverningSince != nil && agreement.IsEffectiveAt(at),
		MasterID:                 raw.MasterID, PlanVersionID: raw.PlanVersionID, ApprovalRevision: raw.ApprovalRevision, TermsCurrent: raw.TermsCurrent,
	}
}

func deriveWizardStage(out *OnboardingWizardStatus, selected int) {
	if out.Draft == nil {
		out.stopAt("open_draft", "ONBOARDING_DRAFT_REQUIRED", "open_draft")
		return
	}

	out.complete("draft_opened")
	if out.Draft.Channel.IsZero() {
		out.stopAt("select_sales_channel", "SALES_CHANNEL_SELECTION_REQUIRED", "select_sales_channel")
		return
	}

	out.complete("sales_channel_selected")
	if !out.Draft.Sealed {
		out.stopAt("seal_draft", "ONBOARDING_DRAFT_NOT_SEALED", "seal_draft")
		return
	}

	out.complete("draft_sealed")
	if out.Profile == nil {
		out.stopAt("profile_pending", "MERCHANT_PROFILE_REQUIRED", "")
		return
	}

	out.complete("profile_created")
	if !out.Profile.Status.IsValid() || out.Profile.Status.IsTerminal() ||
		out.Profile.Status == model.SuspendedMerchantStatus || out.Profile.Status == model.DeactivatedMerchantStatus {
		out.stopAt("merchant_profile_blocked", string(merchantadmission.PointReadinessMerchantUnavailable), "")
		return
	}

	if out.Master == nil || out.Master.Digest == "" || out.Master.Status == model.DraftAgreementStatus {
		out.stopAt("master_issuance_pending", "MASTER_AGREEMENT_ISSUANCE_REQUIRED", "")
		return
	}

	out.complete("master_issued")
	if !out.Master.Acknowledged {
		if out.Master.corporateSigningRequired {
			out.stopAt("master_acceptance", "MERCHANT_SIGNING_AUTHORITY_REQUIRED", "")
			return
		}

		action := ""
		if out.Master.Status == model.PendingAcceptanceAgreementStatus {
			action = "review_master_for_acceptance"
		}

		out.stopAt("master_acceptance", "MASTER_AGREEMENT_ACCEPTANCE_REQUIRED", action)
		return
	}

	out.complete("master_acknowledged")
	if !out.Master.Effective {
		out.stopAt("master_activation_pending", "MASTER_AGREEMENT_EFFECTIVE_REQUIRED", "")
		return
	}

	out.complete("master_effective")
	if selected < 0 {
		out.stopAt("acceptance_point_pending", string(merchantadmission.PointReadinessPointRequired), "")
		return
	}

	point := out.Points[selected]
	out.complete("acceptance_point_bound")
	if point.ChannelSuspended {
		out.stopAt("acceptance_point_blocked", "POINT_CHANNEL_ADMINISTRATIVELY_SUSPENDED", "")
		return
	}
	if point.ChannelActivationStale {
		out.stopAt("acceptance_point_blocked", "POINT_CHANNEL_REACTIVATION_REQUIRED", "")
		return
	}
	if point.Status != model.PendingReadinessAcceptancePointStatus && point.Status != model.ActiveAcceptancePointStatus {
		out.stopAt("acceptance_point_blocked", string(merchantadmission.PointReadinessLocalDenied), "")
		return
	}

	current := map[model.FinancingPlanVersionID]int64{}
	for _, entry := range point.Eligibility {
		if entry.Current && entry.Status == model.ApprovedEligibilityStatus && (entry.TermsAvailable == nil || *entry.TermsAvailable) {
			current[entry.PlanVersionID] = entry.Revision
		}
	}

	if len(current) == 0 {
		out.stopAt("eligibility_pending", "POINT_FINANCING_ELIGIBILITY_REQUIRED", "")
		return
	}

	out.complete("financing_eligibility_approved")
	// Every selected approved plan needs its own accepted, effective Annex.
	// An advanced sibling document cannot hide another plan still waiting.
	progress := 3
	for version, revision := range current {
		planProgress := 0
		for _, a := range point.Annexes {
			if a.MasterID == nil || *a.MasterID != out.Master.ID || a.PlanVersionID == nil || *a.PlanVersionID != version ||
				a.ApprovalRevision <= 0 || revision != a.ApprovalRevision || (a.TermsCurrent != nil && !*a.TermsCurrent) {
				continue
			}

			out.Readiness.CommercialTerms = "snapshot_available"
			switch {
			case a.Effective:
				planProgress = max(planProgress, 3)
			case a.Acknowledged:
				planProgress = max(planProgress, 2)
			case a.Status == model.PendingAcceptanceAgreementStatus && a.Digest != "":
				planProgress = max(planProgress, 1)
			}
		}

		progress = min(progress, planProgress)
	}

	if progress < 1 {
		out.stopAt("annex_issuance_pending", "COMMERCIAL_ANNEX_ISSUANCE_REQUIRED", "")
		return
	}

	out.complete("annex_issued")
	if progress < 2 {
		out.stopAt("annex_acceptance", "COMMERCIAL_ANNEX_ACCEPTANCE_REQUIRED", "review_annex_for_acceptance")
		return
	}

	out.complete("annex_acknowledged")
	if progress < 3 {
		out.stopAt("annex_activation_pending", "COMMERCIAL_ANNEX_EFFECTIVE_REQUIRED", "")
		return
	}

	out.complete("annex_effective")
	if point.Status == model.ActiveAcceptancePointStatus {
		out.complete("point_activated")
		out.CurrentStage = "onboarding_complete"

		return
	}

	out.stopAt("point_activation_pending", string(merchantadmission.PointReadinessSettlementUnknown), "activate_point")
	out.addBlocker(string(merchantadmission.PointReadinessChannelUnknown))
	out.addBlocker(string(merchantadmission.PointReadinessTermsUncovered))
	if out.Profile.CommercialStatus != model.ActiveMerchantCommercialStatus {
		out.addBlocker(string(merchantadmission.PointReadinessMerchantCommercial))
	}
}

func (out *OnboardingWizardStatus) stopAt(stage, blocker, action string) {
	out.CurrentStage = stage
	out.addBlocker(blocker)
	if action != "" {
		out.NextActions = append(out.NextActions, action)
	}
}

func (out *OnboardingWizardStatus) addBlocker(code string) {
	out.Blockers = append(out.Blockers, StatusBlocker{Code: code})
}

func (out *OnboardingWizardStatus) complete(stage string) {
	for _, completed := range out.CompletedStages {
		if completed == stage {
			return
		}
	}

	out.CompletedStages = append(out.CompletedStages, stage)
}

// wizardMerchantFromAuth keeps the self-service grant mandatory at the use-case
// boundary, in addition to the shared middleware and workspace validation.
func wizardMerchantFromAuth(
	ctx context.Context,
	op string,
	auth permission.AuthContext,
	required permission.Permission,
) (model.ExternalMerchantID, error) {
	merchant, err := merchantFromAuth(ctx, op, auth, required)
	if err != nil {
		return model.ExternalMerchantID{}, err
	}

	if !auth.HasAnyPermission(required) {
		return model.ExternalMerchantID{}, cerr.Forbidden(fmt.Errorf("%s: merchant onboarding permission is required", op))
	}

	return merchant, nil
}

func (u *OnboardingWizardReader) applyPublicationCapability(
	ctx context.Context,
	auth permission.AuthContext,
	owner model.ExternalMerchantID,
	facts repo.OnboardingWizardSnapshot,
	out *OnboardingWizardStatus,
) {
	if out.Master == nil || !out.Master.Effective {
		return
	}

	var selected *repo.OnboardingWizardPoint
	for i := range facts.Points {
		if facts.Points[i].Selected {
			selected = &facts.Points[i]
			break
		}
	}

	if selected == nil || selected.ChannelSuspended || selected.ChannelActivationStale || selected.Status != model.ActiveAcceptancePointStatus || selected.LifecycleRevision <= 0 {
		return
	}

	canManage := auth.HasAnyPermission(permission.MerchantPaymentLinksManageMerchant) && !auth.TenantID.IsZero() && !auth.ContextID.IsZero()
	validLink := selected.PaymentLinks.ValidPublishedCount > 0
	if !canManage && !validLink {
		out.addBlocker("PAYMENT_LINK_MANAGE_PERMISSION_REQUIRED")
		return
	}

	if u.commercial == nil {
		out.addBlocker("POINT_PUBLICATION_READINESS_UNCONFIRMED")
		return
	}

	plans := make([]model.PointActivationPlanSelection, 0, len(selected.Eligibility))
	for _, grant := range selected.Eligibility {
		if !grant.Current || !grant.Status.IsApproved() || grant.Revision < 1 || grant.MerchantPaused || grant.AdminSuspended {
			continue
		}

		plans = append(plans, model.PointActivationPlanSelection{PlanID: grant.PlanID, PlanVersionID: grant.PlanVersionID})
	}

	if len(plans) == 0 {
		out.Readiness.PublicationCommercial = "blocked"
		out.addBlocker("POINT_NO_ELIGIBLE_PLAN")
		return
	}

	results, err := u.commercial(ctx, auth, selected.ID, selected.LifecycleRevision, plans)
	if err != nil || len(results) != len(plans) {
		if cerr.IsCode(err, cerr.CodeConflict) || cerr.IsCode(err, cerr.CodeForbidden) {
			out.Readiness.PublicationCommercial = "blocked"
		}

		out.addBlocker("POINT_PUBLICATION_READINESS_UNCONFIRMED")
		return
	}

	for i, err := range results {
		if err != nil {
			if cerr.IsCode(err, cerr.CodeConflict) || cerr.IsCode(err, cerr.CodeForbidden) {
				out.Readiness.PublicationCommercial = "blocked"
			}

			continue
		}

		out.PublicationReadyPlans = append(out.PublicationReadyPlans, plans[i])
	}

	if len(out.PublicationReadyPlans) == 0 {
		out.addBlocker("POINT_PUBLICATION_READINESS_UNCONFIRMED")
		return
	}

	out.Readiness.PublicationCommercial = "ready"
	out.CanIssuePaymentLink = canManage
	// Only a missing/currently invalid publication needs a new link. A valid
	// publication without a live plan is deliberately retained for Resume.
	if !validLink {
		if canManage {
			if !slices.Contains(out.NextActions, "issue_payment_link") {
				out.NextActions = append(out.NextActions, "issue_payment_link")
			}
		}

		return
	}

	if selected.PaymentLinks.UsablePublishedCount == 0 {
		out.Readiness.PublicationCommercial = "blocked"
		out.addBlocker("POINT_PUBLICATION_READINESS_UNCONFIRMED")
		return
	}

	u.observeSettlementReadiness(ctx, owner, selected.Destination, out)
}

func (u *OnboardingWizardReader) observeSettlementReadiness(
	ctx context.Context,
	owner model.ExternalMerchantID,
	pinned *model.SettlementDestinationReference,
	out *OnboardingWizardStatus,
) {
	if u.destination == nil {
		out.Readiness.SettlementReadiness = "not_configured"
		out.addBlocker("POINT_SETTLEMENT_PROVIDER_NOT_CONFIGURED")
		return
	}

	if pinned == nil || !pinned.IsValid() {
		out.addBlocker(string(merchantadmission.PointReadinessSettlementUnknown))
		return
	}

	// A single read for the selected, currently published Point, outside every
	// database transaction. This observation is advisory: checkout confirmation
	// must still revalidate all commercial and financial evidence.
	observed, err := u.destination(ctx, owner)
	if err != nil {
		if errors.Is(err, extcheckoutpayment.ErrSettlementDestinationNotReady) {
			out.Readiness.SettlementReadiness = "not_ready"
			out.addBlocker("POINT_SETTLEMENT_NOT_READY")
			return
		}

		out.addBlocker(string(merchantadmission.PointReadinessSettlementUnknown))
		return
	}

	if !observed.IsValid() || observed.ObservedAt.After(u.clk.Now().UTC()) || observed.ObservedAt.Before(pinned.ObservedAt) {
		out.addBlocker(string(merchantadmission.PointReadinessSettlementUnknown))
		return
	}

	observedAt := observed.ObservedAt.UTC()
	out.Readiness.SettlementObservedAt = &observedAt
	if observed.ID != pinned.ID || observed.Version != pinned.Version {
		out.Readiness.SettlementReadiness = "destination_changed"
		out.addBlocker("POINT_SETTLEMENT_DESTINATION_CHANGED")
		return
	}

	out.Readiness.SettlementReadiness = "ready"
	out.Readiness.OperationalReady = true
	out.PurchaseAvailable = true
	out.NewCommitmentAllowed = true
}

func (u *OnboardingWizardReader) applyAnnexTerms(ctx context.Context, owner model.ExternalMerchantID, facts *repo.OnboardingWizardSnapshot, at time.Time) error {
	if u.annexTerms == nil || facts.Profile == nil || facts.Master == nil || !wizardDocument(*facts.Master, at).Effective || (facts.Review != nil && facts.Review.Status.BlocksAdvance()) {
		return nil
	}
	for i := range facts.Points {
		point := &facts.Points[i]
		if !point.Selected || point.ChannelSuspended || point.ChannelActivationStale || (point.Status != model.ActiveAcceptancePointStatus && point.Status != model.PendingReadinessAcceptancePointStatus) {
			continue
		}
		inputs := []agreementuc.EnsureOnboardingAnnexInput{}
		for _, grant := range point.Eligibility {
			if grant.Current && grant.Status.IsApproved() && grant.Revision > 0 {
				inputs = append(inputs, agreementuc.EnsureOnboardingAnnexInput{
					MerchantID: owner, Scope: model.PointEligibilityScope{MerchantProfileID: facts.Profile.ID, AcceptancePointID: point.ID, PlanID: grant.PlanID, PlanVersionID: grant.PlanVersionID},
					MasterID: facts.Master.ID, ApprovalRevision: grant.Revision,
				})
			}
		}
		if len(inputs) == 0 {
			continue
		}
		documents, available, err := u.annexTerms(ctx, inputs)
		if err != nil {
			return err
		}
		for j := range point.Eligibility {
			if yes, ok := available[point.Eligibility[j].PlanVersionID]; ok {
				point.Eligibility[j].TermsAvailable = &yes
			}
		}
		for j := range point.Annexes {
			doc := &point.Annexes[j]
			if doc.PlanVersionID != nil {
				if _, ok := available[*doc.PlanVersionID]; ok {
					yes := documents[doc.ID]
					doc.TermsCurrent = &yes
				}
			}
		}
	}
	return nil
}

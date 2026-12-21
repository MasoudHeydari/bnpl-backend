package merchantparticipationuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// OnboardingWizardReader is the single read model for resumable point-based
// onboarding. It does not alter the Outlet-based participation status.
type OnboardingWizardReader struct {
	pool    repo.Pool
	clk     clock.Clock
	read    func(context.Context, repo.Conn, model.ExternalMerchantID, time.Time) (repo.OnboardingWizardSnapshot, error)
	preview func(context.Context, permission.AuthContext, model.MerchantAcceptancePointID, int64) error
}

// UsePreviewIssuanceEvaluator binds the same publication policy used by Point
// Payment Link issuance. A missing evaluator fails closed.
func (u *OnboardingWizardReader) UsePreviewIssuanceEvaluator(
	preview func(context.Context, permission.AuthContext, model.MerchantAcceptancePointID, int64) error,
) {
	u.preview = preview
}

func NewOnboardingWizardReader(
	pool repo.Pool,
	clk clock.Clock,
	read func(context.Context, repo.Conn, model.ExternalMerchantID, time.Time) (repo.OnboardingWizardSnapshot, error),
) (*OnboardingWizardReader, error) {
	const op = "merchantparticipationuc.NewOnboardingWizardReader"

	if pool == nil || clk == nil || read == nil {
		return nil, fmt.Errorf("%s: pool, clock and scoped snapshot reader are required", op)
	}

	return &OnboardingWizardReader{pool: pool, clk: clk, read: read}, nil
}

type OnboardingWizardStatus struct {
	CurrentStage               string                        `json:"current_stage"`
	CompletedStages            []string                      `json:"completed_stages"`
	Draft                      *repo.OnboardingWizardDraft   `json:"draft"`
	Profile                    *repo.OnboardingWizardProfile `json:"merchant_profile"`
	Master                     *OnboardingWizardDocument     `json:"master_agreement"`
	Points                     []OnboardingWizardPoint       `json:"acceptance_points"`
	Readiness                  OnboardingWizardReadiness     `json:"readiness"`
	Blockers                   []StatusBlocker               `json:"blockers"`
	NextActions                []string                      `json:"next_actions"`
	AgreementDocumentsAccess   string                        `json:"agreement_documents_access" enums:"available,restricted"`
	CanIssuePaymentLink        bool                          `json:"can_issue_payment_link"`
	CanIssuePreviewPaymentLink bool                          `json:"can_issue_preview_payment_link"`
	PurchaseAvailable          bool                          `json:"purchase_available"`
	NewCommitmentAllowed       bool                          `json:"new_commitment_allowed"`
}

type OnboardingWizardDocument struct {
	ID               model.AgreementID             `json:"id" swaggertype:"string" format:"uuid"`
	Status           model.AgreementStatus         `json:"status"`
	TemplateID       model.AgreementTemplateID     `json:"template_id" swaggertype:"string" format:"uuid"`
	TemplateVersion  int                           `json:"template_version"`
	Digest           string                        `json:"document_sha256,omitempty"`
	Acknowledged     bool                          `json:"acknowledged"`
	Effective        bool                          `json:"effective"`
	MasterID         *model.AgreementID            `json:"master_id,omitempty" swaggertype:"string" format:"uuid"`
	PlanVersionID    *model.FinancingPlanVersionID `json:"plan_version_id,omitempty" swaggertype:"string" format:"uuid"`
	ApprovalRevision int64                         `json:"approval_revision,omitempty"`
}

type OnboardingWizardPoint struct {
	ID                model.MerchantAcceptancePointID     `json:"id" swaggertype:"string" format:"uuid"`
	Channel           model.ExternalSalesChannelID        `json:"sales_channel_id" swaggertype:"string"`
	Status            model.MerchantAcceptancePointStatus `json:"status"`
	LifecycleRevision int64                               `json:"lifecycle_revision"`
	Selected          bool                                `json:"selected"`
	Eligibility       []repo.OnboardingWizardEligibility  `json:"eligibility"`
	Annexes           []OnboardingWizardDocument          `json:"annexes"`
}

type OnboardingWizardReadiness struct {
	CommercialTerms     string `json:"commercial_terms" enums:"unconfirmed,snapshot_available"`
	SettlementReadiness string `json:"settlement_readiness" enums:"unknown"`
	OperationalReady    bool   `json:"operational_ready"`
}

// Get reads only the merchant associated with the verified full workspace.
func (u *OnboardingWizardReader) Get(ctx context.Context, auth permission.AuthContext) (OnboardingWizardStatus, error) {
	const op = "merchantparticipationuc.OnboardingWizardReader.Get"

	owner, err := wizardMerchantFromAuth(ctx, op, auth, permission.MerchantParticipationsReadMerchant)
	if err != nil {
		return OnboardingWizardStatus{}, err
	}

	at := u.clk.Now().UTC()
	var facts repo.OnboardingWizardSnapshot
	err = u.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var readErr error
		facts, readErr = u.read(ctx, conn, owner, at)
		return readErr
	})
	if err != nil {
		return OnboardingWizardStatus{}, fmt.Errorf("%s: load wizard status: %w", op, err)
	}

	out := projectOnboardingWizard(facts, at)
	u.applyPreviewIssuanceCapability(ctx, auth, &out)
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

	return out, nil
}

func projectOnboardingWizard(facts repo.OnboardingWizardSnapshot, at time.Time) OnboardingWizardStatus {
	out := OnboardingWizardStatus{
		Draft: facts.Draft, Profile: facts.Profile,
		CompletedStages: []string{},
		Points:          []OnboardingWizardPoint{},
		Blockers:        []StatusBlocker{},
		NextActions:     []string{},
		Readiness: OnboardingWizardReadiness{
			CommercialTerms: "unconfirmed", SettlementReadiness: "unknown",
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
			Annexes: []OnboardingWizardDocument{},
		}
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
		Effective: raw.Acknowledged && raw.Digest != "" && raw.GoverningSince != nil && agreement.IsEffectiveAt(at),
		MasterID:  raw.MasterID, PlanVersionID: raw.PlanVersionID, ApprovalRevision: raw.ApprovalRevision,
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
	if point.Status != model.PendingReadinessAcceptancePointStatus && point.Status != model.ActiveAcceptancePointStatus {
		out.stopAt("acceptance_point_blocked", string(merchantadmission.PointReadinessLocalDenied), "")
		return
	}

	current := map[model.FinancingPlanVersionID]int64{}
	for _, entry := range point.Eligibility {
		if entry.Current && entry.Status == model.ApprovedEligibilityStatus {
			current[entry.PlanVersionID] = entry.Revision
		}
	}

	if len(current) == 0 {
		out.stopAt("eligibility_pending", "POINT_FINANCING_ELIGIBILITY_REQUIRED", "")
		return
	}

	out.complete("financing_eligibility_approved")
	furthest := 0
	for _, a := range point.Annexes {
		if a.MasterID == nil || *a.MasterID != out.Master.ID || a.PlanVersionID == nil ||
			a.ApprovalRevision <= 0 || current[*a.PlanVersionID] != a.ApprovalRevision {
			continue
		}

		out.Readiness.CommercialTerms = "snapshot_available"
		switch {
		case a.Effective:
			furthest = max(furthest, 3)

		case a.Acknowledged:
			furthest = max(furthest, 2)

		case a.Status == model.PendingAcceptanceAgreementStatus && a.Digest != "":
			furthest = max(furthest, 1)
		}
	}

	if furthest < 1 {
		out.stopAt("annex_issuance_pending", "COMMERCIAL_ANNEX_ISSUANCE_REQUIRED", "")
		return
	}

	out.complete("annex_issued")
	if furthest < 2 {
		out.stopAt("annex_acceptance", "COMMERCIAL_ANNEX_ACCEPTANCE_REQUIRED", "review_annex_for_acceptance")
		return
	}

	out.complete("annex_acknowledged")
	if furthest < 3 {
		out.stopAt("annex_activation_pending", "COMMERCIAL_ANNEX_EFFECTIVE_REQUIRED", "")
		return
	}

	out.complete("annex_effective")
	if point.Status == model.ActiveAcceptancePointStatus {
		out.complete("point_activated")
		out.PurchaseAvailable = false
		out.NewCommitmentAllowed = false
		out.stopAt("payment_link_pending", string(merchantadmission.PointReadinessOriginationClosed), "")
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

func (u *OnboardingWizardReader) applyPreviewIssuanceCapability(
	ctx context.Context,
	auth permission.AuthContext,
	out *OnboardingWizardStatus,
) {
	out.CanIssuePaymentLink = false
	out.CanIssuePreviewPaymentLink = false
	out.PurchaseAvailable = false
	out.NewCommitmentAllowed = false

	if out.CurrentStage != "payment_link_pending" {
		return
	}

	if u.preview == nil {
		out.addBlocker("PREVIEW_PAYMENT_LINK_UNAVAILABLE")
		return
	}

	var selected *OnboardingWizardPoint
	for i := range out.Points {
		if out.Points[i].Selected {
			selected = &out.Points[i]
			break
		}
	}

	if selected == nil || selected.Status != model.ActiveAcceptancePointStatus || selected.LifecycleRevision <= 0 {
		out.addBlocker("PREVIEW_PAYMENT_LINK_UNAVAILABLE")
		return
	}

	if err := u.preview(ctx, auth, selected.ID, selected.LifecycleRevision); err != nil {
		out.addBlocker("PREVIEW_PAYMENT_LINK_UNAVAILABLE")
		return
	}

	out.CanIssuePreviewPaymentLink = true
	out.NextActions = []string{"issue_preview_payment_link"}
}

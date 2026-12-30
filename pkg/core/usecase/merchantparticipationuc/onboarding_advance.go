package merchantparticipationuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// OnboardingAdvanceSources invokes the actual application commands. No source
// can supply a simulated acknowledgment or override a financial prerequisite.
type OnboardingAdvanceSources struct {
	SelectPlans    func(context.Context, model.MerchantOnboardingDraftID, uuid.UUID, []model.FinancingPlanVersionID) (OnboardingPlanSelectionOutput, error)
	EnsureMaster   func(context.Context, agreementuc.EnsureOnboardingMasterInput) (agreementuc.Output, error)
	ActivateMaster func(context.Context, model.ExternalMerchantID, model.AgreementID) (agreementuc.Output, error)
	BindPoint      func(context.Context, model.MerchantOnboardingDraftID, int64) (model.MerchantAcceptancePoint, error)
	EnsureAnnex    func(context.Context, agreementuc.EnsureOnboardingAnnexInput) (agreementuc.Output, error)
	ActivateAnnex  func(context.Context, model.ExternalMerchantID, model.AgreementID) (agreementuc.Output, error)
	ActivatePoint  func(context.Context, AutoActivatePointInput) (AutoActivatePointOutput, error)
	RecordOutcome  func(context.Context, uuid.UUID, model.MerchantOnboardingDraftID, string, error) error
}

type OnboardingAdvanceOutput struct {
	Wizard          OnboardingWizardStatus
	PerformedStages []string
	WaitingFor      string
	AvailablePlans  []OnboardingPlanOption
}

// AdvanceApplication resumes an exact sealed application through supported
// deterministic stages. Each command owns its durable transaction and receipt;
// there is no outer transaction around network I/O. Consent, unresolved plan
// approval and explicit publication remain separate actor-controlled steps.
func (u *OnboardingWizardReader) AdvanceApplication(ctx context.Context, sources OnboardingAdvanceSources, draftID model.MerchantOnboardingDraftID) (OnboardingAdvanceOutput, error) {
	const op = "merchantparticipationuc.OnboardingWizardReader.AdvanceApplication"
	auth, _ := permission.FromContext(ctx)
	owner, err := wizardMerchantFromAuth(ctx, op, auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return OnboardingAdvanceOutput{}, err
	}
	if auth.TenantID.IsZero() || auth.ContextID.IsZero() || !auth.HasAnyPermission(permission.MerchantParticipationsReadMerchant) {
		return OnboardingAdvanceOutput{}, cerr.Forbidden(fmt.Errorf("%s: scoped application read and submit permissions required", op))
	}
	if draftID.IsZero() {
		return OnboardingAdvanceOutput{}, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft)
	}
	if sources.SelectPlans == nil || sources.EnsureMaster == nil || sources.ActivateMaster == nil || sources.BindPoint == nil || sources.EnsureAnnex == nil || sources.ActivateAnnex == nil || sources.ActivatePoint == nil || sources.RecordOutcome == nil {
		return OnboardingAdvanceOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: required application steps are unavailable", op))
	}
	out := OnboardingAdvanceOutput{PerformedStages: []string{}}
	previous := ""
	attempt := uuid.New()
	// There are six autonomous stages. One additional iteration reads the
	// resulting durable state, even if all six could advance without a pause.
	for range 10 {
		at := u.clk.Now().UTC()
		facts, err := u.readApplication(ctx, owner, draftID, at)
		if err != nil {
			return out, err
		}
		if err := u.applyAnnexTerms(ctx, owner, &facts, at); err != nil {
			return out, err
		}
		status := projectOnboardingWizard(facts, at)
		if facts.Review != nil && (facts.Review.Status == model.RetryableOnboardingReviewStatus || facts.Review.Status == model.ApprovedRetryOnboardingReviewStatus) && facts.Review.Stage != status.CurrentStage {
			if err := sources.RecordOutcome(ctx, attempt, draftID, facts.Review.Stage, nil); err != nil {
				return out, err
			}
			// Re-read the current exception state before issuing any command.
			continue
		}
		if facts.Review != nil && facts.Review.Status.BlocksAdvance() {
			out.WaitingFor = "review_required"
			if facts.Review.Status == model.RejectedOnboardingReviewStatus {
				out.WaitingFor = "rejected"
			}
			out.Wizard, err = u.Get(ctx, auth, draftID)
			return out, err
		}

		if previous == status.CurrentStage {
			return out, cerr.Conflict(fmt.Errorf("%s: stage did not advance", op))
		}
		var wait string
		if status.CurrentStage == "eligibility_pending" {
			var selection OnboardingPlanSelectionOutput
			selection, err = sources.SelectPlans(ctx, draftID, attempt, nil)
			out.AvailablePlans = selection.Available
			if err == nil {
				wait = onboardingPlanWait(selection)
			}
		} else {
			wait, err = runOnboardingStage(ctx, sources, owner, onboardingCommandActor{SubjectID: auth.SubjectID, Tenant: auth.TenantID, Context: auth.ContextID}, &auth, status)
		}
		if err != nil {
			auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			auditErr := sources.RecordOutcome(auditCtx, attempt, draftID, status.CurrentStage, err)
			cancel()
			return out, fmt.Errorf("%s: %s: %w", op, status.CurrentStage, errors.Join(err, auditErr))
		}

		if wait != "" {
			out.WaitingFor = wait
			out.Wizard, err = u.Get(ctx, auth, draftID)
			if err != nil {
				return out, err
			}
			// No arbitrary plan selection when several current grants exist.
			if wait == "plan_selection" {
				out.Wizard.addBlocker("POINT_PLAN_SELECTION_REQUIRED")
			}

			if wait == "no_eligible_plan" {
				out.Wizard.addBlocker("POINT_NO_ELIGIBLE_PLAN")
			}
			return out, nil
		}
		if facts.Review != nil && facts.Review.Stage == status.CurrentStage && (facts.Review.Status == model.RetryableOnboardingReviewStatus || facts.Review.Status == model.ApprovedRetryOnboardingReviewStatus) {
			if err := sources.RecordOutcome(ctx, attempt, draftID, status.CurrentStage, nil); err != nil {
				return out, err
			}
		}
		out.PerformedStages = append(out.PerformedStages, status.CurrentStage)
		previous = status.CurrentStage
	}
	return out, cerr.InternalError(fmt.Errorf("%s: application stage limit exceeded", op))
}

func runOnboardingStage(
	ctx context.Context, sources OnboardingAdvanceSources, owner model.ExternalMerchantID,
	actor onboardingCommandActor, auth *permission.AuthContext, status OnboardingWizardStatus,
) (string, error) {
	if status.Draft == nil || !status.Draft.Sealed {
		return "draft_submission", nil
	}
	switch status.CurrentStage {
	case "master_issuance_pending":
		_, err := sources.EnsureMaster(ctx, agreementuc.EnsureOnboardingMasterInput{MerchantID: owner, DraftID: status.Draft.ID, DraftRevision: status.Draft.Revision})
		return "", err
	case "master_activation_pending":
		if status.Master == nil || !status.Master.Acknowledged {
			return "master_consent", nil
		}
		_, err := sources.ActivateMaster(ctx, owner, status.Master.ID)
		return "", err
	case "master_acceptance":
		return "master_consent", nil
	case "acceptance_point_pending":
		_, err := sources.BindPoint(ctx, status.Draft.ID, status.Draft.Revision)
		return "", err
	case "eligibility_pending":
		return "eligibility_approval", nil
	case "annex_issuance_pending":
		point, found := selectedOnboardingPoint(status)
		if !found || status.Master == nil || status.Profile == nil {
			return "", cerr.Conflict(model.ErrPointTermsNotCovered)
		}
		grants := currentOnboardingGrants(point)
		if len(grants) == 0 {
			return "", cerr.Conflict(model.ErrPointTermsNotCovered)
		}

		for _, grant := range grants {
			issued := false
			for _, annex := range point.Annexes {
				if onboardingAnnexMatches(annex, status.Master.ID, grant) && (annex.Effective || annex.Acknowledged || annex.Status == model.PendingAcceptanceAgreementStatus && annex.Digest != "") {
					issued = true
					break
				}
			}

			if issued {
				continue
			}

			_, err := sources.EnsureAnnex(ctx, agreementuc.EnsureOnboardingAnnexInput{MerchantID: owner, Scope: model.PointEligibilityScope{MerchantProfileID: status.Profile.ID, AcceptancePointID: point.ID, PlanID: grant.PlanID, PlanVersionID: grant.PlanVersionID}, MasterID: status.Master.ID, ApprovalRevision: grant.Revision})
			if err != nil {
				return "", err
			}
		}

		return "", nil
	case "annex_acceptance":
		return "annex_consent", nil
	case "annex_activation_pending":
		point, found := selectedOnboardingPoint(status)
		if !found || status.Master == nil {
			return "", cerr.Conflict(model.ErrPointTermsNotCovered)
		}
		activated := 0
		for _, grant := range currentOnboardingGrants(point) {
			var pending model.AgreementID
			for _, annex := range point.Annexes {
				if !onboardingAnnexMatches(annex, status.Master.ID, grant) || !annex.Acknowledged || annex.Effective || annex.Status != model.PendingAcceptanceAgreementStatus {
					continue
				}

				if !pending.IsZero() {
					return "", cerr.Conflict(model.ErrPointTermsNotCovered)
				}

				pending = annex.ID
			}

			if pending.IsZero() {
				continue
			}

			_, err := sources.ActivateAnnex(ctx, owner, pending)
			if err != nil {
				return "", err
			}

			activated++
		}

		if activated == 0 {
			return "", cerr.Conflict(model.ErrPointTermsNotCovered)
		}

		return "", nil
	case "point_activation_pending":
		point, found := selectedOnboardingPoint(status)
		if !found {
			return "", cerr.Conflict(model.ErrInvalidAcceptancePointTransition)
		}
		id := uuid.NewSHA1(point.ID.UUID(), []byte(fmt.Sprintf("bnpl:onboarding:point:activate:v1:%s:%d:%s:%s:%s", status.Draft.ID, point.LifecycleRevision, actor.SubjectID, actor.Tenant, actor.Context)))
		selected := []model.PointActivationPlanSelection{}
		for _, grant := range currentOnboardingGrants(point) {
			selected = append(selected, model.PointActivationPlanSelection{PlanID: grant.PlanID, PlanVersionID: grant.PlanVersionID})
		}

		input := AutoActivatePointInput{CommandID: id, PointID: point.ID, ExpectedRevision: point.LifecycleRevision, SelectedPlans: selected, ApplicationDraftID: status.Draft.ID}
		if auth != nil {
			input.Auth = *auth
		}
		_, err := sources.ActivatePoint(ctx, input)
		return "", err
	case "onboarding_complete":
		return "complete", nil
	default:
		return "review_required", nil
	}
}

func selectedOnboardingPoint(status OnboardingWizardStatus) (OnboardingWizardPoint, bool) {
	var result OnboardingWizardPoint
	for _, point := range status.Points {
		if point.Selected {
			if !result.ID.IsZero() {
				return OnboardingWizardPoint{}, false
			}
			result = point
		}
	}
	return result, !result.ID.IsZero()
}

func currentOnboardingGrants(point OnboardingWizardPoint) []repo.OnboardingWizardEligibility {
	out := []repo.OnboardingWizardEligibility{}
	for _, grant := range point.Eligibility {
		if grant.Current && grant.Status == model.ApprovedEligibilityStatus && grant.Revision > 0 && (grant.TermsAvailable == nil || *grant.TermsAvailable) {
			out = append(out, grant)
		}
	}
	return out
}

// onboardingAnnexMatches compares exact plan, approval, and Master scope.
func onboardingAnnexMatches(annex OnboardingWizardDocument, master model.AgreementID, grant repo.OnboardingWizardEligibility) bool {
	return (annex.TermsCurrent == nil || *annex.TermsCurrent) && annex.MasterID != nil && *annex.MasterID == master && annex.PlanVersionID != nil && *annex.PlanVersionID == grant.PlanVersionID &&
		annex.ApprovalRevision > 0 && annex.ApprovalRevision == grant.Revision
}

func onboardingPlanWait(selection OnboardingPlanSelectionOutput) string {
	if len(selection.Selected) != 0 {
		return ""
	}

	if len(selection.Available) == 0 {
		return "no_eligible_plan"
	}

	return "plan_selection"
}

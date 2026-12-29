package merchantparticipationuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

const (
	onboardingPlanSelectionOperation = "merchant.onboarding.select_point_plans.v1"
	maxOnboardingPlanOptions         = 100
	onboardingPlanCatalogPageSize    = 100
)

// OnboardingPlanOption is a policy-owned offer, not an accepted Annex.
type OnboardingPlanOption struct {
	PlanID                   model.FinancingPlanID
	PlanVersionID            model.FinancingPlanVersionID
	Code                     string
	CreditKind               model.CreditKind
	Currency                 model.Currency
	MaxPurchaseAmountMinor   uint64
	MaxRepaymentTenureMonths uint
}

type OnboardingPlanSelectionOutput struct {
	Available []OnboardingPlanOption
	Selected  []model.PointEligibilityEvent
}

// OnboardingPlanSources uses the same scoped policy and Master evidence as
// Annex issuance. A policy observation is not permission to originate a sale.
type OnboardingPlanSources struct {
	PointEligibilityRepositories
	Policies      agreementuc.PointAnnexPolicies
	RequireMaster func(context.Context, repo.Tx, model.MerchantProfileID) error
	ReadSnapshot  func(context.Context, repo.Tx, model.ExternalMerchantID, time.Time, model.MerchantOnboardingDraftID) (repo.OnboardingWizardSnapshot, error)
}

type onboardingPlanCandidate struct {
	Option         OnboardingPlanOption
	Terms          model.PointFinancialTerms
	PolicyEvidence json.RawMessage
}

type onboardingPlanSelectionReceipt struct {
	OnboardingPlanSelectionOutput
	Authority model.DecisionActorType
	Evidence  map[string]onboardingPlanCandidate
}

// SelectOnboardingPlans is an initial Point application command. Empty
// versions are accepted only from the internal automatic progression: one
// eligible plan can proceed, several require explicit merchant selection.
// The actual actor triggers the system policy decision; no admin is impersonated.
func (u *OnboardingDrafts) SelectOnboardingPlans(ctx context.Context, sources OnboardingPlanSources, draftID model.MerchantOnboardingDraftID, commandID uuid.UUID, versions []model.FinancingPlanVersionID) (OnboardingPlanSelectionOutput, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.SelectOnboardingPlans"
	var out OnboardingPlanSelectionOutput
	auth, _ := permission.FromContext(ctx)
	owner, err := wizardMerchantFromAuth(ctx, op, auth, permission.MerchantParticipationsSubmitMerchant)
	if err != nil {
		return out, err
	}

	if auth.TenantID.IsZero() || auth.ContextID.IsZero() || !auth.HasAnyPermission(permission.MerchantParticipationsReadMerchant) {
		return out, cerr.Forbidden(fmt.Errorf("%s: scoped application read and submit permissions required", op))
	}

	if commandID == uuid.Nil || draftID.IsZero() || len(versions) > maxOnboardingPlanOptions {
		return out, cerr.InvalidArgument(model.ErrInvalidOnboardingDraft)
	}

	if sources.Profiles == nil || sources.Points == nil || sources.Plans == nil || sources.Policies == nil || sources.RequireMaster == nil || sources.ReadSnapshot == nil {
		return out, cerr.ServiceUnavailable(fmt.Errorf("%s: application plan sources are required", op))
	}

	versions = slices.Clone(versions)
	slices.SortFunc(versions, func(a, b model.FinancingPlanVersionID) int { return strings.Compare(a.String(), b.String()) })
	for i, version := range versions {
		if version.IsZero() || (i > 0 && versions[i-1] == version) {
			return out, cerr.InvalidArgument(fmt.Errorf("%s: exact unique plan versions required", op))
		}
	}

	intent := struct {
		Draft    model.MerchantOnboardingDraftID
		Owner    model.ExternalMerchantID
		Versions []model.FinancingPlanVersionID
		Actor    model.SubjectID
		Tenant   model.TenantID
		Context  model.ContextID
	}{draftID, owner, versions, auth.SubjectID, auth.TenantID, auth.ContextID}
	receipt, _, err := commandreceipt.RunInPool(ctx, u.pool, u.receipts, commandID, onboardingPlanSelectionOperation, intent, func(ctx context.Context, tx repo.Tx) (onboardingPlanSelectionReceipt, error) {
		return u.selectPointPlans(ctx, tx, sources, owner, draftID, commandID, auth.SubjectID, versions)
	})
	if err != nil {
		return out, err
	}

	return receipt.OnboardingPlanSelectionOutput, nil
}

func (u *OnboardingDrafts) selectPointPlans(ctx context.Context, tx repo.Tx, sources OnboardingPlanSources, owner model.ExternalMerchantID, draftID model.MerchantOnboardingDraftID, commandID uuid.UUID, actor model.SubjectID, versions []model.FinancingPlanVersionID) (onboardingPlanSelectionReceipt, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.selectPointPlans"
	result := onboardingPlanSelectionReceipt{
		OnboardingPlanSelectionOutput: OnboardingPlanSelectionOutput{Available: []OnboardingPlanOption{}, Selected: []model.PointEligibilityEvent{}},
		Authority:                     model.SystemDecisionActorType,
		Evidence:                      map[string]onboardingPlanCandidate{},
	}
	profileQ := sources.Profiles.Tx(tx)
	profile, err := profileQ.LockByMerchantID(ctx, owner)
	if err != nil {
		return result, err
	}

	if profile.ExternalMerchantID != owner || profile.ID.IsZero() || !profile.Status.IsValid() || profile.Status.IsTerminal() || profile.Status == model.SuspendedMerchantStatus || profile.Status == model.DeactivatedMerchantStatus {
		return result, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	err = u.RequireApplicationAdvance(ctx, tx, owner, draftID)
	if err != nil {
		return result, err
	}

	err = sources.RequireMaster(ctx, tx, profile.ID)
	if err != nil {
		return result, err
	}

	facts, err := sources.ReadSnapshot(ctx, tx, owner, u.clock.Now().UTC(), draftID)
	if err != nil {
		return result, err
	}

	if facts.Draft == nil || !facts.Draft.Sealed || facts.Draft.ID != draftID || facts.Profile == nil || facts.Profile.ID != profile.ID {
		return result, cerr.Conflict(model.ErrInvalidOnboardingDraft)
	}

	view, found := selectedOnboardingPoint(projectOnboardingWizard(facts, u.clock.Now().UTC()))
	if !found || view.Status != model.PendingReadinessAcceptancePointStatus {
		return result, cerr.Conflict(model.ErrInvalidAcceptancePointTransition)
	}

	pointQ := sources.Points.Tx(tx)
	point, err := pointQ.GetByID(ctx, profile.ID, view.ID)
	if err != nil {
		return result, err
	}

	if point.Status != model.PendingReadinessAcceptancePointStatus || point.MerchantProfileID != profile.ID || point.SalesChannel.ValidateBinding(owner, facts.Draft.Channel) != nil {
		return result, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	candidates, err := pointPlanCandidates(ctx, tx, sources, point)
	if err != nil {
		return result, err
	}

	byVersion := make(map[model.FinancingPlanVersionID]onboardingPlanCandidate, len(candidates))
	for _, candidate := range candidates {
		result.Available = append(result.Available, candidate.Option)
		byVersion[candidate.Option.PlanVersionID] = candidate
	}

	// An existing selection is never silently expanded, replaced or restored
	// after revocation. A repeated exact selection returns existing evidence.
	if len(view.Eligibility) > 0 {
		grants := currentOnboardingGrants(view)
		if len(grants) == 0 || len(grants) != len(view.Eligibility) {
			return result, cerr.Conflict(model.ErrPointTermsNotCovered)
		}

		if len(versions) > 0 && len(grants) != len(versions) {
			return result, cerr.Conflict(fmt.Errorf("%s: initial plan selection already exists", op))
		}

		for _, grant := range grants {
			if _, eligible := byVersion[grant.PlanVersionID]; !eligible || (len(versions) > 0 && !slices.Contains(versions, grant.PlanVersionID)) {
				return result, cerr.Conflict(model.ErrPointTermsNotCovered)
			}

			event, err := pointQ.LatestEligibility(ctx, model.PointEligibilityScope{MerchantProfileID: profile.ID, AcceptancePointID: point.ID, PlanID: grant.PlanID, PlanVersionID: grant.PlanVersionID})
			if err != nil {
				return result, err
			}

			result.Selected = append(result.Selected, event)
		}

		return result, nil
	}

	if len(candidates) == 0 {
		if len(versions) == 0 {
			return result, nil
		}

		return result, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	if len(versions) == 0 {
		if len(candidates) > 1 {
			return result, nil
		}

		versions = []model.FinancingPlanVersionID{candidates[0].Option.PlanVersionID}
	}

	for _, version := range versions {
		candidate, eligible := byVersion[version]
		if !eligible {
			return result, cerr.Conflict(model.ErrPointTermsNotCovered)
		}

		event := model.PointEligibilityEvent{
			Scope:  model.PointEligibilityScope{MerchantProfileID: profile.ID, AcceptancePointID: point.ID, PlanID: candidate.Option.PlanID, PlanVersionID: version},
			Status: model.ApprovedEligibilityStatus, Revision: 1, Actor: actor,
			CommandID: uuid.NewSHA1(commandID, []byte(version.String())), OccurredAt: u.clock.Now().UTC().Truncate(time.Microsecond),
		}
		if err := pointQ.RecordEligibility(ctx, event); err != nil {
			return result, err
		}

		result.Selected = append(result.Selected, event)
		result.Evidence[version.String()] = candidate
	}

	return result, nil
}

// pointPlanCandidates never supplies missing declarations or arbitrary
// financial defaults. Platform catalog and live policy must both authorize.
func pointPlanCandidates(ctx context.Context, tx repo.Tx, sources OnboardingPlanSources, point model.MerchantAcceptancePoint) ([]onboardingPlanCandidate, error) {
	const op = "merchantparticipationuc.pointPlanCandidates"
	planQ := sources.Plans.Tx(tx)
	plans, err := onboardingPlanCatalog(ctx, planQ)
	if err != nil {
		return nil, fmt.Errorf("%s: read complete catalog: %w", op, err)
	}

	// Match the canonical selection lock order used during activation.
	slices.SortFunc(plans, func(a, b model.FinancingPlan) int { return strings.Compare(a.ID.String(), b.ID.String()) })
	out := []onboardingPlanCandidate{}
	for _, entry := range plans {
		plan, err := planQ.LockByID(ctx, entry.ID)
		if err != nil {
			return nil, err
		}

		if plan.Status != model.ActiveFinancingPlanStatus || !plan.CatalogVisible || !plan.CatalogRequestable || !plan.CreditKind.IsEnabled() {
			continue
		}

		version, err := planQ.GetVersionByNumber(ctx, plan.ID, plan.CurrentVersion)
		if err != nil {
			return nil, err
		}

		if !model.CatalogRuleForFinancingPlan(plan, version).Requestable {
			continue
		}

		schedule, err := version.ExecutableCheckoutSchedule(plan.CreditKind)
		if errors.Is(err, model.ErrFinancingPlanScheduleUnsupported) {
			continue
		}

		if err != nil {
			return nil, err
		}

		terms, selection, err := sources.Policies.CurrentPointFinancialTerms(ctx, tx, point, plan.Code)
		if errors.Is(err, dynamicpolicy.ErrNotConfigured) {
			// A missing matching policy is an unavailable product, not a
			// platform failure. Conflicts and infrastructure errors still
			// fail closed instead of being silently skipped.
			continue
		}

		if err != nil {
			return nil, err
		}

		limits := terms.PurchaseLimits
		if terms.AcceptancePointID != point.ID || !limits.Valid() || limits.Currency != terms.Currency || len(selection) == 0 {
			return nil, cerr.Conflict(model.ErrPointTermsNotCovered)
		}

		if !limits.AllowsPlan(plan.CreditKind, schedule) {
			continue
		}

		evidence, err := policymanagementuc.MarshalSelectionEvidence(selection...)
		if err != nil {
			return nil, err
		}

		out = append(out, onboardingPlanCandidate{
			Option: OnboardingPlanOption{PlanID: plan.ID, PlanVersionID: version.ID, Code: plan.Code, CreditKind: plan.CreditKind, Currency: limits.Currency, MaxPurchaseAmountMinor: limits.MaxPurchaseAmountMinor, MaxRepaymentTenureMonths: limits.MaxRepaymentTenureMonths},
			Terms:  terms, PolicyEvidence: evidence,
		})
	}

	return out, nil
}

// onboardingPlanCatalog consumes the existing exclusive code cursor in full.
// Catalog discovery is not limited by the independent per-command selection cap.
func onboardingPlanCatalog(ctx context.Context, plans repo.FinancingPlanTxQueryer) ([]model.FinancingPlan, error) {
	const op = "merchantparticipationuc.onboardingPlanCatalog"
	filter := repo.FinancingPlanListFilter{
		Status: model.ActiveFinancingPlanStatus, CatalogVisibleOnly: true, Limit: onboardingPlanCatalogPageSize,
	}
	out := []model.FinancingPlan{}
	for {
		page, err := plans.List(ctx, filter)
		if err != nil {
			return nil, err
		}

		for _, entry := range page {
			if entry.Code <= filter.AfterCode {
				return nil, fmt.Errorf("%s: non-increasing catalog cursor", op)
			}

			filter.AfterCode = entry.Code
			out = append(out, entry)
		}

		if len(page) < filter.Limit {
			return out, nil
		}
	}
}

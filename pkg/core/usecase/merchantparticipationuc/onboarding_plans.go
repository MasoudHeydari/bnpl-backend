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
	Name                     string
	InstallmentCount         int
	InitialPaymentRequired   bool
	CommissionRateBPS        model.RateBPS
	SettlementSchedule       []model.AgreementSettlementTerm
	CanSelect                bool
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
	Fence         repo.OnboardingApplicationFence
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

	return u.selectOnboardingPlans(ctx, sources, draftID, commandID, versions, owner,
		onboardingCommandActor{SubjectID: auth.SubjectID, Tenant: auth.TenantID, Context: auth.ContextID})
}

// ResumeSingletonOnboardingPlan runs only the existing policy-based
// singleton selection. Explicit multi-plan choice remains a user operation.
func (u *OnboardingDrafts) ResumeSingletonOnboardingPlan(
	ctx context.Context, sources OnboardingPlanSources, draftID model.MerchantOnboardingDraftID,
	owner model.ExternalMerchantID, consent model.MerchantOnboardingConsent, commandID uuid.UUID,
) (OnboardingPlanSelectionOutput, error) {
	if sources.Fence == nil || owner.IsZero() || consent.CommandID == uuid.Nil || consent.Actor.IsZero() ||
		consent.Tenant.IsZero() || consent.Context.IsZero() {
		return OnboardingPlanSelectionOutput{}, cerr.Conflict(model.ErrPointTermsConsentRequired)
	}

	return u.selectOnboardingPlans(ctx, sources, draftID, commandID, nil, owner,
		onboardingCommandActor{SubjectID: consent.Actor, Tenant: consent.Tenant, Context: consent.Context})
}

func (u *OnboardingDrafts) selectOnboardingPlans(
	ctx context.Context, sources OnboardingPlanSources, draftID model.MerchantOnboardingDraftID,
	commandID uuid.UUID, versions []model.FinancingPlanVersionID, owner model.ExternalMerchantID, auth onboardingCommandActor,
) (OnboardingPlanSelectionOutput, error) {
	const op = "merchantparticipationuc.OnboardingDrafts.selectOnboardingPlans"
	var out OnboardingPlanSelectionOutput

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
	}{draftID, owner, versions, auth.SubjectID, auth.Tenant, auth.Context}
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

	if sources.Fence != nil {
		if err := sources.Fence(ctx, tx); err != nil {
			return result, err
		}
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
	if !found || (view.Status != model.PendingReadinessAcceptancePointStatus && view.Status != model.ActiveAcceptancePointStatus) {
		return result, cerr.Conflict(model.ErrInvalidAcceptancePointTransition)
	}

	pointQ := sources.Points.Tx(tx)
	point, err := pointQ.GetByID(ctx, profile.ID, view.ID)
	if err != nil {
		return result, err
	}

	if (point.Status != model.PendingReadinessAcceptancePointStatus && point.Status != model.ActiveAcceptancePointStatus) || point.MerchantProfileID != profile.ID || point.SalesChannel.ValidateBinding(owner, facts.Draft.Channel) != nil {
		return result, cerr.Conflict(model.ErrPointTermsNotCovered)
	}

	candidates, err := pointPlanCandidates(ctx, tx, sources, point)
	if err != nil {
		return result, err
	}

	byVersion := make(map[model.FinancingPlanVersionID]onboardingPlanCandidate, len(candidates))
	for _, candidate := range candidates {
		if !onboardingCandidateAllowed(view, candidate.Option) {
			continue
		}

		result.Available = append(result.Available, candidate.Option)
		byVersion[candidate.Option.PlanVersionID] = candidate
	}

	grants := currentOnboardingGrants(view)
	byGrant := make(map[model.FinancingPlanVersionID]repo.OnboardingWizardEligibility, len(grants))
	for _, grant := range grants {
		byGrant[grant.PlanVersionID] = grant
	}

	// An active Point has an independent persistent link. Explicit selection
	// adds plans; it does not withdraw or supersede another accepted plan.
	explicitSelection := len(versions) != 0
	activeAddition := point.Status == model.ActiveAcceptancePointStatus
	if activeAddition && len(versions) == 0 {
		return result, nil
	}

	// Automatic progress retains an existing exact current selection. Historical
	// eligibility rows and superseded versions are not active choices.
	if len(versions) == 0 {
		if len(grants) > 0 {
			for _, grant := range grants {
				if _, available := byVersion[grant.PlanVersionID]; available {
					versions = append(versions, grant.PlanVersionID)
				}
			}
		} else if len(result.Available) == 1 {
			versions = []model.FinancingPlanVersionID{result.Available[0].PlanVersionID}
		} else {
			return result, nil
		}
	}

	for _, version := range versions {
		if _, eligible := byVersion[version]; !eligible {
			return result, cerr.Conflict(model.ErrPointTermsNotCovered)
		}
	}

	// Explicit correction may withdraw only the merchant's unsigned governed
	// selection. The same profile lock fences consent, administrator decisions
	// and activation; signed or administrator-owned grants are not silently revoked.
	for _, grant := range grants {
		if !explicitSelection || activeAddition || slices.Contains(versions, grant.PlanVersionID) {
			continue
		}

		if !mayWithdrawOnboardingGrant(view, grant) {
			return result, cerr.Conflict(model.ErrPointTermsNotCovered)
		}

		event := model.PointEligibilityEvent{
			Scope:  model.PointEligibilityScope{MerchantProfileID: profile.ID, AcceptancePointID: point.ID, PlanID: grant.PlanID, PlanVersionID: grant.PlanVersionID},
			Status: model.RevokedEligibilityStatus, Source: model.PointEligibilityMerchantWithdrawal, Revision: grant.Revision + 1,
			Actor: actor, CommandID: uuid.NewSHA1(commandID, []byte("withdraw/"+grant.PlanVersionID.String())), OccurredAt: u.clock.Now().UTC().Truncate(time.Microsecond),
		}
		if err := pointQ.RecordEligibility(ctx, event); err != nil {
			return result, err
		}
	}

	for _, version := range versions {
		candidate := byVersion[version]
		scope := model.PointEligibilityScope{MerchantProfileID: profile.ID, AcceptancePointID: point.ID, PlanID: candidate.Option.PlanID, PlanVersionID: version}
		previous, err := pointQ.LatestEligibility(ctx, scope)
		if err != nil && !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return result, err
		}

		if grant, exists := byGrant[version]; exists {
			if previous.Revision != grant.Revision || previous.Status != model.ApprovedEligibilityStatus {
				return result, cerr.Conflict(model.ErrPointTermsNotCovered)
			}

			result.Selected = append(result.Selected, previous)
			result.Evidence[version.String()] = candidate
			continue
		}

		if previous.Revision > 0 && (previous.Status != model.RevokedEligibilityStatus || previous.Source != model.PointEligibilityMerchantWithdrawal) {
			return result, cerr.Conflict(model.ErrPointTermsNotCovered)
		}

		event := model.PointEligibilityEvent{
			Scope: scope, Status: model.ApprovedEligibilityStatus, Source: model.PointEligibilityGovernedSelection, Revision: previous.Revision + 1,
			Actor: actor, CommandID: uuid.NewSHA1(commandID, []byte(version.String())), OccurredAt: u.clock.Now().UTC().Truncate(time.Microsecond),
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

	// Lock the catalog in the same canonical ID order as activation, then
	// read all current immutable versions while those locks are still held.
	ids := make([]model.FinancingPlanID, 0, len(plans))
	for _, plan := range plans {
		ids = append(ids, plan.ID)
	}
	locked, err := planQ.LockByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	if len(locked) != len(ids) {
		return nil, cerr.ResourceNotFound(model.ErrPointTermsNotCovered)
	}
	current, err := planQ.GetCurrentVersionsByPlanIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byPlan := make(map[model.FinancingPlanID]model.FinancingPlanVersion, len(current))
	for _, version := range current {
		byPlan[version.PlanID] = version
	}

	out := []onboardingPlanCandidate{}
	policies := sources.Policies.ForPointRead(tx)
	for _, plan := range locked {
		if plan.Status != model.ActiveFinancingPlanStatus || !plan.CatalogVisible || !plan.CatalogRequestable || !plan.CreditKind.IsEnabled() {
			continue
		}

		version, ok := byPlan[plan.ID]
		if !ok || version.PlanID != plan.ID || version.Version != plan.CurrentVersion {
			return nil, cerr.ResourceNotFound(model.ErrPointTermsNotCovered)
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

		terms, selection, err := policies.CurrentPointFinancialTerms(ctx, tx, point, plan.Code)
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
			Option: OnboardingPlanOption{
				PlanID: plan.ID, PlanVersionID: version.ID, Code: plan.Code, Name: plan.Name,
				InstallmentCount: version.InstallmentCount, InitialPaymentRequired: version.InitialPaymentRequired,
				CommissionRateBPS: terms.CommissionBPS, SettlementSchedule: slices.Clone(terms.SettlementSchedule), CanSelect: true,
				CreditKind: plan.CreditKind, Currency: limits.Currency, MaxPurchaseAmountMinor: limits.MaxPurchaseAmountMinor,
				MaxRepaymentTenureMonths: limits.MaxRepaymentTenureMonths,
			},
			Terms: terms, PolicyEvidence: evidence,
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

// An administrator's revocation of a stable plan is never implicitly restored
// by the merchant selecting a new version. Explicit current administrator
// approval is the authority to lift that restriction.
func onboardingCandidateAllowed(view OnboardingWizardPoint, candidate OnboardingPlanOption) bool {
	for _, grant := range view.Eligibility {
		if grant.PlanID == candidate.PlanID && grant.PlanVersionID == candidate.PlanVersionID && grant.Current &&
			grant.Status == model.ApprovedEligibilityStatus && grant.Source == model.PointEligibilityAdministrator {
			return true
		}
	}

	for _, grant := range view.Eligibility {
		if grant.PlanID == candidate.PlanID && grant.Status == model.RevokedEligibilityStatus && grant.Source != model.PointEligibilityMerchantWithdrawal {
			return false
		}
	}

	return true
}

func mayWithdrawOnboardingGrant(view OnboardingWizardPoint, grant repo.OnboardingWizardEligibility) bool {
	if !grant.Current || grant.Status != model.ApprovedEligibilityStatus || grant.Source != model.PointEligibilityGovernedSelection {
		return false
	}

	for _, annex := range view.Annexes {
		if annex.PlanVersionID != nil && *annex.PlanVersionID == grant.PlanVersionID && annex.ApprovalRevision == grant.Revision && (annex.Acknowledged || annex.Effective) {
			return false
		}
	}

	return true
}

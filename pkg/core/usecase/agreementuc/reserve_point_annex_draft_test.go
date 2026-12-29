package agreementuc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

func TestReservePointAnnexDraftFreezesApprovedScope(t *testing.T) {
	h := newHarness(t)
	tpl := h.activeTemplate(t, "v1_annex", model.AcceptancePointCommercialAnnexAgreementType, "<html>{{.Party.name}}</html>")
	auth := permission.AuthContext{
		SubjectID: h.admin, TenantID: model.TenantID(uuid.New()), ContextID: model.ContextID(uuid.New()),
		Permissions: []string{permission.AgreementsManageAny.Code},
	}
	ctx := permission.WithAuthContext(context.Background(), auth)
	id := model.MerchantProfileID{1}
	point := model.MerchantAcceptancePoint{
		ID: model.MerchantAcceptancePointID{2}, MerchantProfileID: id, Status: model.PendingReadinessAcceptancePointStatus,
	}
	scope := model.PointEligibilityScope{
		MerchantProfileID: id, AcceptancePointID: point.ID, PlanID: model.FinancingPlanID{3}, PlanVersionID: model.FinancingPlanVersionID{4},
	}
	input := ReservePointAnnexDraftInput{
		CommandID: uuid.New(), Scope: scope, ExpectedApproval: 1, MasterID: model.AgreementID{5}, TemplateCode: tpl.Code,
	}

	parties, err := (&masterFixtureSource{}).ResolveParties(ctx, GenerateInput{})
	require.NoError(t, err)
	party, err := json.Marshal(parties)
	require.NoError(t, err)
	h.agreements.agreements[input.MasterID] = model.Agreement{
		ID: input.MasterID, MerchantProfileID: &id, AgreementType: model.MerchantMasterAgreementType,
		PartyType: model.MerchantAgreementPartyType, Status: model.ActiveAgreementStatus, GoverningSince: &h.now, PartySnapshot: party,
	}

	profiles := mock.NewMerchantProfile(t)
	profileQ := mock.NewMerchantProfileTxQueryer(t)
	h.uc.merchantProfiles = profiles
	points := mock.NewMerchantAcceptancePoint(t)
	pointQ := mock.NewMerchantAcceptancePointTxQueryer(t)
	plans := mock.NewFinancingPlan(t)
	planQ := mock.NewFinancingPlanTxQueryer(t)
	policies := &pointAnnexPoliciesFixture{}
	sources := PointAnnexDraftSources{Points: points, Plans: plans, Policies: policies}
	bind := func(status model.EligibilityStatus, revision int64) {
		t.Helper()
		profiles.EXPECT().Tx(fakeTx{}).Return(profileQ).Once()
		profileQ.EXPECT().LockByID(ctx, id).Return(model.MerchantProfile{
			ID: id, ExternalMerchantID: fixtureExternalMerchant, Status: model.PendingReviewMerchantStatus,
		}, nil).Once()
		points.EXPECT().Tx(fakeTx{}).Return(pointQ).Once()
		pointQ.EXPECT().GetByID(ctx, id, point.ID).Return(point, nil).Once()
		pointQ.EXPECT().LatestEligibility(ctx, scope).Return(model.PointEligibilityEvent{Scope: scope, Status: status, Revision: revision}, nil).Once()
	}
	bind(model.ApprovedEligibilityStatus, 1)
	schedule, err := json.Marshal(model.FinancingSchedule{Installments: []model.FinancingScheduleEntry{
		{Sequence: 1, DueKind: model.AtPurchaseFinancingDue},
		{Sequence: 2, DueKind: model.MonthsAfterPurchaseFinancingDue, Months: 1},
	}})
	require.NoError(t, err)
	bindPlan := func() {
		plans.EXPECT().Tx(fakeTx{}).Return(planQ).Once()
		planQ.EXPECT().LockByID(ctx, scope.PlanID).Return(model.FinancingPlan{
			ID: scope.PlanID, Code: "test_plan", Status: model.ActiveFinancingPlanStatus, CurrentVersion: 1,
		}, nil).Once()
		planQ.EXPECT().GetVersion(ctx, scope.PlanID, scope.PlanVersionID).Return(model.FinancingPlanVersion{
			ID: scope.PlanVersionID, PlanID: scope.PlanID, Version: 1, InstallmentCount: 2, InitialPaymentRequired: true,
			ScheduleJSON: schedule, PublishedAt: &h.now,
		}, nil).Once()
	}
	bindPlan()
	policies.terms = model.PointFinancialTerms{
		PurchaseLimits:    model.PointPurchaseLimits{Currency: model.IRRCurrency, MaxPurchaseAmountMinor: 5_000_000_000, MaxRepaymentTenureMonths: 12, EnableInstallments: true, ProvisioningPolicy: model.AgreementPolicyRef{ID: "provisioning", Version: "1"}},
		AcceptancePointID: point.ID, Currency: model.IRRCurrency, CommissionBPS: 200,
		CommissionPolicy:   model.AgreementPolicyRef{ID: "point-commission", Version: "1"},
		SettlementPolicy:   model.AgreementPolicyRef{ID: "point-settlement", Version: "1"},
		SettlementSchedule: []model.AgreementSettlementTerm{{MonthOffset: 1, DayOfMonth: 5, ShareBPS: 10000}},
	}

	out, err := h.uc.ReservePointAnnexDraft(ctx, sources, input)
	require.NoError(t, err)
	require.False(t, out.ID.IsZero())
	draft := h.agreements.agreements[out.ID]
	require.Equal(t, model.DraftAgreementStatus, draft.Status)
	require.Equal(t, &point.ID, draft.AcceptancePointID)
	require.Equal(t, &input.MasterID, draft.MasterAgreementID)
	require.Nil(t, draft.GoverningSince)
	require.Empty(t, draft.DocumentStorageKey)
	require.Empty(t, h.renderer.calls)
	require.Contains(t, string(draft.TermsSnapshot), `"point_approval_revision":1`)
	var terms model.MerchantAgreementTerms
	require.NoError(t, json.Unmarshal(draft.TermsSnapshot, &terms))
	require.NoError(t, terms.Validate())
	require.Len(t, terms.Rows, 1)
	require.Equal(t, scope.PlanVersionID, terms.Rows[0].PlanVersionID)
	require.Equal(t, model.RateBPS(200), terms.Rows[0].CommissionAtIssueBPS)

	replay, err := h.uc.ReservePointAnnexDraft(ctx, sources, input)
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	require.Equal(t, out.ID, replay.ID)

	input.CommandID = uuid.New()
	bind(model.RevokedEligibilityStatus, 2)
	_, err = h.uc.ReservePointAnnexDraft(ctx, sources, input)
	requireCode(t, err, cerr.CodeConflict)

	input.CommandID = uuid.New()
	bind(model.ApprovedEligibilityStatus, 3)
	_, err = h.uc.ReservePointAnnexDraft(ctx, sources, input)
	requireCode(t, err, cerr.CodeConflict)
	require.Len(t, h.agreements.agreements, 2)
	require.Equal(t, 1, policies.calls)

	issue := IssuePointAnnexInput{CommandID: uuid.New(), DraftID: out.ID}
	bind(model.ApprovedEligibilityStatus, 1)
	bindPlan()
	bind(model.RevokedEligibilityStatus, 2)
	_, err = h.uc.IssuePointAnnex(ctx, sources, issue)
	requireCode(t, err, cerr.CodeConflict)
	require.Empty(t, h.agreements.agreements[out.ID].DocumentSHA256)
	require.Len(t, h.renderer.calls, 1, "the artifact stays unissued if approval changed during rendering")
	require.Contains(t, h.renderer.calls[0], input.MasterID.String())
	require.Contains(t, h.renderer.calls[0], point.ID.String())

	bind(model.ApprovedEligibilityStatus, 1)
	bindPlan()
	bind(model.ApprovedEligibilityStatus, 1)
	bindPlan()
	issued, err := h.uc.IssuePointAnnex(ctx, sources, issue)
	require.NoError(t, err)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, issued.Agreement.Status)
	require.NotEmpty(t, issued.Agreement.DocumentSHA256)
	require.Nil(t, issued.Agreement.GoverningSince)
	require.Nil(t, issued.Acceptance)
	require.Nil(t, issued.Decision)
	replayed, err := h.uc.IssuePointAnnex(ctx, sources, issue)
	require.NoError(t, err)
	require.True(t, replayed.Replayed)
	require.Equal(t, issued.Agreement.DocumentStorageKey, replayed.Agreement.DocumentStorageKey)
	require.Equal(t, issued.Agreement.DocumentSHA256, replayed.Agreement.DocumentSHA256)
	require.Len(t, h.renderer.calls, 1)
}

type pointAnnexPoliciesFixture struct {
	terms model.PointFinancialTerms
	calls int
}

func (p *pointAnnexPoliciesFixture) CurrentPointFinancialTerms(
	_ context.Context, _ repo.Tx, _ model.MerchantAcceptancePoint, _ string,
) (model.PointFinancialTerms, []policymanagementuc.EvidenceInput, error) {
	p.calls++
	return p.terms, nil, nil
}

func (p *pointAnnexPoliciesFixture) ForPointRead(repo.Tx) policymanagementuc.PointCommercialPolicies {
	return p
}

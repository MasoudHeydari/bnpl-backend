package merchantcommercialtermsuc

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/merchanttermsfixture"
)

func TestProposalRejectsUnsupportedTermsWithoutDefaults(t *testing.T) {
	t.Parallel()

	valid := testProposal()
	require.NoError(t, valid.validate())
	for _, tc := range []struct {
		name   string
		mutate func(*proposal)
	}{
		{"missing amount", func(p *proposal) { p.Terms.MaxAmountMinor = 0 }},
		{"amount outside storage range", func(p *proposal) { p.Terms.MaxAmountMinor = 1 << 63 }},
		{"missing tenure", func(p *proposal) { p.Terms.MaxTenureMonths = 0 }},
		{"tenure beyond product maximum", func(p *proposal) { p.Terms.MaxTenureMonths = 13 }},
		{"missing risk", func(p *proposal) { p.Terms.RiskTier = "" }},
		{"currency mismatch", func(p *proposal) { p.Terms.Currencies = []model.Currency{model.USDCurrency} }},
		{"currency duplication", func(p *proposal) { p.Terms.Currencies = []model.Currency{model.IRRCurrency, model.IRRCurrency} }},
		{"unsupported funding", func(p *proposal) { p.Terms.FundingModels = []model.FundingModel{model.BankDirectFundingModel} }},
		{"unsupported settlement", func(p *proposal) { p.Terms.SettlementModels = []model.SettlementModel{model.BankSettlementModel} }},
		{"missing signed agreement", func(p *proposal) { p.AgreementID = model.AgreementID{} }},
		{"missing plan version", func(p *proposal) { p.FinancingPlanVersionID = model.FinancingPlanVersionID{} }},
		{"invalid purchase channel", func(p *proposal) { p.Channel = "custom" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := valid
			tc.mutate(&p)
			require.True(t, cerr.IsCode(p.validate(), cerr.CodeInvalidArgument))
		})
	}
}

func TestCommercialTermsRequiresTrustedIdentityScopeAndExactGrant(t *testing.T) {
	t.Parallel()

	trusted := permission.AuthContext{
		SubjectID: model.SubjectID(uuid.New()), TenantID: model.TenantID(uuid.New()),
		ContextID:   model.ContextID(uuid.New()),
		Permissions: []string{permission.MerchantCommercialTermsProposeAny.Code},
	}
	ctx := permission.WithAuthContext(t.Context(), trusted)
	_, err := requireActor(ctx, trusted, permission.MerchantCommercialTermsProposeAny)
	require.NoError(t, err)

	forged := trusted
	forged.Permissions = append([]string{}, permission.MerchantCommercialTermsReviewAny.Code)
	_, err = requireActor(ctx, forged, permission.MerchantCommercialTermsReviewAny)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden))

	forged = trusted
	forged.ContextID = model.ContextID(uuid.New())
	_, err = requireActor(ctx, forged, permission.MerchantCommercialTermsProposeAny)
	require.True(t, cerr.IsCode(err, cerr.CodeUnauthorized))

	_, err = requireActor(t.Context(), trusted, permission.MerchantCommercialTermsProposeAny)
	require.True(t, cerr.IsCode(err, cerr.CodeUnauthorized))

	missingScope := trusted
	missingScope.TenantID = model.TenantID{}
	_, err = requireActor(permission.WithAuthContext(t.Context(), missingScope), missingScope, permission.MerchantCommercialTermsProposeAny)
	require.True(t, cerr.IsCode(err, cerr.CodeUnauthorized))
}

type proposalDecisions struct {
	repo.DecisionQueryer
	decision model.Decision
}

func (q proposalDecisions) GetByID(context.Context, model.DecisionID) (model.Decision, error) {
	return q.decision, nil
}

type proposalReasons struct {
	repo.ManagedPolicyReader
	reasons []model.DecisionReason
}

func (q proposalReasons) ListDecisionReasons(context.Context, model.DecisionID) ([]model.DecisionReason, error) {
	return q.reasons, nil
}

func TestReadProposalRequiresIndependentCheckerInOriginalScope(t *testing.T) {
	t.Parallel()

	pending := testProposal()
	identity := actor{
		Subject: model.SubjectID(uuid.New()), Tenant: model.TenantID(uuid.New()), Context: model.ContextID(uuid.New()),
	}
	actorID := identity.Subject.UUID()
	d := proposalDecisions{decision: model.Decision{
		ID: model.DecisionID(uuid.New()), TargetID: pending.MerchantProfileID.UUID(),
		TargetType: model.MerchantProfileDecisionTargetType, Type: model.PolicyGovernanceDecisionType,
		Outcome: model.ConditionalDecisionOutcome, ActorType: model.AdminDecisionActorType,
		ActorID: &actorID, PolicyID: ruleID, PolicyVersion: ruleVersion, ReasonCodes: []string{proposedReason},
	}}
	original := proposalEvidence{proposal: pending, actor: identity}
	raw, err := json.Marshal(original)
	require.NoError(t, err)
	e := proposalReasons{reasons: []model.DecisionReason{{
		DecisionID: d.decision.ID, Sequence: 1, Code: proposedReason, RuleCode: ruleID,
		RuleVersion: ruleVersion, Outcome: "passed", Evidence: raw,
	}}}
	request := reviewIntent{Actor: identity, ProfileID: pending.MerchantProfileID, ProposalID: d.decision.ID}
	_, err = readProposal(
		t.Context(),
		d,
		e,
		request,
		pending.MerchantProfileID,
	)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "same actor cannot review its own proposal")

	request.Actor.Subject = model.SubjectID(uuid.New())
	restored, err := readProposal(
		t.Context(),
		d,
		e,
		request,
		pending.MerchantProfileID,
	)
	require.NoError(t, err)
	require.Equal(t, original, restored)

	wrongScope := request
	wrongScope.Actor.Tenant = model.TenantID(uuid.New())
	_, err = readProposal(
		t.Context(),
		d,
		e,
		wrongScope,
		pending.MerchantProfileID,
	)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden))

	_, err = readProposal(
		t.Context(),
		d,
		e,
		request,
		model.MerchantProfileID(uuid.New()),
	)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
}

func TestSignedInitialPaymentPlanMatchesExactVersionChannelAndTenure(t *testing.T) {
	t.Parallel()

	p := testProposal()
	now := time.Date(
		2026,
		12,
		13,
		17,
		0,
		0,
		0,
		time.UTC,
	)
	plan := model.FinancingPlan{
		ID: model.FinancingPlanID(uuid.New()), Code: "pay_in_4_upfront", CreditKind: model.PayInInstallmentsCreditKind,
	}
	version := model.FinancingPlanVersion{
		ID: p.FinancingPlanVersionID, PlanID: plan.ID, Version: 1, InstallmentCount: 4, InitialPaymentRequired: true,
		ScheduleJSON: merchanttermsfixture.ScheduleJSON(plan.CreditKind, 4, true), PublishedAt: &now,
	}
	signed := merchanttermsfixture.Row(plan, version, p.Channel)
	agreement := model.Agreement{
		AgreementType: model.MerchantCooperationAgreementType,
		TermsSnapshot: merchanttermsfixture.TermsJSON(model.IRRCurrency, signed),
	}
	require.NoError(t, checkSignedPlan(
		agreement,
		p,
		signed,
		plan,
		version,
	))

	fits := p
	fits.Terms.MaxTenureMonths = 3
	require.NoError(t, checkSignedPlan(
		agreement,
		fits,
		signed,
		plan,
		version,
	))

	tooShort := p
	tooShort.Terms.MaxTenureMonths = 2
	require.True(t, cerr.IsCode(checkSignedPlan(
		agreement,
		tooShort,
		signed,
		plan,
		version,
	), cerr.CodeConflict))

	wrongVersion := version
	wrongVersion.ID = model.FinancingPlanVersionID(uuid.New())
	require.True(t, cerr.IsCode(checkSignedPlan(
		agreement,
		p,
		signed,
		plan,
		wrongVersion,
	), cerr.CodeConflict))
}

func testProposal() proposal {
	return proposal{
		MerchantProfileID: model.MerchantProfileID(uuid.New()),
		AgreementID:       model.AgreementID(uuid.New()), FinancingPlanVersionID: model.FinancingPlanVersionID(uuid.New()),
		Channel: model.OnlinePurchaseChannel,
		Terms: model.MerchantCommercialTerms{
			FundingModels:    []model.FundingModel{model.PlatformFundedFundingModel},
			SettlementModels: []model.SettlementModel{model.DirectSettlementModel},
			Currencies:       []model.Currency{model.IRRCurrency},
			RiskTier:         model.HighRiskTier,
			MaxAmountMinor:   10_000_000,
			Currency:         model.IRRCurrency,
			MaxTenureMonths:  4,
		},
	}
}

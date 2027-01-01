//go:build e2e && development

package e2e_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financingplanuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantcommercialtermsuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
)

func TestE2E_CommercialTermsForDeferredFinancingPlans(t *testing.T) {
	for _, tc := range []struct {
		code    string
		kind    model.CreditKind
		plan    uuid.UUID
		version uuid.UUID
		months  uint
	}{
		{"pay_in_3", model.PayInInstallmentsCreditKind, financingplanfixture.PayIn3PlanID, financingplanfixture.PayIn3VersionID, 3},
		{"pay_next_month", model.PayNextMonthCreditKind, financingplanfixture.PayNextMonthPlanID, financingplanfixture.PayNextMonthVersionID, 1},
	} {
		t.Run(tc.code, func(t *testing.T) {
			db := newMerchantFreeDevelopmentDatabase(t)
			app := newFakeProviderApp(t, true)
			ctx := t.Context()
			plan := model.FinancingPlanID(tc.plan)
			version := model.FinancingPlanVersionID(tc.version)
			merchant := onboardFakeProviderMerchant(t, app, plan)
			maker := localFakeProviderActor(permission.MerchantCommercialTermsProposeAny)
			checker := localFakeProviderActor(permission.MerchantCommercialTermsReviewAny)
			checker.TenantID, checker.ContextID = maker.TenantID, maker.ContextID
			planCodes := []string{tc.code}
			if tc.kind == model.PayInInstallmentsCreditKind {
				planCodes = append(planCodes, initialPaymentPlanCode)
			}

			installPolicy := func() model.ManagedPolicyAssignment {
				return makeFakeProviderPolicy(
					t,
					app,
					maker,
					checker,
					configured.FamilyCode,
					"merchant_profile",
					merchant.profile.String(),
					commercialCheckoutPolicyJSON(t, tc.kind, planCodes),
				)
			}
			originalPolicy := installPolicy()
			input := merchantcommercialtermsuc.ProposeInput{
				Auth: maker, CommandID: uuid.New(), MerchantProfileID: merchant.profile,
				AgreementID: merchant.agreement, FinancingPlanVersionID: version, Channel: model.OnlinePurchaseChannel,
				Terms: model.MerchantCommercialTerms{
					FundingModels:    []model.FundingModel{model.PlatformFundedFundingModel},
					SettlementModels: []model.SettlementModel{model.DirectSettlementModel},
					Currencies:       []model.Currency{model.IRRCurrency},
					RiskTier:         model.MediumRiskTier,
					MaxAmountMinor:   50_000_000,
					Currency:         model.IRRCurrency,
					MaxTenureMonths:  tc.months,
				},
				Reason: "Independent onboarding test for deferred financing",
			}
			commercial := app.UseCases.MerchantCommercialTerms
			_, err := commercial.Propose(permission.WithAuthContext(ctx, input.Auth), input)
			require.True(t, cerr.IsCode(err, cerr.CodeConflict), "signed approval cannot replace exact product eligibility: %v", err)

			operator := localFakeProviderActor()
			eligibility := merchanteligibilityuc.DecideFinancingInput{
				Auth: operator, CommandID: uuid.New(), MerchantProfileID: merchant.profile,
				FinancingPlanID: plan, VersionID: version, Action: merchanteligibilityuc.ApproveAction,
			}
			_, err = app.UseCases.MerchantEligibility.DecideFinancing(ctx, eligibility)
			require.NoError(t, err)

			review := merchantcommercialtermsuc.ReviewInput{
				Auth: checker, MerchantProfileID: merchant.profile, Approve: true, Reason: "Verify approved deferred plan and terms",
			}
			pending, err := commercial.Propose(permission.WithAuthContext(ctx, input.Auth), input)
			require.NoError(t, err)
			_, err = app.UseCases.PolicyManagement.Expire(ctx, originalPolicy.ID, policymanagementuc.ExpireInput{
				CommandID: uuid.New(), ValidUntil: app.Infrastructure.Clock.Now(), Reason: "Replace policy without changing authorized terms",
			}, checker.SubjectID.UUID())
			require.NoError(t, err)
			newPolicy := installPolicy()
			require.NotEqual(t, originalPolicy.ID, newPolicy.ID)
			stale := review
			stale.CommandID, stale.ProposalID = uuid.New(), pending.ProposalID
			_, err = commercial.Review(permission.WithAuthContext(ctx, stale.Auth), stale)
			require.True(t, cerr.IsCode(err, cerr.CodeConflict), "a new effective policy invalidates the proposal: %v", err)

			if tc.kind == model.PayInInstallmentsCreditKind {
				checkRevokedCommercialEligibility(
					t,
					ctx,
					app,
					merchant,
					input,
					review,
					operator,
				)
			} else {
				input.AgreementID = checkReplacedCommercialAgreement(
					t,
					ctx,
					app,
					merchant,
					input,
					review,
					plan,
				)
			}

			input.CommandID = uuid.New()
			first, err := commercial.Propose(permission.WithAuthContext(ctx, input.Auth), input)
			require.NoError(t, err)
			require.Equal(t, "pending", first.Status)
			replayed, err := commercial.Propose(permission.WithAuthContext(ctx, input.Auth), input)
			require.NoError(t, err)
			require.True(t, replayed.Replayed)
			require.Equal(t, first.DecisionID, replayed.DecisionID)
			input.CommandID = uuid.New()
			second, err := commercial.Propose(permission.WithAuthContext(ctx, input.Auth), input)
			require.NoError(t, err)
			require.NotEqual(t, first.ProposalID, second.ProposalID)

			approved := raceInitialCommercialReviews(
				t,
				ctx,
				commercial,
				review,
				first.ProposalID,
				second.ProposalID,
			)
			require.NotEqual(t, approved.DecisionID, approved.ProposalID)
			var approvalID model.DecisionID
			var months uint
			var eligibleCount int
			err = db.QueryRow(ctx, `SELECT commercial_terms_approval_id, max_tenure_months,
				(SELECT count(*) FROM bnpl.merchant_financing_eligibilities WHERE merchant_profile_id=$1 AND status='approved')
				FROM bnpl.merchant_profiles WHERE id=$1`, merchant.profile).Scan(&approvalID, &months, &eligibleCount)
			require.NoError(t, err)
			require.Equal(t, approved.DecisionID, approvalID)
			require.Equal(t, tc.months, months)
			require.Equal(t, 2, eligibleCount, "initial terms neither grant nor discard product eligibility")
		})
	}
}

func raceInitialCommercialReviews(
	t *testing.T,
	ctx context.Context,
	commercial *merchantcommercialtermsuc.UseCase,
	review merchantcommercialtermsuc.ReviewInput,
	first model.DecisionID,
	second model.DecisionID,
) merchantcommercialtermsuc.Output {
	t.Helper()

	type result struct {
		input merchantcommercialtermsuc.ReviewInput
		out   merchantcommercialtermsuc.Output
		err   error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	var reviewers sync.WaitGroup
	for _, proposal := range []model.DecisionID{first, second} {
		reviewers.Go(func() {
			input := review
			input.CommandID, input.ProposalID = uuid.New(), proposal
			<-start
			out, err := commercial.Review(permission.WithAuthContext(ctx, input.Auth), input)
			results <- result{input: input, out: out, err: err}
		})
	}

	close(start)
	reviewers.Wait()
	close(results)

	var winner result
	var approvals, conflicts int
	for result := range results {
		if result.err == nil {
			approvals++
			winner = result
		} else {
			require.True(t, cerr.IsCode(result.err, cerr.CodeConflict), "%v", result.err)
			conflicts++
		}
	}

	require.Equal(t, 1, approvals)
	require.Equal(t, 1, conflicts)
	require.Equal(t, "approved", winner.out.Status)
	replay, err := commercial.Review(permission.WithAuthContext(ctx, winner.input.Auth), winner.input)
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	require.Equal(t, winner.out.DecisionID, replay.DecisionID)

	return winner.out
}

func commercialCheckoutPolicyJSON(t *testing.T, kind model.CreditKind, codes []string) string {
	t.Helper()

	data, err := json.Marshal(configured.Configuration{
		CreditKind: kind, FinancingPlanCodes: codes, DecisionTTLSeconds: 1800, InitialPaymentWindowSeconds: 600,
		MaxFinancedAmountMinor: 90_000_000, GracePeriodDays: 3, ReminderLeadDays: 3,
	})
	require.NoError(t, err)

	return string(data)
}

func checkRevokedCommercialEligibility(
	t *testing.T,
	ctx context.Context,
	app *bootstrap.App,
	merchant fakeProviderMerchant,
	input merchantcommercialtermsuc.ProposeInput,
	review merchantcommercialtermsuc.ReviewInput,
	operator permission.AuthContext,
) {
	t.Helper()

	plan := model.FinancingPlanID(financingplanfixture.PayIn4UpfrontPlanID)
	version := model.FinancingPlanVersionID(financingplanfixture.PayIn4UpfrontVersionID)
	input.CommandID, input.FinancingPlanVersionID = uuid.New(), version
	pending, err := app.UseCases.MerchantCommercialTerms.Propose(permission.WithAuthContext(ctx, input.Auth), input)
	require.NoError(t, err, "four installments due at months 0–3 fit the three-month commercial tenure")

	decision := merchanteligibilityuc.DecideFinancingInput{
		Auth: operator, CommandID: uuid.New(), MerchantProfileID: merchant.profile,
		FinancingPlanID: plan, VersionID: version, Action: merchanteligibilityuc.RevokeAction,
	}
	_, err = app.UseCases.MerchantEligibility.DecideFinancing(ctx, decision)
	require.NoError(t, err)
	review.CommandID, review.ProposalID = uuid.New(), pending.ProposalID
	_, err = app.UseCases.MerchantCommercialTerms.Review(permission.WithAuthContext(ctx, review.Auth), review)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "revocation must stop approval: %v", err)

	merchantCtx := permission.WithMerchantWorkspace(ctx, permission.MerchantWorkspace{MerchantID: merchant.merchant, Scope: merchant.scope})
	_, err = app.UseCases.MerchantEligibility.RequestFinancing(merchantCtx, merchanteligibilityuc.RequestFinancingInput{
		Auth: merchant.manager, CommandID: uuid.New(), PlanCode: initialPaymentPlanCode, VersionID: version,
	})
	require.NoError(t, err)
	decision.Action, decision.CommandID = merchanteligibilityuc.ApproveAction, uuid.New()
	_, err = app.UseCases.MerchantEligibility.DecideFinancing(ctx, decision)
	require.NoError(t, err)

	input.CommandID = uuid.New()
	stale, err := app.UseCases.MerchantCommercialTerms.Propose(permission.WithAuthContext(ctx, input.Auth), input)
	require.NoError(t, err)
	plans := app.UseCases.FinancingPlan
	newVersion, err := plans.CreateVersion(ctx, financingplanuc.CreateVersionInput{
		CommandID: uuid.New(), PlanID: plan, InstallmentCount: 4, InitialPaymentRequired: true, Actor: operator.SubjectID,
	})
	require.NoError(t, err)
	_, err = plans.PublishVersion(ctx, financingplanuc.PublishVersionInput{
		CommandID: uuid.New(), PlanID: plan, VersionID: newVersion.ID, Actor: operator.SubjectID,
	})
	require.NoError(t, err)
	active, err := plans.ActivatePlan(ctx, financingplanuc.ActivatePlanInput{
		CommandID: uuid.New(), PlanID: plan, VersionID: newVersion.ID, Actor: operator.SubjectID,
	})
	require.NoError(t, err)
	require.Equal(t, newVersion.Version, active.CurrentVersion)
	review.CommandID, review.ProposalID = uuid.New(), stale.ProposalID
	_, err = app.UseCases.MerchantCommercialTerms.Review(permission.WithAuthContext(ctx, review.Auth), review)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "superseded plan version must stop approval: %v", err)
}

func checkReplacedCommercialAgreement(
	t *testing.T,
	ctx context.Context,
	app *bootstrap.App,
	merchant fakeProviderMerchant,
	input merchantcommercialtermsuc.ProposeInput,
	review merchantcommercialtermsuc.ReviewInput,
	plan model.FinancingPlanID,
) model.AgreementID {
	t.Helper()

	input.CommandID = uuid.New()
	pending, err := app.UseCases.MerchantCommercialTerms.Propose(permission.WithAuthContext(ctx, input.Auth), input)
	require.NoError(t, err)
	merchantCtx := permission.WithMerchantWorkspace(ctx, permission.MerchantWorkspace{MerchantID: merchant.merchant, Scope: merchant.scope})
	successor := signFakeProviderAgreement(
		t,
		app,
		merchantCtx,
		fakeAgreementParties{
			merchant: merchant.merchant, profile: merchant.profile, predecessor: &merchant.agreement,
			signer: localFakeProviderActor(permission.AgreementsAcceptMerchant), maker: localFakeProviderActor(permission.SigningAuthoritiesManageAny),
			validator: localFakeProviderActor(permission.SigningAuthoritiesReviewAny), reviewer: localFakeProviderActor(permission.SigningAuthoritiesReviewAny),
		},
		[]model.PurchaseChannel{model.OnlinePurchaseChannel, model.PaymentLinkPurchaseChannel},
		model.FinancingPlanID(financingplanfixture.PayIn4UpfrontPlanID),
		plan,
	)
	require.NotEqual(t, merchant.agreement, successor)
	review.CommandID, review.ProposalID = uuid.New(), pending.ProposalID
	_, err = app.UseCases.MerchantCommercialTerms.Review(permission.WithAuthContext(ctx, review.Auth), review)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "replacement of signed agreement must stop approval: %v", err)

	return successor
}

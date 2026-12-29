package checkoutsessionuc

import (
	"testing"

	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/mock/checkoutsessionucmock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	"github.com/stretchr/testify/require"
)

type publishedBuyerSessionTestRepo struct {
	repo.CheckoutSession
	*checkoutsessionucmock.PublishedPointBuyerSessionReader
}

func TestPublishedPointCommitmentRequiresCurrentSelectedPlan(t *testing.T) {
	for _, tc := range []struct {
		name        string
		unavailable bool
		outcome     model.DecisionOutcome
		expected    bool
	}{
		{"current selected plan", false, model.ApprovedDecisionOutcome, true},
		{"expired commercial terms", true, model.ApprovedDecisionOutcome, false},
		{"current credit denied", false, model.DeniedDecisionOutcome, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.expectPool(2, 0)
			session := h.session()
			subject := model.ExternalSubjectID{9}
			selected := model.PointActivationPlanSelection{PlanID: model.FinancingPlanID{1}, PlanVersionID: model.FinancingPlanVersionID{2}}
			sibling := model.PointActivationPlanSelection{PlanID: model.FinancingPlanID{3}, PlanVersionID: model.FinancingPlanVersionID{4}}
			plans := []repo.PointBuyerPlan{
				{PointActivationPlanSelection: selected, CreditKind: model.PayInInstallmentsCreditKind, Name: "selected"},
				{PointActivationPlanSelection: sibling, CreditKind: model.PayInInstallmentsCreditKind, Name: "sibling"},
			}
			r := checkoutsessionucmock.NewPublishedPointBuyerSessionReader(t)
			h.uc.checkoutSession = publishedBuyerSessionTestRepo{CheckoutSession: h.uc.checkoutSession, PublishedPointBuyerSessionReader: r}
			r.EXPECT().ReadPublishedPointBuyerSession(h.ctx, h.conn, repo.PublishedPointBuyerSessionQuery{SessionToken: h.publicToken, Subject: subject, At: h.now.UTC()}).Return(repo.PublishedPointBuyerSession{Session: session, SelectedPlan: selected, Plans: plans, SourceUsable: true, SelectedPlanUsable: true}, nil).Once()
			h.expectProjectApprovedOffer(session)
			resolver := mock.NewCustomerSubjectResolver(t)
			person := "1234509876"
			resolver.EXPECT().ResolveBySubject(h.ctx, extcustomer.ResolveBySubjectInput{SubjectID: subject}).Return(extcustomer.ResolveBySubjectOutput{ExternalCustomerID: h.profileID, Status: extcustomer.ActiveStatus, NationalCode: &person}, nil).Once()
			h.uc.customerSubjectResolver = resolver
			h.decisions.pointOptions = func(inputs []decisionuc.PointEvaluationInput) ([]decisionuc.PointCheckoutOptionAssessment, error) {
				require.Len(t, inputs, 2)
				require.Equal(t, selected, inputs[0].Selection)
				require.Equal(t, sibling, inputs[1].Selection)
				return []decisionuc.PointCheckoutOptionAssessment{
					{Plan: selected, TermsUnavailable: tc.unavailable, Evaluation: decisionuc.PointEvaluation{Financing: checkout.FinancingResult{Outcome: tc.outcome}}},
					{Plan: sibling, Evaluation: decisionuc.PointEvaluation{Financing: checkout.FinancingResult{Outcome: model.ApprovedDecisionOutcome}}},
				}, nil
			}
			sources := PointCommitmentSources{
				Preparation:            contractuc.PointContractPreparationSources{Review: contractuc.PointContractReviewSources{Agreements: new(agreementuc.UseCase)}},
				RequireNewConfirmation: func() error { return nil },
			}
			out, err := h.uc.GetPublishedPointCheckoutSession(h.ctx, sources, PublishedPointCheckoutSessionInput{Token: h.publicToken, Subject: subject})
			require.NoError(t, err)
			require.NotNil(t, out.Offer)
			require.Equal(t, ApprovedOfferOutcome, out.Offer.Outcome)
			require.Equal(t, selected, out.PointPlan)
			require.Equal(t, tc.expected, out.NewCommitmentAllowed, "historical offer must not authorize currently unavailable selected plan")
			require.Len(t, out.CreditOptions, 2)
			require.Equal(t, tc.expected, out.CreditOptions[0].Available)
			require.True(t, out.CreditOptions[1].PurchaseAllowed, "healthy sibling remains selectable")
			require.Empty(t, h.decisions.calls)
			require.Empty(t, h.contracts.calls)
		})
	}
}

package merchantpaymentlinkuc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestIssuePointLinkFailsClosedWithoutScopeOrLiveCheckout(t *testing.T) {
	actor := permission.AuthContext{
		SubjectID: model.SubjectID{1}, TenantID: model.TenantID{2}, ContextID: model.ContextID{3},
	}
	ctx := permission.WithMerchantWorkspace(t.Context(), permission.MerchantWorkspace{
		MerchantID: model.ExternalMerchantID{4}, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})
	input := IssuePointLinkInput{
		Auth: actor, PointID: model.MerchantAcceptancePointID{5}, ExpectedActivationRevision: 1, IdempotencyKey: "new-publication",
		Selection: model.PointActivationPlanSelection{PlanID: model.FinancingPlanID{1}, PlanVersionID: model.FinancingPlanVersionID{1}},
	}
	uc := &UseCase{}
	out, err := uc.IssuePointLink(ctx, PointLinkIssuanceSources{}, input)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	require.Empty(t, out)

	input.Auth.Permissions = []string{permission.MerchantPaymentLinksManageMerchant.Code}
	out, err = uc.IssuePointLink(t.Context(), PointLinkIssuanceSources{}, input)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	require.Empty(t, out)

	out, err = uc.IssuePointLink(ctx, PointLinkIssuanceSources{}, input)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
	require.Empty(t, out, "not even a token can be returned before checkout is wired")
}

func TestPointPublicationFingerprintBindsExactActivation(t *testing.T) {
	scope := model.MerchantPointPaymentLinkScope{
		MerchantProfileID: model.MerchantProfileID{1}, ExternalMerchantID: model.ExternalMerchantID{2},
		AcceptancePointID: model.MerchantAcceptancePointID{3},
	}
	selection := model.PointActivationPlanSelection{PlanID: model.FinancingPlanID{1}, PlanVersionID: model.FinancingPlanVersionID{2}}
	old := pointPublicationFingerprint(scope, 2, selection)
	require.Equal(t, old, pointPublicationFingerprint(scope, 2, selection))
	require.NotEqual(t, old, pointPublicationFingerprint(scope, 5, selection))
	require.Contains(t, old, "|public-point|")

	changedPlan := selection
	changedPlan.PlanID = model.FinancingPlanID{3}
	require.NotEqual(t, old, pointPublicationFingerprint(scope, 2, changedPlan))
	changedVersion := selection
	changedVersion.PlanVersionID = model.FinancingPlanVersionID{4}
	require.NotEqual(t, old, pointPublicationFingerprint(scope, 2, changedVersion))

	scope.AcceptancePointID = model.MerchantAcceptancePointID{4}
	require.NotEqual(t, old, pointPublicationFingerprint(scope, 2, selection))
}

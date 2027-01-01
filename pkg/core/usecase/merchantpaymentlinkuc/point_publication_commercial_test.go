package merchantpaymentlinkuc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestEvaluatePointPublicationCommercialRequiresOwnWideParticipationRead(t *testing.T) {
	t.Parallel()
	uc := &UseCase{}
	auth := permission.AuthContext{
		SubjectID: model.SubjectID{1}, TenantID: model.TenantID{2}, ContextID: model.ContextID{3},
		Permissions: []string{permission.MerchantParticipationsReadMerchant.Code},
	}
	owner := model.ExternalMerchantID{4}
	point := model.MerchantAcceptancePointID{5}
	selection := model.PointActivationPlanSelection{PlanID: model.FinancingPlanID{6}, PlanVersionID: model.FinancingPlanVersionID{7}}
	wide := permission.WithMerchantWorkspace(t.Context(), permission.MerchantWorkspace{
		MerchantID: owner, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})
	limited := permission.WithMerchantWorkspace(t.Context(), permission.MerchantWorkspace{
		MerchantID: owner, Scope: model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets},
	})
	unauthenticated := auth
	unauthenticated.SubjectID = model.SubjectID{}
	_, err := uc.EvaluatePointPublicationCommercial(wide, unauthenticated, point, 1, []model.PointActivationPlanSelection{selection})
	require.True(t, cerr.IsCode(err, cerr.CodeUnauthorized), "%v", err)
	_, err = uc.EvaluatePointPublicationCommercial(limited, auth, point, 1, []model.PointActivationPlanSelection{selection})
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	_, err = uc.EvaluatePointPublicationCommercial(t.Context(), auth, point, 1, []model.PointActivationPlanSelection{selection})
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	managerOnly := auth
	managerOnly.Permissions = []string{permission.MerchantPaymentLinksManageMerchant.Code}
	_, err = uc.EvaluatePointPublicationCommercial(wide, managerOnly, point, 1, []model.PointActivationPlanSelection{selection})
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	_, err = uc.EvaluatePointPublicationCommercial(wide, auth, point, 0, []model.PointActivationPlanSelection{selection})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "%v", err)
	_, err = uc.EvaluatePointPublicationCommercial(wide, auth, point, 1, []model.PointActivationPlanSelection{selection})
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "read authority does not invent provider readiness: %v", err)
}

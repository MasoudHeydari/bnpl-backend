package merchantparticipationuc

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestAutoActivatePointRequiresAuthorizedMerchantBeforeAnyIO(t *testing.T) {
	actor := permission.AuthContext{
		SubjectID: model.SubjectID{1},
		TenantID:  model.TenantID{2},
		ContextID: model.ContextID{3},
	}
	workspace := permission.MerchantWorkspace{
		MerchantID: model.ExternalMerchantID{4},
		Scope:      model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	}
	ctx := permission.WithMerchantWorkspace(t.Context(), workspace)
	in := AutoActivatePointInput{
		CommandID: uuid.New(), PointID: model.MerchantAcceptancePointID{5}, Auth: actor,
	}
	u := &OnboardingDrafts{}
	_, err := u.AutoActivatePoint(ctx, AutoActivatePointSources{}, in)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)

	in.Auth.Permissions = []string{permission.MerchantParticipationsSubmitMerchant.Code}
	_, err = u.AutoActivatePoint(t.Context(), AutoActivatePointSources{}, in)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)

	in.ExpectedRevision = -1
	_, err = u.AutoActivatePoint(ctx, AutoActivatePointSources{}, in)
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "%v", err)

	in.ExpectedRevision = 0
	_, err = u.AutoActivatePoint(ctx, AutoActivatePointSources{}, in)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
}

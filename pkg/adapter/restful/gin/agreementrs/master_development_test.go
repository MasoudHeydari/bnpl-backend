package agreementrs

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

type testDevelopmentDrafts struct{ repo.MerchantOnboardingDraft }

func TestMasterRoutesOnlyInDevelopment(t *testing.T) {
	engine := gin.New()
	RegisterDevelopmentMaster(
		engine.Group("/api/v1"), &agreementuc.UseCase{}, &agreementuc.MerchantAccess{}, testDevelopmentDrafts{},
	)

	if !buildprofile.IsDevelopment() {
		require.Empty(t, engine.Routes())
		return
	}

	paths := make([]string, 0, len(engine.Routes()))
	for _, route := range engine.Routes() {
		paths = append(paths, route.Method+" "+route.Path)
	}

	require.ElementsMatch(t, []string{
		"POST /api/v1/admin/agreements/merchant-master/issue",
		"POST /api/v1/admin/agreements/merchant-master/:id/activate",
		"GET /api/v1/merchant/master-agreements",
		"POST /api/v1/merchant/master-agreements/:id/accept",
	}, paths)
}

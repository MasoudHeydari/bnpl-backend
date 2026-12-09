package merchantpaymentlinkrs

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestMerchantIssuanceDecodersKeepWorkspaceScope(t *testing.T) {
	t.Parallel()

	const outlet = "cf528e84-d9c2-4fbe-b8db-15ca0374fd87"
	const presence = "fed4e40e-7ac0-4e15-99f8-4e154db49af6"
	const link = "21208b04-6870-437d-a0ac-a9e75f9efed9"
	workspace := permission.MerchantWorkspace{
		MerchantID: model.ExternalMerchantID(uuid.New()),
		Scope: model.MerchantOutletScope{
			Kind:      model.SelectedMerchantOutlets,
			OutletIDs: []model.ExternalOutletID{model.ExternalOutletID(uuid.MustParse(outlet))},
		},
	}

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
		`{"external_outlet_id":"`+outlet+`","external_presence_id":"`+presence+`"}`,
	))
	c.Request = c.Request.WithContext(permission.WithMerchantWorkspace(c.Request.Context(), workspace))
	c.Request.Header.Set("Idempotency-Key", "request")
	create, ok := toCreateInput(c)
	require.True(t, ok)
	require.Equal(t, workspace.MerchantID, create.ExternalMerchantID)
	require.Equal(t, workspace.Scope, create.OutletScope)

	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"grace_period_seconds":0}`))
	c.Request = c.Request.WithContext(permission.WithMerchantWorkspace(c.Request.Context(), workspace))
	c.Request.Header.Set("Idempotency-Key", "request")
	c.Params = gin.Params{{Key: "id", Value: link}}
	rotate, ok := toRotateInput(c)
	require.True(t, ok)
	require.Equal(t, workspace.MerchantID, rotate.ExternalMerchantID)
	require.Equal(t, workspace.Scope, rotate.OutletScope)
	require.NotNil(t, rotate.GracePeriod)
	require.Zero(t, *rotate.GracePeriod)
}

func TestMerchantRotationGraceConversionBound(t *testing.T) {
	t.Parallel()

	requested := maxGraceSeconds + 1
	_, ok := gracePeriod(rotateRequest{GracePeriodSeconds: &requested})
	require.False(t, ok)
}

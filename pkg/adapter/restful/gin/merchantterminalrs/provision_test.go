package merchantterminalrs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

const provisionTestRoute = "/api/v1/merchant/outlets/:external_outlet_id/terminal"

// In the rejected cases no business use case is wired. Any request that
// reaches provisioning instead of being rejected at the REST boundary fails.
func TestProvisionRejectsMissingOrInvalidChannelAtRouteBoundary(t *testing.T) {
	engine := gin.New()
	engine.POST(provisionTestRoute, (&resource{}).Provision)

	tests := []struct {
		name   string
		body   string
		status int
		code   cerr.Code
	}{
		{"missing", `{}`, http.StatusUnprocessableEntity, cerr.CodeValidationFailed},
		{"null", `{"purchase_channel":null}`, http.StatusUnprocessableEntity, cerr.CodeValidationFailed},
		{"empty channel", `{"purchase_channel":""}`, http.StatusUnprocessableEntity, cerr.CodeValidationFailed},
		{"legacy payment link", `{"purchase_channel":"payment_link"}`, http.StatusUnprocessableEntity, cerr.CodeValidationFailed},
		{"unknown channel", `{"purchase_channel":"mobile"}`, http.StatusUnprocessableEntity, cerr.CodeValidationFailed},
		{"uppercase", `{"purchase_channel":"POS"}`, http.StatusUnprocessableEntity, cerr.CodeValidationFailed},
		{"surrounding spaces", `{"purchase_channel":" pos "}`, http.StatusUnprocessableEntity, cerr.CodeValidationFailed},
		{"empty body", "", http.StatusBadRequest, cerr.CodeInvalidArgument},
		{"malformed", `{"purchase_channel":`, http.StatusBadRequest, cerr.CodeInvalidArgument},
		{"wrong type", `{"purchase_channel":5}`, http.StatusBadRequest, cerr.CodeInvalidArgument},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, provisionRouteRequest(tc.body))

			require.Equal(t, tc.status, response.Code)
			require.Empty(t, response.Header().Get("Cache-Control"))
			var payload serdser.ErrorResponse
			err := json.Unmarshal(response.Body.Bytes(), &payload)
			require.NoError(t, err)
			require.Equal(t, string(tc.code), payload.Code)
			require.NotContains(t, response.Body.String(), "api_key")
		})
	}
}

func TestProvisionRouteBindingPreservesExplicitChannelAndWorkspace(t *testing.T) {
	engine := gin.New()
	var captured model.PurchaseChannel
	engine.POST(provisionTestRoute, func(c *gin.Context) {
		input, ok := toProvisionInput(c)
		require.True(t, ok)
		require.Equal(t, testMerchantID, input.ExternalMerchantID)
		require.Equal(t, testOutletID, input.ExternalOutletID)
		require.Equal(t, "provision-test-key", input.IdempotencyKey)
		captured = input.Channel
		c.Status(http.StatusNoContent)
	})
	for _, channel := range []model.PurchaseChannel{model.OnlinePurchaseChannel, model.POSPurchaseChannel} {
		t.Run(string(channel), func(t *testing.T) {
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, provisionRouteRequest(`{"purchase_channel":"`+string(channel)+`"}`))
			require.Equal(t, http.StatusNoContent, response.Code)
			require.Equal(t, channel, captured)
		})
	}
}

func provisionRouteRequest(body string) *http.Request {
	target := "/api/v1/merchant/outlets/" + testOutletID.String() + "/terminal"
	request := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(header.IdempotencyKey, "provision-test-key")
	ctx := permission.WithAuthContext(request.Context(), testAuthContext())
	ctx = permission.WithMerchantWorkspace(ctx, permission.MerchantWorkspace{
		MerchantID: testMerchantID,
		Scope:      model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})

	return request.WithContext(ctx)
}

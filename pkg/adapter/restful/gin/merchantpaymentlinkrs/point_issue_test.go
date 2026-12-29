package merchantpaymentlinkrs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

func TestMerchantPointLinkCreateAndReplay(t *testing.T) {
	t.Parallel()
	const body = `{"point_id":"01000000-0000-0000-0000-000000000000","expected_activation_revision":2,"plan_id":"10000000-0000-0000-0000-000000000001","plan_version_id":"10000000-0000-0000-0000-000000000002","external_merchant_id":"request cannot override workspace"}`
	ctx, workspace, auth := pointIssueRequestContext(t)
	now := time.Unix(1000, 0).UTC()
	point := model.MerchantAcceptancePointID{1}
	calls := 0
	issuer := func(callCtx context.Context, input merchantpaymentlinkuc.IssuePointLinkInput) (merchantpaymentlinkuc.IssuePointLinkOutput, error) {
		calls++
		scoped, ok := permission.MerchantWorkspaceFromContext(callCtx)
		require.True(t, ok)
		require.Equal(t, workspace, scoped)
		require.Equal(t, auth, input.Auth)
		require.Equal(t, point, input.PointID)
		require.EqualValues(t, 2, input.ExpectedActivationRevision)
		require.Equal(t, "same-command", input.IdempotencyKey)
		require.Equal(t, "10000000-0000-0000-0000-000000000001", input.Selection.PlanID.String())
		require.Equal(t, "10000000-0000-0000-0000-000000000002", input.Selection.PlanVersionID.String())
		return merchantpaymentlinkuc.IssuePointLinkOutput{
			Publication: model.PublishedMerchantPointPaymentLink{
				Scope: model.MerchantPointPaymentLinkScope{ExternalMerchantID: scoped.MerchantID, AcceptancePointID: point},
				Link: model.MerchantPointPaymentLink{
					ID: model.MerchantPaymentLinkID{1}, RootLinkID: model.MerchantPaymentLinkID{1},
					Version: 1, Status: model.ActiveMerchantPaymentLinkStatus,
				},
				ActivationRevision: 2, ValidFrom: now, Plan: input.Selection,
			},
			PublicToken: "test-point-token", TokenReplayableUntil: now.Add(time.Hour), Replayed: calls > 1,
		}, nil
	}

	rs := &resource{issuePointLink: issuer}
	for _, status := range []int{http.StatusCreated, http.StatusOK} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/merchant/payment/links", strings.NewReader(body)).WithContext(ctx)
		c.Request.Header.Set("Idempotency-Key", "same-command")
		rs.Create(c)
		require.Equal(t, status, w.Code, w.Body.String())
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))

		var result struct{ Data map[string]any }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(t, point.String(), result.Data["point_id"])
		require.Equal(t, "10000000-0000-0000-0000-000000000001", result.Data["plan_id"])
		require.Equal(t, "10000000-0000-0000-0000-000000000002", result.Data["plan_version_id"])
		require.Equal(t, float64(2), result.Data["activation_revision"])
		require.Equal(t, workspace.MerchantID.String(), result.Data["external_merchant_id"])
		require.Equal(t, "test-point-token", result.Data["public_token"])
		require.Equal(t, status == http.StatusOK, result.Data["replayed"])
		require.NotContains(t, result.Data, "external_outlet_id")
		require.Equal(t, false, result.Data["preview_only"], "published type is independent of financial readiness")
	}

	require.Equal(t, 2, calls)
}

func TestMerchantPointLinkRejectsAmbiguousAndUnauthorizedInputs(t *testing.T) {
	const point = "01000000-0000-0000-0000-000000000000"
	const outlet = "02000000-0000-0000-0000-000000000000"
	const validBody = `{"point_id":"` + point + `","expected_activation_revision":1,"plan_id":"10000000-0000-0000-0000-000000000001","plan_version_id":"10000000-0000-0000-0000-000000000002"}`
	authorized, workspace, auth := pointIssueRequestContext(t)
	limited := workspace
	limited.Scope.Kind = model.SelectedMerchantOutlets
	limitedContext := permission.WithMerchantWorkspace(authorized, limited)
	noGrant := auth
	noGrant.Permissions = nil
	withoutGrant := permission.WithAuthContext(authorized, noGrant)

	for _, tt := range []struct {
		name         string
		body         string
		ctx          context.Context
		key          string
		duplicateKey bool
		available    bool
		want         int
	}{
		{name: "both bindings", ctx: authorized, key: "key", available: true, want: http.StatusUnprocessableEntity,
			body: `{"external_outlet_id":"` + outlet + `","point_id":"` + point + `","expected_activation_revision":1,"plan_id":"10000000-0000-0000-0000-000000000001","plan_version_id":"10000000-0000-0000-0000-000000000002"}`},
		{name: "revision missing", ctx: authorized, key: "key", available: true, want: http.StatusUnprocessableEntity,
			body: `{"point_id":"` + point + `"}`},
		{name: "revision not positive", ctx: authorized, key: "key", available: true, want: http.StatusUnprocessableEntity,
			body: `{"point_id":"` + point + `","expected_activation_revision":0}`},
		{name: "only revision", ctx: authorized, key: "key", available: true, want: http.StatusUnprocessableEntity,
			body: `{"external_outlet_id":"` + outlet + `","expected_activation_revision":1,"plan_id":"10000000-0000-0000-0000-000000000001","plan_version_id":"10000000-0000-0000-0000-000000000002"}`},
		{name: "missing idempotency key", body: validBody, ctx: authorized, available: true, want: http.StatusUnprocessableEntity},
		{name: "duplicate idempotency key", body: validBody, ctx: authorized, key: "key", duplicateKey: true, available: true, want: http.StatusUnprocessableEntity},
		{name: "selected outlets cannot publish Point", body: validBody, ctx: limitedContext, key: "key", available: true, want: http.StatusForbidden},
		{name: "manage grant required", body: validBody, ctx: withoutGrant, key: "key", available: true, want: http.StatusForbidden},
		{name: "actor required", body: validBody, ctx: permission.WithMerchantWorkspace(t.Context(), workspace), key: "key", available: true, want: http.StatusUnauthorized},
		{name: "capability unavailable", body: validBody, ctx: authorized, key: "key", want: http.StatusServiceUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/merchant/payment/links", strings.NewReader(tt.body)).WithContext(tt.ctx)
			c.Request.Header.Set("Idempotency-Key", tt.key)
			if tt.duplicateKey {
				c.Request.Header.Add("Idempotency-Key", "another-key")
			}

			rs := &resource{}
			if tt.available {
				rs.issuePointLink = func(context.Context, merchantpaymentlinkuc.IssuePointLinkInput) (merchantpaymentlinkuc.IssuePointLinkOutput, error) {
					t.Fatal("invalid HTTP request reached the Point issuer")
					return merchantpaymentlinkuc.IssuePointLinkOutput{}, nil
				}
			}

			rs.Create(c)
			require.Equal(t, tt.want, w.Code, w.Body.String())
			require.NotContains(t, w.Body.String(), "public_token")
		})
	}
}

func pointIssueRequestContext(t *testing.T) (context.Context, permission.MerchantWorkspace, permission.AuthContext) {
	t.Helper()

	auth := permission.AuthContext{
		SubjectID: model.SubjectID{2}, TenantID: model.TenantID{3}, ContextID: model.ContextID{4},
		Permissions: []string{permission.MerchantPaymentLinksManageMerchant.Code},
	}
	workspace := permission.MerchantWorkspace{
		MerchantID: model.ExternalMerchantID{5}, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	}
	ctx := permission.WithAuthContext(t.Context(), auth)
	return permission.WithMerchantWorkspace(ctx, workspace), workspace, auth
}

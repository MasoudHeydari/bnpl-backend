package agreementrs

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

func TestOperationalToolingRequiresExistingAdminPermissions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		method, path, body string
		grant              *permission.Permission
		want               int
	}{
		{http.MethodPost, "/admin/agreement-templates/preview", "{", nil, http.StatusUnauthorized},
		{http.MethodPost, "/admin/agreement-templates/preview", "{", &permission.AgreementsReadAny, http.StatusForbidden},
		{http.MethodPost, "/admin/agreement-templates/preview", "{", &permission.AgreementsReadMerchant, http.StatusForbidden},
		{http.MethodPost, "/admin/agreement-templates/preview", "{", &permission.AgreementsManageAny, http.StatusBadRequest},
		{http.MethodGet, "/admin/agreements/bad-id/artifact-inspection", "", &permission.AgreementsReadMerchant, http.StatusForbidden},
		{http.MethodGet, "/admin/agreements/bad-id/artifact-inspection", "", &permission.AgreementsReadAny, http.StatusBadRequest},
		{http.MethodPost, "/merchant/agreement-templates/preview", "{", &permission.AgreementsManageAny, http.StatusNotFound},
	} {
		engine := gin.New()
		Register(engine.Group(""), &agreementuc.UseCase{}, nil)

		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		if tc.grant != nil {
			req = req.WithContext(permission.WithAuthContext(req.Context(), permission.AuthContext{Permissions: []string{tc.grant.Code}}))
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, tc.want, rec.Code, "%s %s: %s", tc.method, tc.path, rec.Body.String())
	}
}

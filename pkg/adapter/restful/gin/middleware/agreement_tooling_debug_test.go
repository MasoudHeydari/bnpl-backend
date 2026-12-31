//go:build development

package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestHTTPDebugLoggerDoesNotCaptureAgreementOperatorTooling(t *testing.T) {
	for _, tc := range []struct {
		method, route, path string
	}{
		{http.MethodPost, "/api/v1/admin/agreement-templates/preview", "/api/v1/admin/agreement-templates/preview"},
		{http.MethodGet, "/api/v1/admin/agreements/:agreement_id/artifact-inspection", "/api/v1/admin/agreements/example/artifact-inspection"},
	} {
		t.Run(tc.route, func(t *testing.T) {
			logger := newRecordingLogger()
			router := gin.New()
			router.Use(HTTPDebugLogger(logger, HTTPDebugLoggerOptions{}))
			router.Handle(tc.method, tc.route, func(c *gin.Context) {
				raw, err := io.ReadAll(c.Request.Body)
				require.NoError(t, err)
				require.Equal(t, "synthetic draft", string(raw))
				c.Data(http.StatusOK, "application/pdf", []byte("synthetic PDF"))
			})

			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader("synthetic draft"))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, "synthetic PDF", rec.Body.String())
			require.Empty(t, logger.snapshot())
		})
	}
}

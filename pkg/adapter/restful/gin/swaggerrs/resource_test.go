//go:build development

package swaggerrs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRegister_EnabledRegistersSwaggerRoute(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	engine := gin.New()

	Register(engine, RegisterOptions{Enabled: true})

	requireRouteRegistered(t, engine.Routes(), "GET", "/swagger/*any")
}

func TestRegister_DisabledRegistersNoSwaggerRoute(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	engine := gin.New()

	Register(engine, RegisterOptions{Enabled: false})

	requireRouteNotRegistered(t, engine.Routes(), "GET", "/swagger/*any")
}

func TestRegister_ServesRenderedSwaggerWithLiteralAgreementTemplate(t *testing.T) {
	engine := gin.New()
	Register(engine, RegisterOptions{Enabled: true})

	response := httptest.NewRecorder()
	engine.ServeHTTP(
		response,
		httptest.NewRequest(http.MethodGet, "/swagger/doc.json", nil),
	)

	require.Equal(t, http.StatusOK, response.Code)
	var spec struct {
		Version  string                     `json:"swagger"`
		Host     string                     `json:"host"`
		BasePath string                     `json:"basePath"`
		Paths    map[string]json.RawMessage `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &spec))
	require.Equal(t, "2.0", spec.Version)
	require.Empty(t, spec.Host, "Swagger should use the current origin")
	require.Equal(t, "/", spec.BasePath)
	require.Contains(t, spec.Paths, "/api/v1/admin/contracts/{contract_id}/merchant-commission")
	require.Contains(t, response.Body.String(), "{{.Agreement.ID}}")
}

func requireRouteRegistered(
	t *testing.T,
	routes []gin.RouteInfo,
	method, path string,
) {
	t.Helper()

	for _, route := range routes {
		if route.Method == method && route.Path == path {
			return
		}
	}

	t.Fatalf("route %s %s was not registered", method, path)
}

func requireRouteNotRegistered(
	t *testing.T,
	routes []gin.RouteInfo,
	method, path string,
) {
	t.Helper()

	for _, route := range routes {
		if route.Method == method && route.Path == path {
			t.Fatalf("route %s %s should not be registered", method, path)
		}
	}
}

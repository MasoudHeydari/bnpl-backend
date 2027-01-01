package bootstrap

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
)

// shortLinkPublicHost is the public short-link host used when the swagger
// coverage test builds the normal bootstrap route table. Short-link redirects
// mount on the root surface only when this host is configured.
const shortLinkPublicHost = "short.bnpl.example"

// shortLinkRedirectSwaggerPath is the documented public short-link redirect.
// It is unauthenticated: the opaque code is the only credential.
const shortLinkRedirectSwaggerPath = "/s/{code}"

// TestSwaggerCoversRegisteredRoutes asserts the committed Swagger 2.0 document
// covers every application HTTP route registered through the normal bootstrap
// path, excluding infrastructure-only Swagger UI routes.
func TestSwaggerCoversRegisteredRoutes(t *testing.T) {
	t.Parallel()

	cfg := noopTestConfig()
	cfg.Usecases.Health.Enabled = true
	cfg.Gin.Swagger.Enabled = true
	cfg.Usecases.ShortLink.PublicHost = shortLinkPublicHost

	app := testAppWithInfrastructure(t, cfg)

	usecases, err := app.NewUseCases()
	require.NoError(t, err)
	app.UseCases = usecases

	engine, err := cfg.NewGinEngine(app.Infrastructure.Trace, app.Infrastructure.Logger, app.Infrastructure.ErrorReporter)
	require.NoError(t, err)

	err = app.RegisterRoutes(engine)
	require.NoError(t, err)

	registered := map[string]map[string]struct{}{}
	for _, route := range engine.Routes() {
		if !isDocumentedHTTPMethod(route.Method) {
			continue
		}

		if isSwaggerInfrastructurePath(route.Path) {
			continue
		}

		swaggerPath := ginPathToSwaggerPath(route.Path)
		methods, ok := registered[swaggerPath]
		if !ok {
			methods = map[string]struct{}{}
			registered[swaggerPath] = methods
		}

		methods[strings.ToLower(route.Method)] = struct{}{}
	}

	spec := loadCommittedSwaggerSpec(t)
	require.NotEmpty(t, spec.Paths, "generated swagger paths must not be empty")

	documented := map[string]map[string]struct{}{}
	for path, item := range spec.Paths {
		methods := map[string]struct{}{}
		for method := range item {
			if !isDocumentedHTTPMethod(strings.ToUpper(method)) {
				continue
			}

			methods[strings.ToLower(method)] = struct{}{}
		}

		if len(methods) == 0 {
			continue
		}

		documented[path] = methods
	}

	for path, methods := range registered {
		docMethods, ok := documented[path]
		require.Truef(t, ok, "registered route path %q missing from swagger spec", path)
		for method := range methods {
			_, ok = docMethods[method]
			require.Truef(
				t,
				ok,
				"registered route %s %s missing from swagger spec",
				strings.ToUpper(method),
				path,
			)
		}
	}

	for path, methods := range documented {
		regMethods, ok := registered[path]
		require.Truef(
			t,
			ok,
			"swagger path %q is not registered as an application route",
			path,
		)
		for method := range methods {
			_, ok = regMethods[method]
			require.Truef(
				t,
				ok,
				"swagger operation %s %s is not a registered application route",
				strings.ToUpper(method),
				path,
			)
		}
	}
}

// TestSwaggerDocumentsTraceHeadersAndRealisticFailures asserts committed
// Swagger operations document the TraceID middleware response headers and do
// not invent dependency statuses the application does not currently emit.
func TestSwaggerDocumentsTraceHeadersAndRealisticFailures(t *testing.T) {
	t.Parallel()

	spec := loadCommittedSwaggerDetail(t)
	require.Equal(t, "2.0", spec.Swagger)

	requiredHeaders := []string{header.TraceID, header.RequestID, header.CorrelationID}
	pathsWith503 := map[string]struct{}{
		"/api/v1/merchant/onboarding/applications/{application_id}/financing-plans": {},
		"/api/v1/merchant/onboarding/applications/{application_id}/advance":         {},
		"/api/v1/admin/merchant/onboarding/applications":                            {},
		"/api/v1/admin/merchant/onboarding/applications/{application_id}/review":    {},
		"/api/v1/merchant/acceptance-points/{acceptance_point_id}/activate":         {},
		"/api/v1/admin/acceptance-point-annexes":                                    {},
		"/api/v1/admin/acceptance-point-annexes/{agreement_id}/issue":               {},
		"/api/v1/merchant/acceptance-point-annexes/{agreement_id}/accept":           {},
		"/api/v1/admin/acceptance-point-annexes/{agreement_id}/activate":            {},

		"/api/v1/admin/master-agreements/{agreement_id}/activate":     {},
		"/api/v1/admin/merchant/onboarding/acceptance-points/bind":    {},
		"/api/v1/merchant/onboarding/sales-channels":                  {}, // authoritative Merchant reference may be unavailable
		"/api/v1/merchant/onboarding/draft/sales-channel":             {},
		"/api/v1/merchant/onboarding/draft/seal":                      {},
		"/api/v1/admin/master-agreements/issue":                       {},
		"/api/v1/merchant/master-agreements/{agreement_id}/accept":    {},
		"/api/v1/admin/agreement-templates/preview":                   {},
		"/api/v1/admin/agreements/{agreement_id}/artifact-inspection": {},
		"/api/v1/merchant/payment-links":                              {}, // mandatory Merchant and Outlet/Point references
		"/api/v1/merchant/payment-links/{payment_link_id}/rotate":     {}, // point publication dependency unavailable

		"/api/v1/admin/merchant/participation-requests/{request_id}/activate": {},
		"/api/v1/admin/signing-authorities":                                   {},
		"/api/v1/admin/signing-authorities/{signing_authority_id}/{action}":   {},
		"/api/v1/admin/signing-authorities/{signing_authority_id}/document":   {},
		"/api/v1/admin/policies/families/{family_code}/simulate-runtime":      {}, // unsupported evaluator or invalid durable snapshot
		"/healthz/live":                                       {},
		"/healthz/ready":                                      {},
		"/api/v1/admin/business-partners":                     {},
		"/api/v1/admin/agreements/generate":                   {},
		"/api/v1/admin/agreements/{agreement_id}/document":    {},
		"/api/v1/merchant/agreements/{agreement_id}/document": {},
		"/api/v1/admin/business-partners/{business_partner_id}/agreements/{agreement_id}/document": {},
		"/api/v1/repayment-batches":                                         {},
		"/api/v1/contracts/{contract_id}/installments/{installment_id}/pay": {}, // recognized collection prerequisites may be unavailable
		"/api/v1/contracts/{contract_id}/cancel":                            {},
		"/api/v1/credit-requests":                                           {},
		"/api/v1/business-partners/{business_partner_id}/contracts/{contract_id}/installments/{installment_id}/pay": {},
		"/api/v1/payment-links/{payment_link_token}":                                                                {},
	}
	pathsWith429 := map[string]struct{}{
		"/api/v1/payment-links/{payment_link_token}": {},
	}

	for path, item := range spec.Paths {
		for method, op := range item {
			if !isDocumentedHTTPMethod(strings.ToUpper(method)) {
				continue
			}

			require.NotEmptyf(
				t,
				op.Responses,
				"%s %s must document responses",
				method,
				path,
			)

			for status, resp := range op.Responses {
				for _, name := range requiredHeaders {
					_, ok := resp.Headers[name]
					require.Truef(
						t,
						ok,
						"%s %s response %s missing header %s",
						strings.ToUpper(method),
						path,
						status,
						name,
					)
				}

				switch status {
				case "429":
					_, ok := pathsWith429[path]
					require.Truef(
						t,
						ok,
						"%s %s documents 429 but is not an endpoint that currently returns TOO_MANY_REQUESTS",
						strings.ToUpper(method),
						path,
					)

				case "502", "504":
					t.Fatalf(
						"%s %s documents unsupported status %s",
						strings.ToUpper(method),
						path,
						status,
					)

				case "503":
					_, ok := pathsWith503[path]
					require.Truef(
						t,
						ok,
						"%s %s documents 503 but is not an endpoint that currently returns SERVICE_UNAVAILABLE",
						strings.ToUpper(method),
						path,
					)
				}
			}
		}
	}
}

type swaggerSpec struct {
	Paths map[string]map[string]json.RawMessage `json:"paths"`
}

type swaggerDetailSpec struct {
	Swagger string                                    `json:"swagger"`
	Paths   map[string]map[string]swaggerOperationDoc `json:"paths"`
}

type swaggerOperationDoc struct {
	Parameters []swaggerParameterDoc         `json:"parameters"`
	Responses  map[string]swaggerResponseDoc `json:"responses"`
	Security   []map[string][]string         `json:"security"`
}

type swaggerParameterDoc struct {
	Name     string `json:"name"`
	In       string `json:"in"`
	Type     string `json:"type"`
	Format   string `json:"format"`
	Example  string `json:"example"`
	Required bool   `json:"required"`
}

type swaggerResponseDoc struct {
	Headers map[string]json.RawMessage `json:"headers"`
}

// customerTokenCheckoutPathPrefix prefixes unauthenticated customer-token
// checkout routes (public token in path; no gateway auth).
const customerTokenCheckoutPathPrefix = "/api/v1/checkout-sessions/{checkout_session_token}"

// publicPaymentLinkResolvePath is the unauthenticated payment-link landing
// resolve route (public token in path; display-only, no gateway auth).
const publicPaymentLinkResolvePath = "/api/v1/payment-links/{payment_link_token}"

func TestSwaggerAuthContractAndInitialCreditHasNoBody(t *testing.T) {
	t.Parallel()

	spec := loadCommittedSwaggerDetail(t)

	authHeaderNames := []string{
		header.AuthSubjectID,
		header.AuthTenantID,
		header.AuthContextID,
		header.AuthPermissions,
	}
	expectedPermissions := make(map[string]string, len(protectedRoutePermissions()))
	partnerOperations := map[string]struct{}{}
	for _, route := range protectedRoutePermissions() {
		if isPartnerRoute(route) {
			partnerOperations[strings.ToUpper(route.Method)+" "+route.SwaggerPath] = struct{}{}

			continue
		}

		key := strings.ToUpper(route.Method) + " " + route.SwaggerPath
		expectedPermissions[key] = permissionExample(route)
	}

	seenProtectedOperations := make(map[string]struct{}, len(expectedPermissions))
	for path, item := range spec.Paths {
		if strings.HasPrefix(path, "/healthz") {
			continue
		}

		for method, op := range item {
			if !isDocumentedHTTPMethod(strings.ToUpper(method)) {
				continue
			}

			operationKey := strings.ToUpper(method) + " " + path

			// Public short-link redirects are unauthenticated: the opaque
			// code is the only credential, and the route is Host-scoped by
			// the public short-link host guard in the resource package.
			if path == shortLinkRedirectSwaggerPath {
				require.Falsef(
					t,
					hasSwaggerSecurity(op.Security, "PermissionAuth") ||
						hasSwaggerSecurity(op.Security, "TerminalID"),
					"%s must not declare gateway or terminal authentication",
					operationKey,
				)

				continue
			}

			// Hosted external routes are unauthenticated: the public checkout
			// token and SMS OTP are the credentials, so no gateway auth applies.
			if strings.HasPrefix(path, customerTokenCheckoutPathPrefix) {
				require.Falsef(
					t,
					hasSwaggerSecurity(op.Security, "PermissionAuth") ||
						hasSwaggerSecurity(op.Security, "TerminalID"),
					"%s must not declare gateway or terminal authentication",
					operationKey,
				)

				continue
			}

			// Public payment-link resolve is unauthenticated: the public token
			// is the only credential and responses never include credit facts.
			if path == publicPaymentLinkResolvePath && strings.EqualFold(method, "get") {
				require.Falsef(
					t,
					hasSwaggerSecurity(op.Security, "PermissionAuth") ||
						hasSwaggerSecurity(op.Security, "TerminalID"),
					"%s must not declare gateway or terminal authentication",
					operationKey,
				)

				continue
			}

			// Partner routes authenticate with terminal credentials, not
			// gateway headers.
			if _, partner := partnerOperations[operationKey]; partner {
				require.Truef(
					t,
					hasSwaggerSecurity(op.Security, "TerminalID") && hasSwaggerSecurity(op.Security, "TerminalAPIKey"),
					"%s must declare TerminalID and TerminalAPIKey",
					operationKey,
				)
				require.Falsef(
					t,
					hasSwaggerSecurity(op.Security, "PermissionAuth"),
					"%s must not declare gateway PermissionAuth",
					operationKey,
				)

				continue
			}

			paramsByName := map[string]swaggerParameterDoc{}
			for _, param := range op.Parameters {
				if param.In == "header" {
					paramsByName[param.Name] = param
				}
			}

			expectedPermission, ok := expectedPermissions[operationKey]
			require.Truef(t, ok, "%s is missing from the protected-route permission contract", operationKey)
			seenProtectedOperations[operationKey] = struct{}{}

			for _, name := range authHeaderNames {
				param, ok := paramsByName[name]
				require.Truef(
					t,
					ok,
					"%s missing auth header %s",
					operationKey,
					name,
				)
				if name != header.AuthPermissions {
					require.Equalf(
						t,
						"uuid",
						param.Format,
						"%s header %s must be uuid format",
						operationKey,
						name,
					)
				}
			}

			permissionParam := paramsByName[header.AuthPermissions]
			require.Equalf(
				t,
				expectedPermission,
				permissionParam.Example,
				"%s must document the same permission enforced by route registration",
				operationKey,
			)
			require.Truef(
				t,
				hasSwaggerSecurity(op.Security, "PermissionAuth"),
				"%s must declare PermissionAuth",
				operationKey,
			)

			if path == "/api/v1/credit-requests" {
				for _, param := range op.Parameters {
					require.NotEqualf(t, "body", param.In, "initial credit must not document a body parameter")
				}
			}
		}
	}

	require.Len(t, seenProtectedOperations, len(expectedPermissions))
}

func hasSwaggerSecurity(security []map[string][]string, name string) bool {
	for _, requirement := range security {
		if _, ok := requirement[name]; ok {
			return true
		}
	}

	return false
}

func loadCommittedSwaggerSpec(t *testing.T) swaggerSpec {
	t.Helper()

	root := moduleRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "gen", "swagger", "swagger.json"))
	require.NoError(t, err)

	var spec swaggerSpec
	require.NoError(t, json.Unmarshal(data, &spec))
	return spec
}

func loadCommittedSwaggerDetail(t *testing.T) swaggerDetailSpec {
	t.Helper()

	root := moduleRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "gen", "swagger", "swagger.json"))
	require.NoError(t, err)

	var spec swaggerDetailSpec
	require.NoError(t, json.Unmarshal(data, &spec))
	return spec
}

func moduleRoot(t *testing.T) string {
	t.Helper()

	dir, err := os.Getwd()
	require.NoError(t, err)

	for {
		if _, err = os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}

		parent := filepath.Dir(dir)
		require.NotEqual(
			t,
			dir,
			parent,
			"go.mod not found from %s",
			dir,
		)
		dir = parent
	}
}

func ginPathToSwaggerPath(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		if strings.HasPrefix(part, ":") {
			parts[i] = "{" + strings.TrimPrefix(part, ":") + "}"
		}
	}

	return strings.Join(parts, "/")
}

func isSwaggerInfrastructurePath(path string) bool {
	return strings.HasPrefix(path, "/swagger")
}

func isDocumentedHTTPMethod(method string) bool {
	switch strings.ToUpper(method) {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
		return true

	default:
		return false
	}
}

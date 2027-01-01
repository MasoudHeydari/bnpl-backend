package bootstrap

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

type merchantGatewayMatch struct {
	Path                string `yaml:"path"`
	Prefix              string `yaml:"prefix"`
	PathSeparatedPrefix string `yaml:"path_separated_prefix"`
	SafeRegex           struct {
		Regex string `yaml:"regex"`
	} `yaml:"safe_regex"`
	Headers []struct {
		Name        string `yaml:"name"`
		StringMatch struct {
			Exact     string `yaml:"exact"`
			SafeRegex struct {
				Regex string `yaml:"regex"`
			} `yaml:"safe_regex"`
		} `yaml:"string_match"`
	} `yaml:"headers"`
}

func (m merchantGatewayMatch) matches(t *testing.T, path, method string) bool {
	t.Helper()

	// Unrelated paths may use richer header predicates than these fixtures.
	// Keep rejecting unsupported predicates for routes that match the path.
	if !m.matchesPath(t, path) {
		return false
	}

	for _, h := range m.Headers {
		require.Equal(t, ":method", h.Name, "update gateway test for new match predicates")
		switch {
		case h.StringMatch.Exact != "":
			if h.StringMatch.Exact != method {
				return false
			}

		case h.StringMatch.SafeRegex.Regex != "":
			if !merchantGatewayFullMatch(t, h.StringMatch.SafeRegex.Regex, method) {
				return false
			}

		default:
			t.Fatal("gateway rule uses an unsupported method matcher")
		}
	}

	return true
}

func (m merchantGatewayMatch) matchesPath(t *testing.T, path string) bool {
	t.Helper()

	switch {
	case m.Path != "":
		return path == m.Path

	case m.Prefix != "":
		return strings.HasPrefix(path, m.Prefix)

	case m.PathSeparatedPrefix != "":
		return path == m.PathSeparatedPrefix || strings.HasPrefix(path, m.PathSeparatedPrefix+"/")

	case m.SafeRegex.Regex != "":
		return merchantGatewayFullMatch(t, m.SafeRegex.Regex, path)

	default:
		t.Fatal("gateway rule uses an unsupported path matcher")
		return false
	}
}

func merchantGatewayFullMatch(t *testing.T, pattern, value string) bool {
	t.Helper()

	re, err := regexp.Compile(pattern)
	require.NoError(t, err)

	// Envoy RE2 safe_regex matches the whole string, not a substring.
	match := re.FindStringIndex(value)
	return match != nil && match[0] == 0 && match[1] == len(value)
}

type merchantGatewayConfig struct {
	StaticResources struct {
		Listeners []struct {
			Name    string `yaml:"name"`
			Address struct {
				SocketAddress struct {
					Address   string `yaml:"address"`
					PortValue int    `yaml:"port_value"`
				} `yaml:"socket_address"`
			} `yaml:"address"`
			AdditionalAddresses []yaml.Node `yaml:"additional_addresses"`
			AccessLog           []yaml.Node `yaml:"access_log"`
			FilterChains        []struct {
				Filters []struct {
					Name        string `yaml:"name"`
					TypedConfig struct {
						AccessLog   []yaml.Node `yaml:"access_log"`
						RouteConfig struct {
							VirtualHosts []struct {
								Name    string   `yaml:"name"`
								Domains []string `yaml:"domains"`
								Routes  []struct {
									Name  string               `yaml:"name"`
									Match merchantGatewayMatch `yaml:"match"`
									Route struct {
										Cluster string `yaml:"cluster"`
										Rewrite struct {
											Pattern struct {
												Regex string `yaml:"regex"`
											} `yaml:"pattern"`
											Substitution string `yaml:"substitution"`
										} `yaml:"regex_rewrite"`
									} `yaml:"route"`
									RemoveHeaders []string `yaml:"request_headers_to_remove"`
									AddHeaders    []struct {
										Header struct {
											Key   string `yaml:"key"`
											Value string `yaml:"value"`
										} `yaml:"header"`
										AppendAction string `yaml:"append_action"`
									} `yaml:"request_headers_to_add"`
									DirectResponse struct {
										Status int `yaml:"status"`
									} `yaml:"direct_response"`
									FilterOverrides map[string]any `yaml:"typed_per_filter_config"`
								} `yaml:"routes"`
							} `yaml:"virtual_hosts"`
						} `yaml:"route_config"`
						HTTPFilters []struct {
							Name        string `yaml:"name"`
							TypedConfig struct {
								Providers map[string]struct {
									PayloadInMetadata string `yaml:"payload_in_metadata"`
									RequireExpiration bool   `yaml:"require_expiration"`
								} `yaml:"providers"`
								Rules []struct {
									Match    merchantGatewayMatch `yaml:"match"`
									Requires struct {
										ProviderName         string          `yaml:"provider_name"`
										AllowMissingOrFailed *map[string]any `yaml:"allow_missing_or_failed"`
										RequiresAny          struct {
											Requirements []struct {
												ProviderName string `yaml:"provider_name"`
											} `yaml:"requirements"`
										} `yaml:"requires_any"`
									} `yaml:"requires"`
								} `yaml:"rules"`
								Source struct {
									Inline string `yaml:"inline_string"`
								} `yaml:"default_source_code"`
							} `yaml:"typed_config"`
						} `yaml:"http_filters"`
					} `yaml:"typed_config"`
				} `yaml:"filters"`
			} `yaml:"filter_chains"`
		} `yaml:"listeners"`
	} `yaml:"static_resources"`
}

func TestMerchantGatewayRoutingAndJWTContract(t *testing.T) {
	const (
		publicListener = "https_listener"
		oidcListener   = "private_oidc_edge"
		oidcCluster    = "identity_oidc_pilot"
		hcmFilter      = "envoy.filters.network.http_connection_manager"
		jwtFilter      = "envoy.filters.http.jwt_authn"
		luaFilter      = "envoy.filters.http.lua"
		provider       = "identity_access_token"
	)

	cases := []struct {
		method, path string
		requiresJWT  bool
	}{
		{http.MethodGet, "/api/v1/merchant/participation/status", true},
		{http.MethodGet, "/api/v1/merchant/participation-requests", true},
		{http.MethodPost, "/api/v1/merchant/participation-requests", true},
		{http.MethodGet, "/api/v1/merchant/participation-requests/fixture", true},
		{http.MethodGet, "/api/v1/merchant/financing-eligibilities", true},
		{http.MethodPost, "/api/v1/merchant/financing-eligibilities", true},
		{http.MethodGet, "/api/v1/merchant/purchase-channel-eligibilities", true},
		{http.MethodPost, "/api/v1/merchant/purchase-channel-eligibilities", true},
		{http.MethodGet, "/api/v1/merchant/outlets/fixture/terminal", true},
		{http.MethodPost, "/api/v1/merchant/outlets/fixture/terminal", true},
		{http.MethodGet, "/api/v1/payment-links/fixture", false},
		{http.MethodGet, "/api/v1/payment-links/checkout-sessions/fixture", true},
		{http.MethodPut, "/api/v1/payment-links/checkout-sessions/fixture/selection", true},
		{http.MethodPost, "/api/v1/payment-links/checkout-sessions/fixture/confirm", true},
		{http.MethodPost, "/api/v1/payment-links/checkout-sessions/fixture/cancel", true},
		{http.MethodPost, "/api/v1/payment-links/link/checkout-sessions/fixture/cancel", true},
		{http.MethodGet, "/api/v1/checkout-sessions/fixture", false},
		{http.MethodPost, "/api/v1/partner/checkout-sessions", false},
		{http.MethodGet, "/healthz/live", false},
		{http.MethodGet, "/healthz/ready", false},
		{http.MethodOptions, "/api/v1/merchant/participation/status", false},
	}

	for _, configCase := range []struct {
		path      string
		listeners []string
	}{
		{"deploy/gateway/local/envoy/envoy.yaml", []string{publicListener, oidcListener}},
		{"deploy/gateway/hamravesh/envoy/envoy.yaml", []string{publicListener, oidcListener}},
	} {
		t.Run(configCase.path, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(moduleRoot(t), configCase.path))
			require.NoError(t, err)

			var config merchantGatewayConfig
			require.NoError(t, yaml.Unmarshal(data, &config))
			var names []string
			publicIndex := -1
			var privateDversRoutes any
			for i, listener := range config.StaticResources.Listeners {
				names = append(names, listener.Name)
				switch listener.Name {
				case publicListener:
					publicIndex = i

				case oidcListener:
					require.Equal(t, "127.0.0.1", listener.Address.SocketAddress.Address)
					require.Equal(t, 8081, listener.Address.SocketAddress.PortValue)
					require.Zero(t, len(listener.AdditionalAddresses))
					require.Zero(t, len(listener.AccessLog))
					require.Equal(t, 1, len(listener.FilterChains))
					filters := listener.FilterChains[0].Filters
					require.Equal(t, 1, len(filters))
					require.Equal(t, hcmFilter, filters[0].Name)
					private := filters[0].TypedConfig
					require.Zero(t, len(private.AccessLog))
					require.Equal(t, 1, len(private.HTTPFilters))
					require.Equal(t, "envoy.filters.http.router", private.HTTPFilters[0].Name)

					require.Len(t, private.RouteConfig.VirtualHosts, 2)
					host := private.RouteConfig.VirtualHosts[0]
					require.Equal(t, "provider", host.Name)
					require.Equal(t, []string{"oidc-login.example.test", "oidc-login.example.test:443"}, host.Domains)
					require.Equal(t, 10, len(host.Routes))
					for _, route := range host.Routes[:len(host.Routes)-1] {
						require.True(t, strings.HasPrefix(route.Match.Path, "/oidc/"))
						require.Equal(t, oidcCluster, route.Route.Cluster)
					}

					fallback := host.Routes[len(host.Routes)-1]
					require.Equal(t, "/", fallback.Match.Prefix)
					require.Equal(t, http.StatusNotFound, fallback.DirectResponse.Status)
					require.Empty(t, fallback.Route.Cluster)

					devHost := private.RouteConfig.VirtualHosts[1]
					privateDversRoutes = devHost.Routes
					require.Equal(t, "oidc_issuer", devHost.Name)
					require.Equal(t, []string{"dvers.ir", "dvers.ir:443"}, devHost.Domains)

					devRoutes := []struct {
						path    string
						methods string
					}{
						{"/oidc/.well-known/openid-configuration", "GET"},
						{"/oidc/jwks", "GET"},
						{"/oidc/interaction", "GET"},
						{"/oidc/authorize", "POST"},
						{"/oidc/challenge", "POST"},
						{"/oidc/challenge/verify", "POST"},
						{"/oidc/confirm-account", "POST"},
						{"/oidc/complete-profile", "POST"},
						{"/oidc/select-context", "POST"},
						{"/oidc/complete", "POST"},
						{"/oidc/token", "POST OPTIONS"},
						{"/oidc/userinfo", "GET POST OPTIONS"},
					}
					require.Len(t, devHost.Routes, len(devRoutes)+1)
					for i, contract := range devRoutes {
						route := devHost.Routes[i]
						require.Equal(t, contract.path, route.Match.Path)
						require.Equal(t, "identity_service", route.Route.Cluster)
						for _, method := range []string{
							http.MethodGet,
							http.MethodPost,
							http.MethodOptions,
							http.MethodPut,
							http.MethodDelete,
							http.MethodHead,
						} {
							require.Equal(
								t,
								slices.Contains(strings.Fields(contract.methods), method),
								route.Match.matches(t, contract.path, method),
							)
						}
					}

					devFallback := devHost.Routes[len(devRoutes)]
					require.Equal(t, "/", devFallback.Match.Prefix)
					require.Equal(t, http.StatusNotFound, devFallback.DirectResponse.Status)
					require.Empty(t, devFallback.Route.Cluster)
				}
			}

			require.Equal(t, configCase.listeners, names)
			require.GreaterOrEqual(t, publicIndex, 0)
			chains := config.StaticResources.Listeners[publicIndex].FilterChains
			require.Equal(t, 1, len(chains))
			require.Equal(t, 1, len(chains[0].Filters))
			manager := chains[0].Filters[0]
			require.Equal(t, hcmFilter, manager.Name)
			require.NotNil(t, privateDversRoutes)
			dversHosts := 0
			for _, publicHost := range manager.TypedConfig.RouteConfig.VirtualHosts {
				require.NotContains(t, publicHost.Domains, "oidc-login.example.test")
				require.NotContains(t, publicHost.Domains, "oidc-login.example.test:443")
				if publicHost.Name == "oidc_issuer" {
					dversHosts++
					require.Equal(t, []string{"dvers.ir", "dvers.ir:443"}, publicHost.Domains)
					require.Equal(t, privateDversRoutes, publicHost.Routes)
					continue
				}

				require.NotContains(t, publicHost.Domains, "dvers.ir")
				require.NotContains(t, publicHost.Domains, "dvers.ir:443")
			}
			if strings.Contains(configCase.path, "/local/") {
				require.Zero(t, dversHosts)
			} else {
				require.Equal(t, 1, dversHosts)
			}

			jwtIndex, luaIndex, routerIndex := -1, -1, -1
			for i, filter := range manager.TypedConfig.HTTPFilters {
				switch filter.Name {
				case jwtFilter:
					jwtIndex = i

				case luaFilter:
					luaIndex = i

				case "envoy.filters.http.router":
					routerIndex = i
				}
			}

			require.GreaterOrEqual(t, jwtIndex, 0)
			require.Greater(t, luaIndex, jwtIndex)
			require.Greater(t, routerIndex, luaIndex)

			jwt := manager.TypedConfig.HTTPFilters[jwtIndex].TypedConfig
			identity, ok := jwt.Providers[provider]
			require.True(t, ok)
			require.Equal(t, "verified_jwt", identity.PayloadInMetadata)
			require.True(t, identity.RequireExpiration)

			lua := manager.TypedConfig.HTTPFilters[luaIndex].TypedConfig.Source.Inline
			for _, name := range []string{
				"x-auth-subject-id",
				"x-auth-tenant-id",
				"x-auth-context-id",
				"x-auth-permissions",
				"x-auth-merchant-id",
				"x-auth-outlet-scope",
				"x-auth-outlet-ids",
				"x-internal-auth-gateway-proof",
			} {
				require.True(t, strings.Contains(lua, `headers:remove("`+name+`")`), "expected stripping of %s", name)
			}

			// The snapshots have no trusted workspace resolver. Verify the
			// inbound strip runs before the no-JWT early return; do not model
			// claim- or caller-supplied workspace as authorization.
			requestStart := strings.Index(lua, "function envoy_on_request(request_handle)")
			require.GreaterOrEqual(t, requestStart, 0)
			require.Contains(t, lua[requestStart:], "forward_verified_principal(request_handle, headers)")
			principalStart := strings.Index(lua, "local function forward_verified_principal(request_handle, headers)")
			require.GreaterOrEqual(t, principalStart, 0)
			require.Greater(t, requestStart, principalStart)

			principalLua := lua[principalStart:requestStart]
			strip := strings.Index(principalLua, "remove_trusted_headers(headers)")
			require.GreaterOrEqual(t, strip, 0)
			require.Greater(t, strings.Index(principalLua, "if metadata == nil then"), strip)

			foundHost := false
			for _, host := range manager.TypedConfig.RouteConfig.VirtualHosts {
				for _, route := range host.Routes {
					require.NotEqual(t, oidcCluster, route.Route.Cluster)
				}

				if host.Name != "platform_services" {
					continue
				}

				foundHost = true
				for _, tc := range cases {
					t.Run(tc.method+" "+tc.path, func(t *testing.T) {
						foundRoute := false
						for _, route := range host.Routes {
							if !route.Match.matches(t, tc.path, tc.method) {
								continue
							}

							require.Equal(t, "bnpl_backend", route.Route.Cluster)
							require.NotContains(t, route.FilterOverrides, jwtFilter)
							foundRoute = true
							break
						}

						require.True(t, foundRoute)

						for _, rule := range jwt.Rules {
							if !rule.Match.matches(t, tc.path, tc.method) {
								continue
							}

							if tc.requiresJWT {
								require.Equal(t, provider, rule.Requires.ProviderName)
								require.Nil(t, rule.Requires.AllowMissingOrFailed)
							} else {
								require.NotNil(t, rule.Requires.AllowMissingOrFailed)
							}

							return
						}

						t.Fatal("no JWT rule matched")
					})
				}
			}

			require.True(t, foundHost)
		})
	}
}

// Fixtures follow Merchant self-declaration frontend contract at 9e10312fe.
// Signing preview is isolated-only; it must not be forwarded by these gateways.
func TestMerchantSelfDeclarationGatewayContract(t *testing.T) {
	const corsFilter = "envoy.filters.http.cors"
	const jwtFilter = "envoy.filters.http.jwt_authn"

	cases := []struct{ method, path, access string }{
		{"POST", "/api/v1/merchant-onboarding/phone-challenges", "public"},
		{"POST", "/api/v1/merchant-onboarding/phone-challenges/123e4567-e89b-42d3-a456-426614174000/resend", "public"},
		{"POST", "/api/v1/merchant-onboarding/phone-challenges/123e4567-e89b-42d3-a456-426614174000/verify", "public"},
		{"POST", "/api/v1/merchant-onboarding/applications", "public"},
		{"GET", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000", "public"},
		{"GET", "/api/v1/merchant-onboarding/requirements", "public"},
		{"PUT", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/owner", "public"},
		{"PUT", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/merchant-profile", "public"},
		{"PUT", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/company", "public"},
		{"PUT", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/settlement-account", "public"},
		{"POST", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/consents", "public"},
		{"POST", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/submit", "public"},
		{"POST", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/owner-invitations", "public"},
		{"POST", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/access-challenges", "public"},
		{"POST", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/access-challenges/123e4567-e89b-42d3-a456-426614174000/resend", "public"},
		{"POST", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/access-challenges/123e4567-e89b-42d3-a456-426614174000/verify", "public"},
		{"GET", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000", "public"},
		{"POST", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/contract-otp", "public"},
		{"POST", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/contract-acceptance", "public"},
		{"GET", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/inquiry-policy", "public"},
		{"POST", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/inquiry-consent", "public"},
		{"POST", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/registry-checks", "public"},
		{"GET", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/supplemental-inquiry-policy", "public"},
		{"POST", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/supplemental-inquiry-consent", "public"},
		{"GET", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/tax-files", "public"},
		{"PUT", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/tax-files/selection", "public"},
		{"POST", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/account-preparation", "public"},
		{"POST", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/account-challenges", "public"},
		{"POST", "/api/v1/merchant-onboarding/owner-invitations/123e4567-e89b-42d3-a456-426614174000/account-acceptance", "public"},
		{"GET", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/public-registry-policy", "public"},
		{"POST", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/public-registry-consent", "public"},
		{"GET", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/signatories-policy", "public"},
		{"POST", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/signatories-consent", "public"},
		{"GET", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/members-policy", "public"},
		{"POST", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/members-consent", "public"},
		{"GET", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/bank-inquiry-policy", "public"},
		{"POST", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/bank-inquiry-consent", "public"},
		{"GET", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/signer-selection", "public"},
		{"POST", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/signer-selection/prepare", "public"},
		{"PUT", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/signer-selection", "public"},
		{"POST", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/signers/123e4567-e89b-42d3-a456-426614174000/invitation", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/inspect", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/exchange", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/phone-challenges", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/phone-challenges/123e4567-e89b-42d3-a456-426614174000/resend", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/phone-challenges/123e4567-e89b-42d3-a456-426614174000/verify", "public"},
		{"GET", "/api/v1/merchant-onboarding/legal-signer-invitations/civil-status", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/civil-precheck", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/civil-verification", "public"},
		{"GET", "/api/v1/merchant-onboarding/legal-signer-invitations/signing/contract-acceptance", "public"},
		{"GET", "/api/v1/merchant-onboarding/legal-signer-invitations/signing/manager-nomination", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/signing/access/challenge", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/signing/contract-acceptance/challenge", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/signing/manager-nomination/challenge", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/signing/access/acceptance", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/signing/contract-acceptance/acceptance", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/signing/manager-nomination/acceptance", "public"},
		{"GET", "/api/v1/merchant-onboarding/legal-signer-invitations/signing-preview/contract-acceptance", "private"},
		{"GET", "/api/v1/merchant-onboarding/legal-signer-invitations/signing-preview/manager-nomination", "private"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/signing-preview/contract-acceptance/challenge", "private"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/signing-preview/manager-nomination/challenge", "private"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/signing-preview/contract-acceptance/acceptance", "private"},
		{"POST", "/api/v1/merchant-onboarding/legal-signer-invitations/signing-preview/manager-nomination/acceptance", "private"},
		{"POST", "/api/v1/merchant-onboarding/legal-manager-invitations/inspect", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-manager-invitations/phone-challenges", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-manager-invitations/phone-challenges/123e4567-e89b-42d3-a456-426614174000/resend", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-manager-invitations/phone-challenges/123e4567-e89b-42d3-a456-426614174000/verify", "public"},
		{"POST", "/api/v1/merchant-onboarding/legal-manager-invitations/account-acceptance", "public"},
		{"GET", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/legal-review", "staff"},
		{"POST", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/legal-review", "staff"},
		{"POST", "/api/v1/merchant-onboarding/applications/123e4567-e89b-42d3-a456-426614174000/legal-review/manager-invitation", "staff"},
		{"GET", "/api/v1/merchant-onboarding/internal/v1/check", "private"},
		{"POST", "/api/v1/merchant-guest/draft", "private"},
		{"POST", "/api/v1/merchant-signup/applications", "private"},
		{"POST", "/api/v1/merchants-onboarding/phone-challenges", "unmatched"},
		{"GET", "/api/v1/merchant-onboarding/phone-challenges", "staff"},
	}

	for _, env := range []struct{ name, origin string }{
		{"local", "https://frontend.bnpl.test:5173"},
		{"hamravesh", "https://dlend.ir"},
	} {
		t.Run(env.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(moduleRoot(t), "deploy/gateway", env.name, "envoy/envoy.yaml"))
			require.NoError(t, err)

			var cfg merchantGatewayConfig
			require.NoError(t, yaml.Unmarshal(data, &cfg))
			found := false
			for _, listener := range cfg.StaticResources.Listeners {
				if listener.Name != "https_listener" {
					continue
				}

				manager := listener.FilterChains[0].Filters[0].TypedConfig
				jwtIndex := -1
				for i, filter := range manager.HTTPFilters {
					if filter.Name == jwtFilter {
						jwtIndex = i
						break
					}
				}
				require.GreaterOrEqual(t, jwtIndex, 0)
				jwt := manager.HTTPFilters[jwtIndex].TypedConfig
				for _, host := range manager.RouteConfig.VirtualHosts {
					if host.Name != "platform_services" {
						continue
					}

					found = true
					for _, tc := range cases {
						t.Run(tc.method+" "+tc.path, func(t *testing.T) {
							routed := false
							for _, route := range host.Routes {
								if !route.Match.matches(t, tc.path, tc.method) {
									continue
								}

								routed = true
								if tc.access == "private" || tc.access == "unmatched" {
									require.Equal(t, http.StatusNotFound, route.DirectResponse.Status)
									require.Empty(t, route.Route.Cluster)
									return
								}

								require.Equal(t, "merchant_service", route.Route.Cluster)
								require.Regexp(t, route.Route.Rewrite.Pattern.Regex, tc.path)
								require.Equal(t, `/merchants/onboarding\1`, route.Route.Rewrite.Substitution)
								require.NotContains(t, route.FilterOverrides, jwtFilter)
								if tc.access == "public" {
									require.Regexp(t, "^registration_", route.Name)
									require.ElementsMatch(t,
										[]string{"authorization", "x-applicant-credential", "x-signup-continuation"},
										route.RemoveHeaders,
									)
									require.Len(t, route.AddHeaders, 2)
									headers := make(map[string]string)
									for _, header := range route.AddHeaders {
										require.Equal(t, "OVERWRITE_IF_EXISTS_OR_ADD", header.AppendAction)
										headers[header.Header.Key] = header.Header.Value
									}

									expectedProof := "__DPAY_GATEWAY_TRUST_PROOF__"
									if env.name == "local" {
										expectedProof = "__REQUIRED_MERCHANT_SIGNUP_PROXY_PROOF__"
									}

									require.Equal(t, expectedProof, headers["x-internal-signup-proxy-proof"])
									require.Equal(t, "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%", headers["x-internal-signup-client-ip"])
									cors, ok := route.FilterOverrides[corsFilter].(map[string]any)
									require.True(t, ok)
									require.Equal(t, true, cors["allow_credentials"])
									require.Equal(t, false, cors["forward_not_matching_preflights"])
									require.Contains(t, cors["allow_headers"], "idempotency-key")
									require.ElementsMatch(t, []any{
										map[string]any{"exact": env.origin},
										map[string]any{"exact": "http://localhost:3000"},
									}, cors["allow_origin_string_match"])
								} else {
									require.Equal(t, "merchant_onboarding_protected", route.Name)
									require.Empty(t, route.AddHeaders)
								}

								break
							}

							require.True(t, routed)
							if tc.access == "public" {
								preflightMatched := false
								for _, preflight := range host.Routes {
									if !preflight.Match.matches(t, tc.path, http.MethodOptions) {
										continue
									}

									require.Equal(t, "merchant_service", preflight.Route.Cluster)
									require.Regexp(t, "^registration_", preflight.Name)
									require.Contains(t, preflight.FilterOverrides, corsFilter)
									preflightMatched = true
									break
								}

								require.True(t, preflightMatched, "no route-specific CORS preflight")
							}

							for _, rule := range jwt.Rules {
								if !rule.Match.matches(t, tc.path, tc.method) {
									continue
								}

								require.Nil(t, rule.Requires.AllowMissingOrFailed)
								require.Empty(t, rule.Requires.ProviderName)
								var providers []string
								for _, requirement := range rule.Requires.RequiresAny.Requirements {
									providers = append(providers, requirement.ProviderName)
								}

								if tc.access == "public" {
									require.Empty(t, providers)
								} else {
									require.ElementsMatch(t, []string{
										"identity_access_token", "merchant_scoped_identity_access_token",
									}, providers)
								}

								return
							}

							t.Fatal("no JWT rule matched")
						})
					}
				}
			}

			require.True(t, found)
		})
	}
}

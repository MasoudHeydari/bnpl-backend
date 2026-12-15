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
									Match merchantGatewayMatch `yaml:"match"`
									Route struct {
										Cluster string `yaml:"cluster"`
									} `yaml:"route"`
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
		{http.MethodGet, "/api/v1/merchant/participations", true},
		{http.MethodPost, "/api/v1/merchant/participations", true},
		{http.MethodGet, "/api/v1/merchant/participations/fixture", true},
		{http.MethodGet, "/api/v1/merchant/financingeligibilities", true},
		{http.MethodPost, "/api/v1/merchant/financingeligibilities", true},
		{http.MethodGet, "/api/v1/merchant/purchasechanneleligibilities", true},
		{http.MethodPost, "/api/v1/merchant/purchasechanneleligibilities", true},
		{http.MethodGet, "/api/v1/merchant/outlets/fixture/terminal", true},
		{http.MethodPost, "/api/v1/merchant/outlets/fixture/terminal", true},
		{http.MethodGet, "/api/v1/payment/links/fixture", false},
		{http.MethodGet, "/api/v1/payment/links/checkout/sessions/fixture", true},
		{http.MethodPut, "/api/v1/payment/links/checkout/sessions/fixture/selection", true},
		{http.MethodPost, "/api/v1/payment/links/checkout/sessions/fixture/confirm", true},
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
		{"deploy/gateway/local/envoy/config.yaml", []string{publicListener, oidcListener}},
		{"deploy/gateway/hamravesh/envoy/envoy.yaml", []string{publicListener, oidcListener}},
	} {
		t.Run(configCase.path, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(moduleRoot(t), configCase.path))
			require.NoError(t, err)

			var config merchantGatewayConfig
			require.NoError(t, yaml.Unmarshal(data, &config))
			var names []string
			publicIndex := -1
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
			for _, publicHost := range manager.TypedConfig.RouteConfig.VirtualHosts {
				require.NotContains(t, publicHost.Domains, "dvers.ir")
				require.NotContains(t, publicHost.Domains, "dvers.ir:443")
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
			requestLua := lua[requestStart:]
			strip := strings.Index(requestLua, "remove_trusted_headers(headers)")
			require.GreaterOrEqual(t, strip, 0)
			require.Greater(t, strings.Index(requestLua, "if metadata == nil then"), strip)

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

package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func nodeValue(t *testing.T, n *yaml.Node) any {
	t.Helper()
	require.NotNil(t, n)
	var value any
	require.NoError(t, n.Decode(&value))
	return value
}

func renderedStatic(t *testing.T, env string) *yaml.Node {
	t.Helper()
	data, err := render("../../config", env)
	require.NoError(t, err)
	var cfg yaml.Node
	require.NoError(t, yaml.Unmarshal(data, &cfg))
	return field(cfg.Content[0], "static_resources")
}

func httpManager(listener *yaml.Node) *yaml.Node {
	return field(atFirst(field(atFirst(field(listener, "filter_chains")), "filters")), "typed_config")
}

func TestLocalOverlayKeepsCanonicalSecurityAndRouteOrder(t *testing.T) {
	prod := renderedStatic(t, "hamravesh")
	local := renderedStatic(t, "local")
	prodListeners := field(prod, "listeners")
	localListeners := field(local, "listeners")
	require.Len(t, localListeners.Content, 2)
	require.Equal(t,
		nodeValue(t, byName(prodListeners, "private_oidc_edge")),
		nodeValue(t, byName(localListeners, "private_oidc_edge")),
	)
	head := byName(localListeners, "https_listener")
	require.Equal(t, "127.0.0.1",
		pick(atFirst(field(head, "additional_addresses")), "address", "socket_address", "address").Value)
	require.Equal(t, "8443", pick(head, "address", "socket_address", "port_value").Value)

	prodHCM := httpManager(byName(prodListeners, "https_listener"))
	localHCM := httpManager(head)
	for _, name := range []string{"access_log", "local_reply_config"} {
		require.Equal(t, nodeValue(t, field(prodHCM, name)), nodeValue(t, field(localHCM, name)))
	}

	prodFilters := field(prodHCM, "http_filters")
	localFilters := field(localHCM, "http_filters")
	require.Len(t, localFilters.Content, len(prodFilters.Content))
	for i, filter := range prodFilters.Content {
		require.Equal(t, field(filter, "name").Value, field(localFilters.Content[i], "name").Value)
	}

	jwtName := "envoy.filters.http.jwt_authn"
	require.Equal(t,
		nodeValue(t, pick(byName(prodFilters, jwtName), "typed_config", "rules")),
		nodeValue(t, pick(byName(localFilters, jwtName), "typed_config", "rules")),
	)
	hosts := pick(localHCM, "route_config", "virtual_hosts")
	prodHosts := pick(prodHCM, "route_config", "virtual_hosts")
	for _, host := range []string{"bnpl_short_links", "platform_services"} {
		prodRoutes := field(byName(prodHosts, host), "routes")
		localRoutes := field(byName(hosts, host), "routes")
		remaining := localRoutes.Content
		if host == "platform_services" {
			sharedOIDC := field(byName(prodHosts, "oidc_issuer"), "routes")
			remaining = remaining[len(sharedOIDC.Content)-1:]
		}

		require.Len(t, remaining, len(prodRoutes.Content))
		for i, route := range prodRoutes.Content {
			live := remaining[i]
			for _, name := range []string{"match", "route", "direct_response", "request_headers_to_add", "request_headers_to_remove"} {
				canonical := field(route, name)
				overlay := field(live, name)
				if canonical == nil {
					require.Nil(t, overlay)
					continue
				}

				if name == "request_headers_to_add" {
					for _, entry := range overlay.Content {
						key := pick(entry, "header", "key")
						if key != nil && key.Value == "x-internal-signup-proxy-proof" {
							require.Equal(t, "merchant_service", pick(route, "route", "cluster").Value)
							proof := pick(entry, "header", "value")
							require.Equal(t, "__REQUIRED_MERCHANT_SIGNUP_PROXY_PROOF__", proof.Value)
							proof.Value = "__DPAY_GATEWAY_TRUST_PROOF__"
						}
					}
				}

				require.Equal(t, nodeValue(t, canonical), nodeValue(t, overlay))
			}
		}
	}

	clusters := field(local, "clusters")
	for _, name := range []string{"identity_oidc_pilot", "location_geography_http"} {
		cluster := byName(clusters, name)
		require.Equal(t, "STATIC", field(cluster, "type").Value)
		require.Empty(t, pick(cluster, "load_assignment", "endpoints").Content)
	}
}

func TestRenderedGatewaysOnlyStripAuthMobileNumber(t *testing.T) {
	for _, env := range []string{"local", "hamravesh"} {
		t.Run(env, func(t *testing.T) {
			cfg, err := render("../../config", env)
			require.NoError(t, err)

			text := strings.ToLower(string(cfg))
			require.NotContains(t, text, "auth_mobile_number")
			require.Equal(t, 1, strings.Count(text, "x-auth-mobile-number"))
			require.Contains(t, text, `headers:remove("x-auth-mobile-number")`)
		})
	}
}

func TestRegistrationOriginsAreScoped(t *testing.T) {
	for _, tc := range []struct {
		env     string
		origins []map[string]string
	}{
		{env: "hamravesh", origins: []map[string]string{{"exact": "https://dlend.ir"}, {"exact": "http://localhost:3000"}}},
		{env: "local", origins: []map[string]string{{"exact": "https://frontend.bnpl.test:5173"}, {"exact": "http://localhost:3000"}}},
	} {
		t.Run(tc.env, func(t *testing.T) {
			statics := renderedStatic(t, tc.env)
			listener := byName(field(statics, "listeners"), "https_listener")
			hosts := pick(httpManager(listener), "route_config", "virtual_hosts")
			routes := field(byName(hosts, "platform_services"), "routes")
			require.NotNil(t, byName(routes, "registration_phone_and_case"))
			for _, route := range routes.Content {
				name := field(route, "name")
				if name == nil || !strings.HasPrefix(name.Value, "registration_") {
					continue
				}

				cors := pick(route, "typed_per_filter_config", "envoy.filters.http.cors", "allow_origin_string_match")
				require.NotNil(t, cors)
				var origins []map[string]string
				require.NoError(t, cors.Decode(&origins))
				require.Equal(t, tc.origins, origins, name.Value)
			}
		})
	}
}

package main

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestDversOIDCHTTPSRequiresNoFlag(t *testing.T) {
	for _, env := range []string{"local", "hamravesh"} {
		t.Run(env, func(t *testing.T) {
			listeners := field(renderedStatic(t, env), "listeners")
			require.Len(t, listeners.Content, 2)
			private := byName(listeners, "private_oidc_edge")
			require.Equal(t, "127.0.0.1", pick(private, "address", "socket_address", "address").Value)
			require.Equal(t, "8081", pick(private, "address", "socket_address", "port_value").Value)

			https := pick(httpManager(byName(listeners, "https_listener")), "route_config", "virtual_hosts")
			host := byName(https, "oidc_issuer")
			if env == "local" {
				require.Nil(t, host)
				requireLocalOIDCRoutes(t, https, private, "api.bnpl.test:8443")
				return
			}

			require.Equal(t, []any{"dvers.ir", "dvers.ir:443"}, nodeValue(t, field(host, "domains")))
			require.Equal(t, true, nodeValue(t,
				pick(host, "typed_per_filter_config", "bnpl.filters.http.development_body_log", "disabled")))

			privateHost := byName(pick(httpManager(private), "route_config", "virtual_hosts"), "oidc_issuer")
			require.Equal(t, nodeValue(t, field(privateHost, "routes")), nodeValue(t, field(host, "routes")))
			platform := byName(https, "platform_services")
			fallback := byName(field(platform, "routes"), "oidc_private_only")
			require.Equal(t, "/oidc", pick(fallback, "match", "path_separated_prefix").Value)
			require.Equal(t, "404", pick(fallback, "direct_response", "status").Value)
		})
	}
}

func requireLocalOIDCRoutes(t *testing.T, hosts, private *yaml.Node, authority string) {
	t.Helper()

	platform := field(byName(hosts, "platform_services"), "routes")
	privHost := byName(pick(httpManager(private), "route_config", "virtual_hosts"), "oidc_issuer")
	canonical := field(privHost, "routes").Content
	for i, original := range canonical[:len(canonical)-1] {
		local := platform.Content[i]
		require.Equal(t, nodeValue(t, field(original, "route")), nodeValue(t, field(local, "route")))
		require.Equal(t, nodeValue(t, pick(original, "match", "path")), nodeValue(t, pick(local, "match", "path")))
		headers := pick(local, "match", "headers").Content
		require.Len(t, headers, 2)
		require.Equal(t, ":authority", field(headers[1], "name").Value)
		require.Equal(t, authority, pick(headers[1], "string_match", "exact").Value)
		require.Equal(t, true, nodeValue(t, pick(local, "typed_per_filter_config",
			"bnpl.filters.http.development_body_log", "disabled")))
	}
	require.Equal(t, "404", pick(byName(platform, "oidc_private_only"), "direct_response", "status").Value)
}

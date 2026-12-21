package main

import (
	"testing"

	"github.com/stretchr/testify/require"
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

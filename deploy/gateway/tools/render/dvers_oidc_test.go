package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestDversOIDCHTTPSOptIn(t *testing.T) {
	for _, env := range []string{"local", "hamravesh"} {
		t.Run(env, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".env")
			baseline, err := render("../../config", env)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, []byte("GATEWAY_DVERS_OIDC_ENABLED=false\n"), 0600))
			disabled, err := renderWithEnv("../../config", env, path)
			require.NoError(t, err)
			require.Equal(t, baseline, disabled)

			require.NoError(t, os.WriteFile(path, []byte("GATEWAY_DVERS_OIDC_ENABLED=true\n"), 0600))
			enabled, err := renderWithEnv("../../config", env, path)
			require.NoError(t, err)

			var cfg yaml.Node
			require.NoError(t, yaml.Unmarshal(enabled, &cfg))
			listeners := pick(cfg.Content[0], "static_resources", "listeners")
			require.Len(t, listeners.Content, 2)
			private := byName(listeners, "private_oidc_edge")
			original := field(renderedStatic(t, env), "listeners")
			require.Equal(t, nodeValue(t, byName(original, "private_oidc_edge")), nodeValue(t, private))

			https := pick(httpManager(byName(listeners, "https_listener")), "route_config", "virtual_hosts")
			host := byName(https, "oidc_issuer")
			require.Equal(t, []any{"dvers.ir", "dvers.ir:443"}, nodeValue(t, field(host, "domains")))
			require.Equal(t, true, nodeValue(t,
				pick(host, "typed_per_filter_config", "bnpl.filters.http.development_body_log", "disabled")))
			privHost := byName(pick(httpManager(private), "route_config", "virtual_hosts"), "oidc_issuer")
			require.Equal(t, nodeValue(t, field(privHost, "routes")), nodeValue(t, field(host, "routes")))
		})
	}
}

func TestDversOIDCHTTPSRejectsInvalidFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	require.NoError(t, os.WriteFile(path, []byte("GATEWAY_DVERS_OIDC_ENABLED=yes\n"), 0600))
	_, err := renderWithEnv("../../config", "local", path)
	require.ErrorContains(t, err, "GATEWAY_DVERS_OIDC_ENABLED must be true or false")
}

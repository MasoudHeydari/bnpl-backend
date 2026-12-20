package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func writeFixture(t *testing.T, path, text string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
}

func TestEnvironmentManifests(t *testing.T) {
	for _, tc := range []struct {
		name      string
		listeners int
		clusters  int
		rules     int
	}{
		{name: "hamravesh", listeners: 2, clusters: 8, rules: 48},
		{name: "local", listeners: 2, clusters: 8, rules: 48},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := "../../config"
			got, err := render(root, tc.name)
			require.NoError(t, err)
			again, err := render(root, tc.name)
			require.NoError(t, err)
			require.True(t, bytes.Equal(got, again))
			var cfg yaml.Node
			require.NoError(t, yaml.Unmarshal(got, &cfg))
			statics := field(cfg.Content[0], "static_resources")
			listeners := field(statics, "listeners")
			require.Len(t, listeners.Content, tc.listeners)
			require.Len(t, field(statics, "clusters").Content, tc.clusters)
			network := field(field(listeners.Content[0], "filter_chains").Content[0], "filters").Content[0]
			hcm := field(network, "typed_config")
			filters := field(hcm, "http_filters").Content
			require.Equal(t, "bnpl.filters.http.development_body_log", field(filters[0], "name").Value)
			bodyLua := field(field(field(filters[0], "typed_config"), "default_source_code"), "inline_string")
			require.Contains(t, bodyLua.Value, `"__DPAY_DEV_LOG_BODY_PATH__"`)
			require.Contains(t, bodyLua.Value, "handle:bodyChunks()")
			require.Equal(t, "envoy.filters.http.jwt_authn", field(filters[2], "name").Value)
			require.Len(t, field(field(filters[2], "typed_config"), "rules").Content, tc.rules)
			require.Equal(t, "envoy.filters.http.router", field(filters[len(filters)-1], "name").Value)
			lua := field(field(field(filters[3], "typed_config"), "default_source_code"), "inline_string")
			require.True(t, strings.Contains(lua.Value, "set_safe_access_log_path"))
			accessLogs := field(hcm, "access_log").Content
			require.Len(t, accessLogs, 1)
			accessLog := accessLogs[0]
			require.Equal(t, "envoy.access_loggers.stdout", field(accessLog, "name").Value)
			require.Nil(t, field(accessLog, "filter"))
			format := field(field(field(accessLog, "typed_config"), "log_format"), "json_format")
			for key, want := range map[string]string{
				"client_url":                        "%DYNAMIC_METADATA(bnpl.dev_body_log:client_url)%",
				"path":                              "%DYNAMIC_METADATA(bnpl.safe_access_log:path)%",
				"request_body":                      "%DYNAMIC_METADATA(bnpl.dev_body_log:request_body)%",
				"response_body":                     "%DYNAMIC_METADATA(bnpl.dev_body_log:response_body)%",
				"response_code_details":             "%RESPONSE_CODE_DETAILS%",
				"upstream_transport_failure_reason": "%UPSTREAM_TRANSPORT_FAILURE_REASON%",
				"upstream_host":                     "%UPSTREAM_HOST%",
				"upstream_request_attempt_count":    "%UPSTREAM_REQUEST_ATTEMPT_COUNT%",
				"access_control_request_headers":    "%REQ(ACCESS-CONTROL-REQUEST-HEADERS)%",
				"access_control_allow_origin":       "%RESP(ACCESS-CONTROL-ALLOW-ORIGIN)%",
			} {
				require.NotNil(t, field(format, key), key)
				require.Equal(t, want, field(format, key).Value, key)
			}
		})
	}
}

func TestFragmentTypesAndComposition(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "first.yaml"), "name: example\nretries: 3\nregex: '^/x/[0-9]+$'\n")
	writeFixture(t, filepath.Join(root, "second.yaml"), "enabled: true\n")
	writeFixture(t, filepath.Join(root, "one.yaml"), "- name: first\n- name: second\n")
	writeFixture(t, filepath.Join(root, "two.yaml"), "- name: third\n")
	writeFixture(t, filepath.Join(root, "duplicate.yaml"), "name: one\nname: duplicate\n")
	writeFixture(t, filepath.Join(root, "two-docs.yaml"), "name: one\n---\nname: duplicate\n")
	fs, err := os.OpenRoot(root)
	require.NoError(t, err)
	defer fs.Close()
	src := sources{root: fs}
	m, err := src.mapping([]string{"first.yaml", "second.yaml"})
	require.NoError(t, err)
	require.Equal(t, "!!int", field(m, "retries").Tag)
	require.Equal(t, "!!bool", field(m, "enabled").Tag)
	require.Equal(t, "^/x/[0-9]+$", field(m, "regex").Value)
	seq, err := src.sequence([]string{"two.yaml", "one.yaml"})
	require.NoError(t, err)
	require.Len(t, seq.Content, 3)
	require.Equal(t,
		[]string{"third", "first", "second"},
		[]string{
			field(seq.Content[0], "name").Value,
			field(seq.Content[1], "name").Value,
			field(seq.Content[2], "name").Value,
		},
	)

	for _, tc := range []struct{ file, reason string }{
		{"missing.yaml", "missing.yaml"},
		{"duplicate.yaml", "mapping key"},
		{"one.yaml", "fragment type"},
		{"../outside.yaml", "invalid fragment path"},
		{"two-docs.yaml", "one YAML document"},
	} {
		_, err := src.load(tc.file, yaml.MappingNode)
		require.ErrorContains(t, err, tc.reason)
	}

	_, err = src.mapping([]string{"first.yaml", "first.yaml"})
	require.ErrorContains(t, err, "conflicting key")
	duplicate, err := src.sequence([]string{"one.yaml", "one.yaml"})
	require.NoError(t, err)
	require.ErrorContains(t, names(duplicate), "duplicate resource")
	outside := filepath.Join(t.TempDir(), "outside.yaml")
	writeFixture(t, outside, "unsafe: true\n")
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "link.yaml")))
	_, err = src.load("link.yaml", yaml.MappingNode)
	require.ErrorContains(t, err, "link.yaml")
}

func TestUnknownManifestAndStaleArtifact(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "existing.yaml")
	writeFixture(t, path, "baseline\n")
	for _, tc := range []struct{ env, spec, reason string }{
		{"hamravesh", "unknown_option: true\n", "unknown_option"},
		{"local", "local_deployment: {unknown_option: true}\n", "unknown_option"},
		{"local", "manifest: common/gateway.yaml\n", "deployment settings"},
		{"hamravesh", "local_deployment: {}\n", "deployment settings"},
	} {
		writeFixture(t, filepath.Join(root, "environments", tc.env+".yaml"), tc.spec)
		_, err := render(root, tc.env)
		require.ErrorContains(t, err, tc.reason)
	}

	original, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "baseline\n", string(original))
	require.ErrorContains(t, output(path, []byte("new\n"), true), "stale")
	afterCheck, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, original, afterCheck)
	require.NoError(t, output(path, []byte("new\n"), false))
	require.NoError(t, output(path, []byte("new\n"), true))
}

func TestExpandFlowObjectsKeepsValuesAndScalarStyles(t *testing.T) {
	const original = `address: {socket_address: {address: identity-oidc-pilot, port_value: 8080}}
headers: [{name: ":method", string_match: {exact: GET}}]
scalar_list: [authorization, cookie]
empty: {}
inline: '{"status":"UP"}'
`
	var parsed yaml.Node
	err := yaml.Unmarshal([]byte(original), &parsed)
	require.NoError(t, err)
	expandFlowObjects(&parsed)

	var buffer bytes.Buffer
	enc := yaml.NewEncoder(&buffer)
	enc.SetIndent(2)
	err = enc.Encode(&parsed)
	require.NoError(t, err)
	err = enc.Close()
	require.NoError(t, err)

	result := buffer.String()
	require.Contains(t, result, "address:\n  socket_address:\n    address: identity-oidc-pilot\n    port_value: 8080")
	require.Contains(t, result, "headers:\n  - name:")
	require.Contains(t, result, "scalar_list: [authorization, cookie]")
	require.Contains(t, result, "empty: {}")
	require.Contains(t, result, `inline: '{"status":"UP"}'`)
	var before, after any
	err = yaml.Unmarshal([]byte(original), &before)
	require.NoError(t, err)
	err = yaml.Unmarshal(buffer.Bytes(), &after)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

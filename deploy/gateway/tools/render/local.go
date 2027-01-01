// The Local overlay reuses the canonical route and filter policy while
// adapting it to the Local HTTPS listener and upstreams.
package main

import (
	"fmt"
	"net"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

type localEndpoint struct {
	Address string `yaml:"address"`
	Port    int    `yaml:"port"`
}

type localEnvironment struct {
	PublicAddress     string                   `yaml:"public_address"`
	OIDCHost          string                   `yaml:"oidc_host"`
	PublicPort        int                      `yaml:"public_port"`
	Certificate       string                   `yaml:"certificate"`
	PrivateKey        string                   `yaml:"private_key"`
	ShortLinkHosts    []string                 `yaml:"short_link_hosts"`
	CORSOrigins       []map[string]string      `yaml:"cors_origins"`
	OnboardingOrigins []string                 `yaml:"onboarding_origins"`
	Upstreams         map[string]localEndpoint `yaml:"upstreams"`
}

func pick(m *yaml.Node, path ...string) *yaml.Node {
	for _, key := range path {
		m = field(m, key)
	}

	return m
}

func atFirst(n *yaml.Node) *yaml.Node {
	if n == nil || n.Kind != yaml.SequenceNode || len(n.Content) != 1 {
		return nil
	}

	return n.Content[0]
}

func byName(n *yaml.Node, name string) *yaml.Node {
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}

	for _, candidate := range n.Content {
		if key := field(candidate, "name"); key != nil && key.Value == name {
			return candidate
		}
	}

	return nil
}

func replaceLocal(node *yaml.Node, value any) error {
	const op = "render.replaceLocal"

	if node == nil {
		return fmt.Errorf("%s: overlay target is missing from canonical configuration", op)
	}

	if err := node.Encode(value); err != nil {
		return fmt.Errorf("%s: encode deployment value: %w", op, err)
	}

	return nil
}

func applyLocal(listeners, clusters *yaml.Node, cfg localEnvironment) error {
	const op = "render.applyLocal"

	ip := net.ParseIP(cfg.PublicAddress)
	if ip == nil || ip.To4() == nil || (!ip.IsPrivate() && cfg.PublicAddress != "127.0.0.1") ||
		cfg.PublicPort < 1 || cfg.PublicPort > 65535 || cfg.Certificate == "" || cfg.PrivateKey == "" ||
		len(cfg.CORSOrigins) == 0 || len(cfg.ShortLinkHosts) == 0 {
		return fmt.Errorf("%s: private LAN IPv4 or 127.0.0.1, TLS, development CORS and short-link hosts are required", op)
	}

	listener := byName(listeners, "https_listener")
	chain := atFirst(field(listener, "filter_chains"))
	manager := field(atFirst(field(chain, "filters")), "typed_config")
	hosts := pick(manager, "route_config", "virtual_hosts")
	tlsCert := atFirst(pick(chain, "transport_socket", "typed_config", "common_tls_context", "tls_certificates"))
	addr := pick(listener, "address", "socket_address")
	shortDomains := field(byName(hosts, "bnpl_short_links"), "domains")
	if shortDomains == nil || len(shortDomains.Content) == 0 {
		return fmt.Errorf("%s: canonical short-link host missing", op)
	}

	canonicalShort := shortDomains.Content[0].Value
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9.-]+$`).MatchString(cfg.ShortLinkHosts[0]) {
		return fmt.Errorf("%s: short-link primary host must be a lowercase DNS name", op)
	}

	lua := byName(field(manager, "http_filters"), "envoy.filters.http.lua")
	code := pick(lua, "typed_config", "default_source_code", "inline_string")
	if code == nil || !strings.Contains(code.Value, "host == "+fmt.Sprintf("%q", canonicalShort)) {
		return fmt.Errorf("%s: canonical short-link redaction label not found", op)
	}

	code.Value = strings.Replace(
		code.Value,
		"host == "+fmt.Sprintf("%q", canonicalShort),
		"host == "+fmt.Sprintf("%q", cfg.ShortLinkHosts[0]),
		1,
	)
	platform := byName(hosts, "platform_services")
	if err := localCORS(platform, cfg.CORSOrigins, cfg.OnboardingOrigins); err != nil {
		return err
	}

	if err := applyLocalOIDC(hosts, cfg.OIDCHost, cfg.PublicPort); err != nil {
		return err
	}

	// Override only the signup proof header on Merchant onboarding routes.
	for _, route := range field(platform, "routes").Content {
		headers := field(route, "request_headers_to_add")
		cluster := pick(route, "route", "cluster")
		if headers == nil || cluster == nil || cluster.Value != "merchant_service" {
			continue
		}

		for _, entry := range headers.Content {
			key := pick(entry, "header", "key")
			if key != nil && key.Value == "x-internal-signup-proxy-proof" {
				value := pick(entry, "header", "value")
				if value == nil || value.Value != "__DPAY_GATEWAY_TRUST_PROOF__" {
					return fmt.Errorf("%s: canonical Merchant signup proof missing", op)
				}

				value.Value = "__REQUIRED_MERCHANT_SIGNUP_PROXY_PROOF__"
			}
		}
	}

	for _, change := range []struct {
		node  *yaml.Node
		value any
	}{
		{field(addr, "address"), cfg.PublicAddress},
		{field(addr, "port_value"), cfg.PublicPort},
		{pick(tlsCert, "certificate_chain", "filename"), cfg.Certificate},
		{pick(tlsCert, "private_key", "filename"), cfg.PrivateKey},
		{shortDomains, cfg.ShortLinkHosts},
	} {
		if err := replaceLocal(change.node, change.value); err != nil {
			return err
		}
	}

	if cfg.PublicAddress != "127.0.0.1" {
		loopback := &yaml.Node{}
		if err := replaceLocal(loopback, []any{map[string]any{"address": socketAddress("127.0.0.1", cfg.PublicPort)}}); err != nil {
			return err
		}

		if err := insert(listener, "additional_addresses", loopback); err != nil {
			return err
		}
	}

	jwks := cfg.Upstreams["identity_jwks"]
	if jwks.Address == "" || jwks.Port == 0 {
		return fmt.Errorf("%s: Local JWKS endpoint is required", op)
	}

	if err := updateJWKSAddresses(listeners, jwks); err != nil {
		return err
	}

	if len(clusters.Content) != len(cfg.Upstreams) {
		return fmt.Errorf("%s: every canonical upstream requires an explicit Local decision", op)
	}

	for _, cluster := range clusters.Content {
		if err := applyLocalCluster(cluster, cfg.Upstreams); err != nil {
			return err
		}
	}

	return nil
}

func localCORS(host *yaml.Node, origins []map[string]string, onboardingOrigins []string) error {
	const op = "render.localCORS"

	cors := pick(host, "typed_per_filter_config", "envoy.filters.http.cors")
	if err := replaceLocal(field(cors, "allow_origin_string_match"), origins); err != nil {
		return err
	}

	routes := field(host, "routes")
	if routes == nil {
		return fmt.Errorf("%s: canonical routes missing", op)
	}

	for _, route := range routes.Content {
		cors := pick(route, "typed_per_filter_config", "envoy.filters.http.cors")
		configured := field(cors, "allow_origin_string_match")
		if configured == nil {
			continue
		}

		// Respect narrower route-specific CORS policy. Keep only the
		// intersection of each route's original entries and allowed Local origins.
		var filtered []*yaml.Node
		for _, matcher := range configured.Content {
			var entry map[string]string
			if err := matcher.Decode(&entry); err != nil {
				return fmt.Errorf("%s: decode origin matcher: %w", op, err)
			}

			for _, allowed := range origins {
				if match := entry["exact"]; match != "" && match == allowed["exact"] ||
					entry["prefix"] != "" && entry["prefix"] == allowed["prefix"] {
					filtered = append(filtered, matcher)
					break
				}
			}
		}

		if len(filtered) == 0 {
			var original []map[string]string
			if err := configured.Decode(&original); err != nil {
				return fmt.Errorf("%s: decode restricted route origins: %w", op, err)
			}

			if len(original) != 1 || original[0]["exact"] != "https://dlend.ir" ||
				(field(route, "name") == nil || !strings.HasPrefix(field(route, "name").Value, "registration_")) ||
				len(onboardingOrigins) == 0 {
				return fmt.Errorf("%s: route CORS policy has no supported Local origins", op)
			}

			localOrigins := make([]map[string]string, 0, len(onboardingOrigins))
			for _, origin := range onboardingOrigins {
				if !hasExactOrigin(origins, origin) || hasExactOrigin(localOrigins, origin) {
					return fmt.Errorf("%s: invalid exact Local registration origin %q", op, origin)
				}

				localOrigins = append(localOrigins, map[string]string{"exact": origin})
			}

			if err := replaceLocal(configured, localOrigins); err != nil {
				return err
			}

			continue
		}

		configured.Content = filtered
	}

	return nil
}

func hasExactOrigin(origins []map[string]string, expected string) bool {
	if expected == "" {
		return false
	}

	for _, origin := range origins {
		if origin["exact"] == expected {
			return true
		}
	}

	return false
}

func socketAddress(address string, port int) map[string]any {
	return map[string]any{"socket_address": map[string]any{"address": address, "port_value": port}}
}

func applyLocalCluster(cluster *yaml.Node, upstreams map[string]localEndpoint) error {
	const op = "render.applyLocalCluster"

	name := field(cluster, "name").Value
	endpoint, ok := upstreams[name]
	if !ok {
		return fmt.Errorf("%s: missing Local endpoint decision for %s", op, name)
	}

	address := pick(
		atFirst(field(atFirst(pick(cluster, "load_assignment", "endpoints")), "lb_endpoints")),
		"endpoint",
		"address",
	)
	if endpoint.Address == "" && endpoint.Port == 0 {
		// An absent Local service has no hosts. Envoy returns an ordinary
		// upstream-unavailable response without opening a connection.
		if err := replaceLocal(pick(cluster, "load_assignment", "endpoints"), []any{}); err != nil {
			return err
		}

		return replaceLocal(field(cluster, "type"), "STATIC")
	}

	ip := net.ParseIP(endpoint.Address)
	if ip == nil || (!ip.IsPrivate() && !ip.IsLoopback()) || endpoint.Port < 1 || endpoint.Port > 65535 {
		return fmt.Errorf("%s: %s needs a private or loopback IP and a valid port", op, name)
	}

	return replaceLocal(address, socketAddress(endpoint.Address, endpoint.Port))
}

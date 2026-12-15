// The local overlay changes deployment values only; routes, auth, filter
// ordering and logging are assembled once from the Hamravesh manifest.
package main

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

type localEndpoint struct {
	Address string `yaml:"address"`
	Port    int    `yaml:"port"`
}

type localEnvironment struct {
	PublicAddress    string                   `yaml:"public_address"`
	PublicPort       int                      `yaml:"public_port"`
	Certificate      string                   `yaml:"certificate"`
	PrivateKey       string                   `yaml:"private_key"`
	ShortLinkHosts   []string                 `yaml:"short_link_hosts"`
	CORSOrigins      []map[string]string      `yaml:"cors_origins"`
	OnboardingOrigin string                   `yaml:"onboarding_origin"`
	Upstreams        map[string]localEndpoint `yaml:"upstreams"`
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

func (src sources) applyLocal(listeners, clusters *yaml.Node) error {
	const op = "render.sources.applyLocal"

	node, err := src.load("environments/local.yaml", yaml.MappingNode)
	if err != nil {
		return err
	}

	var cfg localEnvironment
	if err := node.Decode(&cfg); err != nil {
		return fmt.Errorf("%s: decode local configuration: %w", op, err)
	}

	ip := net.ParseIP(cfg.PublicAddress)
	if ip == nil || !ip.IsPrivate() || cfg.PublicPort < 1 || cfg.PublicPort > 65535 ||
		cfg.Certificate == "" || cfg.PrivateKey == "" || len(cfg.CORSOrigins) == 0 || len(cfg.ShortLinkHosts) == 0 {
		return fmt.Errorf("%s: explicit private LAN address, TLS, development CORS and short-link hosts are required", op)
	}

	listener := byName(listeners, "https_listener")
	chain := atFirst(field(listener, "filter_chains"))
	manager := field(atFirst(field(chain, "filters")), "typed_config")
	hosts := pick(manager, "route_config", "virtual_hosts")
	tlsCert := atFirst(pick(chain, "transport_socket", "typed_config", "common_tls_context", "tls_certificates"))
	addr := pick(listener, "address", "socket_address")
	jwt := byName(field(manager, "http_filters"), "envoy.filters.http.jwt_authn")
	providers := pick(jwt, "typed_config", "providers")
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
	if err := localCORS(byName(hosts, "platform_services"), cfg.CORSOrigins, cfg.OnboardingOrigin); err != nil {
		return err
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

	loopback := &yaml.Node{}
	if err := replaceLocal(loopback, []any{map[string]any{"address": socketAddress("127.0.0.1", cfg.PublicPort)}}); err != nil {
		return err
	}

	if err := insert(listener, "additional_addresses", loopback); err != nil {
		return err
	}

	if providers == nil || providers.Kind != yaml.MappingNode || len(providers.Content) == 0 {
		return fmt.Errorf("%s: canonical JWT providers not found", op)
	}

	jwks := cfg.Upstreams["identity_jwks"]
	if jwks.Address == "" || jwks.Port == 0 {
		return fmt.Errorf("%s: Local JWKS endpoint is required", op)
	}

	for i := 1; i < len(providers.Content); i += 2 {
		httpURI := pick(providers.Content[i], "remote_jwks", "http_uri")
		uri := field(httpURI, "uri")
		if uri == nil {
			return fmt.Errorf("%s: canonical JWT provider must declare a JWKS URI", op)
		}

		parsed, err := url.Parse(uri.Value)
		if err != nil {
			return fmt.Errorf("%s: parse canonical JWKS URI: %w", op, err)
		}

		parsed.Host = net.JoinHostPort(jwks.Address, fmt.Sprint(jwks.Port))
		if err := replaceLocal(uri, parsed.String()); err != nil {
			return err
		}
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

func localCORS(host *yaml.Node, origins []map[string]string, onboardingOrigin string) error {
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
				!hasExactOrigin(origins, onboardingOrigin) {
				return fmt.Errorf("%s: route CORS policy has no supported Local origins", op)
			}

			if err := replaceLocal(configured, []map[string]string{{"exact": onboardingOrigin}}); err != nil {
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

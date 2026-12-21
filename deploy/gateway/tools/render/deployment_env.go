package main

import (
	"bufio"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

var endpointVariables = [...]struct{ cluster, variable string }{
	{"bnpl_backend", "GATEWAY_BNPL"},
	{"identity_service", "GATEWAY_IDENTITY"},
	{"identity_jwks", "GATEWAY_JWKS"},
	{"merchant_service", "GATEWAY_MERCHANT"},
	{"financial_service", "GATEWAY_FINANCIAL_CORE"},
	{"customer_service", "GATEWAY_CUSTOMER"},
	{"location_geography_http", "GATEWAY_LOCATION"},
	{"identity_oidc_pilot", "GATEWAY_OIDC_PILOT"},
}

var internalHostPattern = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?)*$`)

func readDeploymentEnv(path, name string) (map[string]string, error) {
	const op = "render.readDeploymentEnv"

	// Compose passes this optional runtime-only setting to the Dev entrypoint.
	allowed := map[string]bool{
		"ENVOY_DEV_LOG_BODIES":       true,
		"GATEWAY_DVERS_OIDC_ENABLED": true,
	}
	if name == "local" {
		allowed["COMPOSE_PUBLISH_HOST"] = true
		allowed["GATEWAY_PUBLIC_PORT"] = true
	}

	for _, pair := range endpointVariables {
		if name == "local" && (pair.cluster == "location_geography_http" || pair.cluster == "identity_oidc_pilot") {
			continue
		}

		allowed[pair.variable+"_HOST"] = true
		allowed[pair.variable+"_PORT"] = true
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%s: open environment settings: %w", op, err)
	}

	defer file.Close()

	out := make(map[string]string)
	lines := bufio.NewScanner(file)
	for line := 1; lines.Scan(); line++ {
		value := strings.TrimSpace(lines.Text())
		if value == "" || strings.HasPrefix(value, "#") {
			continue
		}

		key, data, ok := strings.Cut(value, "=")
		key, data = strings.TrimSpace(key), strings.TrimSpace(data)
		_, duplicate := out[key]
		if !ok || !allowed[key] || duplicate || strings.ContainsAny(data, " \t#'\"$") {
			return nil, fmt.Errorf("%s: invalid or duplicate setting on line %d", op, line)
		}

		out[key] = data
	}

	if err := lines.Err(); err != nil {
		return nil, fmt.Errorf("%s: read settings: %w", op, err)
	}

	// Explicit JWKS settings take precedence over the Identity HTTP address.
	for _, suffix := range []string{"_HOST", "_PORT"} {
		if out["GATEWAY_JWKS"+suffix] == "" {
			out["GATEWAY_JWKS"+suffix] = out["GATEWAY_IDENTITY"+suffix]
		}
	}

	return out, nil
}

func parseDeploymentPort(value, field string) (int, error) {
	const op = "render.parseDeploymentPort"

	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != value {
		return 0, fmt.Errorf("%s: %s must be a port between 1 and 65535", op, field)
	}

	return n, nil
}

func updateEndpoint(ep localEndpoint, key string, settings map[string]string) (localEndpoint, error) {
	const op = "render.updateEndpoint"

	if host := settings[key+"_HOST"]; host != "" {
		ip := net.ParseIP(host)
		if ip != nil {
			if ip.To4() == nil || (!ip.IsPrivate() && !ip.IsLoopback()) {
				return ep, fmt.Errorf("%s: %s_HOST must be an internal DNS name or private IPv4 address", op, key)
			}
		} else if !internalHostPattern.MatchString(host) ||
			(strings.Contains(host, ".") && !strings.HasSuffix(host, ".svc") && !strings.HasSuffix(host, ".svc.cluster.local")) {
			return ep, fmt.Errorf("%s: %s_HOST must be an internal DNS name or private IPv4 address", op, key)
		}

		ep.Address = host
	}

	if rawPort := settings[key+"_PORT"]; rawPort != "" {
		port, err := parseDeploymentPort(rawPort, key+"_PORT")
		if err != nil {
			return ep, err
		}

		ep.Port = port
	}

	return ep, nil
}

func applyLocalEnvironment(cfg *localEnvironment, settings map[string]string) error {
	const op = "render.applyLocalEnvironment"

	if host := settings["COMPOSE_PUBLISH_HOST"]; host != "" {
		cfg.PublicAddress = host
		if settings["GATEWAY_BNPL_HOST"] == "" {
			settings["GATEWAY_BNPL_HOST"] = host
		}
	}

	if value := settings["GATEWAY_PUBLIC_PORT"]; value != "" {
		port, err := parseDeploymentPort(value, "GATEWAY_PUBLIC_PORT")
		if err != nil {
			return err
		}

		shortLinks := make([]string, 0, len(cfg.ShortLinkHosts))
		seen := make(map[string]bool)
		for _, host := range cfg.ShortLinkHosts {
			authority, current, err := net.SplitHostPort(host)
			if err == nil && current == strconv.Itoa(cfg.PublicPort) && current != "443" {
				host = net.JoinHostPort(authority, strconv.Itoa(port))
			}

			if !seen[host] {
				seen[host] = true
				shortLinks = append(shortLinks, host)
			}
		}

		cfg.ShortLinkHosts = shortLinks
		cfg.PublicPort = port
	}

	for _, pair := range endpointVariables {
		if settings[pair.variable+"_HOST"] == "" && settings[pair.variable+"_PORT"] == "" {
			continue
		}

		baseline, ok := cfg.Upstreams[pair.cluster]
		if !ok {
			return fmt.Errorf("%s: missing Local endpoint decision for %s", op, pair.cluster)
		}

		ep, err := updateEndpoint(baseline, pair.variable, settings)
		if err != nil {
			return err
		}

		cfg.Upstreams[pair.cluster] = ep
	}

	return nil
}

func applyHamraveshEnvironment(listeners, clusters *yaml.Node, settings map[string]string) error {
	const op = "render.applyHamraveshEnvironment"

	for _, pair := range endpointVariables {
		if settings[pair.variable+"_HOST"] == "" && settings[pair.variable+"_PORT"] == "" {
			continue
		}

		cluster := byName(clusters, pair.cluster)
		address := pick(
			atFirst(field(atFirst(pick(cluster, "load_assignment", "endpoints")), "lb_endpoints")),
			"endpoint", "address",
		)
		socket := field(address, "socket_address")
		if socket == nil {
			return fmt.Errorf("%s: missing single endpoint for %s", op, pair.cluster)
		}

		var current struct {
			Address string `yaml:"address"`
			Port    int    `yaml:"port_value"`
		}
		if err := socket.Decode(&current); err != nil {
			return fmt.Errorf("%s: decode endpoint for %s: %w", op, pair.cluster, err)
		}

		ep, err := updateEndpoint(localEndpoint(current), pair.variable, settings)
		if err != nil {
			return err
		}

		if err := replaceLocal(field(socket, "address"), ep.Address); err != nil {
			return err
		}

		if err := replaceLocal(field(socket, "port_value"), ep.Port); err != nil {
			return err
		}

		if pair.cluster == "identity_jwks" {
			if err := updateJWKSAddresses(listeners, ep); err != nil {
				return err
			}
		}
	}

	return nil
}

func updateJWKSAddresses(listeners *yaml.Node, ep localEndpoint) error {
	const op = "render.updateJWKSAddresses"

	chain := atFirst(field(byName(listeners, "https_listener"), "filter_chains"))
	manager := field(atFirst(field(chain, "filters")), "typed_config")
	jwt := byName(field(manager, "http_filters"), "envoy.filters.http.jwt_authn")
	providers := pick(jwt, "typed_config", "providers")
	if providers == nil || len(providers.Content) == 0 {
		return fmt.Errorf("%s: public JWT providers missing", op)
	}

	for i := 1; i < len(providers.Content); i += 2 {
		httpURI := pick(providers.Content[i], "remote_jwks", "http_uri")
		uri := field(httpURI, "uri")
		cluster := field(httpURI, "cluster")
		if uri == nil || cluster == nil || cluster.Value != "identity_jwks" {
			return fmt.Errorf("%s: unexpected JWT JWKS provider", op)
		}

		parsed, err := url.Parse(uri.Value)
		if err != nil {
			return fmt.Errorf("%s: parse canonical JWKS URI: %w", op, err)
		}

		parsed.Host = net.JoinHostPort(ep.Address, strconv.Itoa(ep.Port))
		if err := replaceLocal(uri, parsed.String()); err != nil {
			return err
		}
	}

	return nil
}

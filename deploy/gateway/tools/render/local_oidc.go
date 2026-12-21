package main

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// applyLocalOIDC shares the existing Local API hostname with BNPL. Only
// exact Identity routes move; all other traffic follows the platform routes.
func applyLocalOIDC(hosts *yaml.Node, hostname string, port int) error {
	const op = "render.applyLocalOIDC"

	if !internalHostPattern.MatchString(hostname) || hostname != strings.ToLower(hostname) ||
		!strings.Contains(hostname, ".") || net.ParseIP(hostname) != nil {
		return fmt.Errorf("%s: a lowercase Local certificate DNS name is required", op)
	}

	authority := hostname
	if port != 443 {
		authority = net.JoinHostPort(hostname, strconv.Itoa(port))
	}

	issuer := byName(hosts, "oidc_issuer")
	source := field(issuer, "routes")
	policy := field(issuer, "typed_per_filter_config")
	platform := field(byName(hosts, "platform_services"), "routes")
	if source == nil || len(source.Content) < 2 || policy == nil || platform == nil {
		return fmt.Errorf("%s: canonical OIDC routes, logging policy or platform host missing", op)
	}

	var routes []*yaml.Node
	for _, route := range source.Content[:len(source.Content)-1] {
		headers := pick(route, "match", "headers")
		path := pick(route, "match", "path")
		cluster := pick(route, "route", "cluster")
		if headers == nil || headers.Kind != yaml.SequenceNode ||
			path == nil || !strings.HasPrefix(path.Value, "/oidc/") ||
			cluster == nil || cluster.Value != "identity_service" {
			return fmt.Errorf("%s: expected an exact OIDC route to Identity", op)
		}

		header := &yaml.Node{}
		if err := header.Encode(map[string]any{
			"name":         ":authority",
			"string_match": map[string]string{"exact": authority},
		}); err != nil {
			return err
		}

		headers.Content = append(headers.Content, header)
		if err := insert(route, "typed_per_filter_config", policy); err != nil {
			return err
		}

		routes = append(routes, route)
	}

	platform.Content = append(routes, platform.Content...)
	for i, host := range hosts.Content {
		if host == issuer {
			hosts.Content = append(hosts.Content[:i], hosts.Content[i+1:]...)
			break
		}
	}

	return nil
}

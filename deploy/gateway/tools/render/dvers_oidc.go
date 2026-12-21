package main

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// addDversOIDCHost opts the existing HTTPS listener into serving the exact
// Dvers authority and contract. It routes directly to Identity, not to the
// loopback listener, so that the private pilot remains isolated.
func (s sources) addDversOIDCHost(listeners *yaml.Node) error {
	const op = "render.sources.addDversOIDCHost"

	listener := byName(listeners, "https_listener")
	hosts := pick(atFirst(field(atFirst(field(listener, "filter_chains")), "filters")),
		"typed_config", "route_config", "virtual_hosts")
	if hosts == nil || hosts.Kind != yaml.SequenceNode {
		return fmt.Errorf("%s: missing HTTPS virtual hosts", op)
	}

	host, err := s.mapping([]string{
		"services/dvers/private-oidc-host.yaml",
		"services/dvers/https-oidc-host-policy.yaml",
	})

	if err != nil {
		return err
	}

	routes, err := s.sequence([]string{"services/dvers/private-oidc-routes.yaml"})
	if err != nil {
		return err
	}

	if err := insert(host, "routes", routes); err != nil {
		return err
	}

	hosts.Content = append(hosts.Content, host)
	return names(hosts)
}

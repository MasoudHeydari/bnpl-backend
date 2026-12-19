package main

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// addHamraveshDevRegistrationOrigin extends only the narrowly scoped public
// Merchant registration CORS policies in the Hamravesh Dev output. The shared
// fragments and Local overlay are unaffected.
func addHamraveshDevRegistrationOrigin(listeners *yaml.Node, origin string) error {
	const op = "render.addHamraveshDevRegistrationOrigin"

	if origin != "http://localhost:3000" {
		return fmt.Errorf("%s: expected the exact Hamravesh Dev frontend origin", op)
	}

	listener := byName(listeners, "https_listener")
	chain := atFirst(field(listener, "filter_chains"))
	manager := field(atFirst(field(chain, "filters")), "typed_config")
	hosts := pick(manager, "route_config", "virtual_hosts")
	routes := field(byName(hosts, "platform_services"), "routes")
	if routes == nil || routes.Kind != yaml.SequenceNode {
		return fmt.Errorf("%s: missing platform routes", op)
	}

	updated := 0
	for _, route := range routes.Content {
		name := field(route, "name")
		if name == nil || !strings.HasPrefix(name.Value, "registration_") {
			continue
		}

		cors := pick(route, "typed_per_filter_config", "envoy.filters.http.cors", "allow_origin_string_match")
		if cors == nil || cors.Kind != yaml.SequenceNode || len(cors.Content) != 1 {
			return fmt.Errorf("%s: %s has unexpected CORS origins", op, name.Value)
		}

		var original map[string]string
		err := cors.Content[0].Decode(&original)
		if err != nil {
			return fmt.Errorf("%s: decode %s origin: %w", op, name.Value, err)
		}

		if len(original) != 1 || original["exact"] != "https://dlend.ir" {
			return fmt.Errorf("%s: %s does not have the canonical exact registration origin", op, name.Value)
		}

		var matcher yaml.Node
		if err := matcher.Encode(map[string]string{"exact": origin}); err != nil {
			return fmt.Errorf("%s: encode %s origin: %w", op, name.Value, err)
		}

		cors.Content = append(cors.Content, &matcher)
		updated++
	}

	if updated == 0 {
		return fmt.Errorf("%s: missing Merchant registration routes", op)
	}

	return nil
}

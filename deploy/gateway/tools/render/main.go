package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type environment struct {
	Manifest                      string            `yaml:"manifest"`
	MerchantRegistrationDevOrigin string            `yaml:"merchant_registration_dev_origin"`
	LocalDeployment               *localEnvironment `yaml:"local_deployment"`
}

type manifest struct {
	Bootstrap []string       `yaml:"bootstrap"`
	Listeners []listenerSpec `yaml:"listeners"`
	Clusters  []string       `yaml:"clusters"`
}

type listenerSpec struct {
	Base         string       `yaml:"base"`
	Manager      []string     `yaml:"manager"`
	AccessLog    string       `yaml:"access_log"`
	LocalReplies string       `yaml:"local_replies"`
	VirtualHosts []hostSpec   `yaml:"virtual_hosts"`
	Filters      []filterSpec `yaml:"filters"`
}

type hostSpec struct {
	Base   string   `yaml:"base"`
	Routes []string `yaml:"routes"`
}

type filterSpec struct {
	Base      string   `yaml:"base"`
	Providers []string `yaml:"providers"`
	Rules     []string `yaml:"rules"`
	Lua       []string `yaml:"lua"`
}

type sources struct {
	root *os.Root
}

func validateNode(n *yaml.Node) error {
	const op = "render.validateNode"

	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return fmt.Errorf("%s: anchors and aliases are not supported", op)
	}

	if n.Kind == yaml.MappingNode {
		keys := make(map[string]bool)
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode || k.Tag != "!!str" || keys[k.Value] {
				return fmt.Errorf("%s: duplicate or unsupported mapping key at line %d", op, k.Line)
			}

			keys[k.Value] = true
		}
	}

	for _, child := range n.Content {
		if err := validateNode(child); err != nil {
			return err
		}
	}

	return nil
}

func (s sources) read(name string) ([]byte, error) {
	const op = "render.sources.read"

	if !filepath.IsLocal(name) || filepath.Clean(name) != name || name == "." {
		return nil, fmt.Errorf("%s: invalid fragment path %q", op, name)
	}

	data, err := s.root.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", op, name, err)
	}

	return data, nil
}

func (s sources) load(name string, kind yaml.Kind) (*yaml.Node, error) {
	const op = "render.sources.load"

	data, err := s.read(name)
	if err != nil {
		return nil, err
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%s: %s: %w", op, name, err)
	}

	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %s: expected one YAML document", op, name)
	}

	if len(doc.Content) != 1 || doc.Content[0].Kind != kind {
		return nil, fmt.Errorf("%s: %s: unexpected YAML fragment type", op, name)
	}

	if err := validateNode(&doc); err != nil {
		return nil, fmt.Errorf("%s: %s: %w", op, name, err)
	}

	return doc.Content[0], nil
}

func field(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}

	for i := 0; i < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}

	return nil
}

func insert(mapping *yaml.Node, key string, value *yaml.Node) error {
	const op = "render.insert"

	if mapping == nil || mapping.Kind != yaml.MappingNode || value == nil || field(mapping, key) != nil {
		return fmt.Errorf("%s: missing mapping or conflicting field %q", op, key)
	}

	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
	return nil
}

// expandFlowObjects makes objects readable without changing scalar styles or
// compact scalar-only lists. A flow sequence containing an object must also
// expand; otherwise YAML would force that object back to flow style.
func expandFlowObjects(n *yaml.Node) bool {
	hasObject := n.Kind == yaml.MappingNode && len(n.Content) > 0
	for _, child := range n.Content {
		if expandFlowObjects(child) {
			hasObject = true
		}
	}

	if hasObject && (n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode) {
		n.Style &^= yaml.FlowStyle
	}

	return hasObject
}

func fresh(kind yaml.Kind) *yaml.Node {
	return &yaml.Node{Kind: kind}
}

func (s sources) mapping(paths []string) (*yaml.Node, error) {
	const op = "render.sources.mapping"

	if len(paths) == 0 {
		return nil, fmt.Errorf("%s: missing mapping fragments", op)
	}

	out := fresh(yaml.MappingNode)
	for _, path := range paths {
		n, err := s.load(path, yaml.MappingNode)
		if err != nil {
			return nil, err
		}

		for i := 0; i < len(n.Content); i += 2 {
			key := n.Content[i]
			if field(out, key.Value) != nil {
				return nil, fmt.Errorf("%s: %s: conflicting key %q", op, path, key.Value)
			}

			out.Content = append(out.Content, key, n.Content[i+1])
		}
	}

	return out, nil
}

func (s sources) sequence(paths []string) (*yaml.Node, error) {
	const op = "render.sources.sequence"

	if len(paths) == 0 {
		return nil, fmt.Errorf("%s: missing sequence fragments", op)
	}

	out := fresh(yaml.SequenceNode)
	for _, path := range paths {
		n, err := s.load(path, yaml.SequenceNode)
		if err != nil {
			return nil, err
		}

		out.Content = append(out.Content, n.Content...)
	}

	return out, nil
}

func (s sources) mount(parent *yaml.Node, key, path string, kind yaml.Kind) error {
	if path == "" {
		return nil
	}

	n, err := s.load(path, kind)
	if err != nil {
		return err
	}

	return insert(parent, key, n)
}

func names(sequence *yaml.Node) error {
	const op = "render.names"

	seen := make(map[string]bool)
	for _, item := range sequence.Content {
		n := field(item, "name")
		if n == nil || n.Tag != "!!str" || n.Value == "" || seen[n.Value] {
			return fmt.Errorf("%s: missing or duplicate resource name", op)
		}

		seen[n.Value] = true
	}

	return nil
}

func (s sources) filter(spec filterSpec) (*yaml.Node, error) {
	const op = "render.sources.filter"

	n, err := s.load(spec.Base, yaml.MappingNode)
	if err != nil {
		return nil, err
	}

	typed := field(n, "typed_config")
	name := field(n, "name")
	if name == nil {
		return nil, fmt.Errorf("%s: %s: missing filter name", op, spec.Base)
	}

	switch name.Value {
	case "envoy.filters.http.jwt_authn":
		if len(spec.Lua) != 0 {
			return nil, fmt.Errorf("%s: %s: unexpected Lua fragments", op, spec.Base)
		}

		providers, err := s.mapping(spec.Providers)
		if err != nil {
			return nil, err
		}

		rules, err := s.sequence(spec.Rules)
		if err != nil {
			return nil, err
		}

		if err := insert(typed, "providers", providers); err != nil {
			return nil, err
		}

		if err := insert(typed, "rules", rules); err != nil {
			return nil, err
		}

	case "envoy.filters.http.lua", "bnpl.filters.http.development_body_log":
		if len(spec.Lua) == 0 || len(spec.Providers)+len(spec.Rules) != 0 {
			return nil, fmt.Errorf("%s: %s: invalid Lua composition", op, spec.Base)
		}

		var code bytes.Buffer
		for _, path := range spec.Lua {
			data, err := s.read(path)
			if err != nil {
				return nil, err
			}

			code.Write(data)
		}

		slot := field(typed, "default_source_code")
		if err := insert(slot, "inline_string", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.LiteralStyle, Value: code.String()}); err != nil {
			return nil, err
		}

	default:
		if len(spec.Providers)+len(spec.Rules)+len(spec.Lua) != 0 {
			return nil, fmt.Errorf("%s: %s: unexpected filter fragments", op, spec.Base)
		}
	}

	return n, nil
}

func (s sources) listener(spec listenerSpec) (*yaml.Node, error) {
	const op = "render.sources.listener"

	listener, err := s.load(spec.Base, yaml.MappingNode)
	if err != nil {
		return nil, err
	}

	manager, err := s.mapping(spec.Manager)
	if err != nil {
		return nil, err
	}

	hosts := fresh(yaml.SequenceNode)
	for _, v := range spec.VirtualHosts {
		base, err := s.load(v.Base, yaml.MappingNode)
		if err != nil {
			return nil, err
		}

		routes, err := s.sequence(v.Routes)
		if err != nil {
			return nil, err
		}

		if err := insert(base, "routes", routes); err != nil {
			return nil, err
		}

		hosts.Content = append(hosts.Content, base)
	}

	if len(hosts.Content) == 0 {
		return nil, fmt.Errorf("%s: %s: missing virtual hosts", op, spec.Base)
	}

	if err := names(hosts); err != nil {
		return nil, err
	}

	if err := insert(field(manager, "route_config"), "virtual_hosts", hosts); err != nil {
		return nil, err
	}

	filters := fresh(yaml.SequenceNode)
	for _, spec := range spec.Filters {
		filter, err := s.filter(spec)
		if err != nil {
			return nil, err
		}

		filters.Content = append(filters.Content, filter)
	}

	if len(filters.Content) == 0 {
		return nil, fmt.Errorf("%s: %s: missing HTTP filters", op, spec.Base)
	}

	if err := names(filters); err != nil {
		return nil, err
	}

	if err := insert(manager, "http_filters", filters); err != nil {
		return nil, err
	}

	if field(manager, "access_log") != nil {
		return nil, fmt.Errorf("%s: %s: unmanaged access logger", op, spec.Base)
	}

	switch valName := field(listener, "name"); {
	case valName == nil:
		return nil, fmt.Errorf("%s: %s: missing listener name", op, spec.Base)

	case valName.Value == "https_listener" && spec.AccessLog != "common/logging/access-log.yaml":
		return nil, fmt.Errorf("%s: %s: public listener must use shared access logging", op, spec.Base)

	case valName.Value == "private_oidc_edge" && spec.AccessLog != "":
		return nil, fmt.Errorf("%s: %s: private OIDC listener must not log access", op, spec.Base)
	}

	if err := s.mount(manager, "access_log", spec.AccessLog, yaml.SequenceNode); err != nil {
		return nil, err
	}

	if err := s.mount(manager, "local_reply_config", spec.LocalReplies, yaml.MappingNode); err != nil {
		return nil, err
	}

	chains := field(listener, "filter_chains")
	if chains == nil || len(chains.Content) != 1 {
		return nil, fmt.Errorf("%s: %s: expected one filter chain", op, spec.Base)
	}

	networkFilters := field(chains.Content[0], "filters")
	if networkFilters == nil || len(networkFilters.Content) != 1 {
		return nil, fmt.Errorf("%s: %s: expected one network filter", op, spec.Base)
	}

	network := networkFilters.Content[0]
	if name := field(network, "name"); name == nil || name.Value != "envoy.filters.network.http_connection_manager" {
		return nil, fmt.Errorf("%s: %s: expected HTTP connection manager", op, spec.Base)
	}

	if err := insert(network, "typed_config", manager); err != nil {
		return nil, err
	}

	return listener, nil
}

func (src sources) decodeMapping(path string, target any) error {
	const op = "render.sources.decodeMapping"

	if _, err := src.load(path, yaml.MappingNode); err != nil {
		return err
	}

	data, err := src.read(path)
	if err != nil {
		return err
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(target); err != nil {
		return fmt.Errorf("%s: %s: %w", op, path, err)
	}

	return nil
}

func render(root, name string) ([]byte, error) {
	return renderWithEnv(root, name, "")
}

func renderWithEnv(root, name, envFile string) ([]byte, error) {
	const op = "render.renderWithEnv"

	if name != "hamravesh" && name != "local" {
		return nil, fmt.Errorf("%s: unsupported environment %q", op, name)
	}

	fs, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("%s: open configuration root: %w", op, err)
	}

	defer fs.Close()

	src := sources{root: fs}
	path := "environments/" + name + ".yaml"
	var cfg environment
	if err := src.decodeMapping(path, &cfg); err != nil {
		return nil, err
	}

	if (name == "local") != (cfg.LocalDeployment != nil) ||
		(name == "local" && cfg.MerchantRegistrationDevOrigin != "") {
		return nil, fmt.Errorf("%s: %s: deployment settings do not match environment", op, path)
	}

	var spec manifest
	if err := src.decodeMapping(cfg.Manifest, &spec); err != nil {
		return nil, err
	}

	base, err := src.mapping(spec.Bootstrap)
	if err != nil {
		return nil, err
	}

	listeners := fresh(yaml.SequenceNode)
	for _, item := range spec.Listeners {
		node, err := src.listener(item)
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %w", op, item.Base, err)
		}

		listeners.Content = append(listeners.Content, node)
	}

	if len(listeners.Content) == 0 {
		return nil, fmt.Errorf("%s: %s: missing listeners", op, path)
	}

	if err := names(listeners); err != nil {
		return nil, err
	}

	clusters, err := src.sequence(spec.Clusters)
	if err != nil {
		return nil, err
	}

	if err := names(clusters); err != nil {
		return nil, err
	}

	var settings map[string]string
	if envFile != "" {
		settings, err = readDeploymentEnv(envFile, name)
		if err != nil {
			return nil, err
		}
	}

	if cfg.LocalDeployment != nil {
		if err := applyLocalEnvironment(cfg.LocalDeployment, settings); err != nil {
			return nil, err
		}

		if err := applyLocal(listeners, clusters, *cfg.LocalDeployment); err != nil {
			return nil, err
		}
	} else if cfg.MerchantRegistrationDevOrigin != "" {
		if err := addHamraveshDevRegistrationOrigin(listeners, cfg.MerchantRegistrationDevOrigin); err != nil {
			return nil, err
		}
	}

	if cfg.LocalDeployment == nil {
		if err := applyHamraveshEnvironment(listeners, clusters, settings); err != nil {
			return nil, err
		}
	}

	switch value := settings["GATEWAY_DVERS_OIDC_ENABLED"]; value {
	case "", "false":
	case "true":
		if err := src.addDversOIDCHost(listeners); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("%s: GATEWAY_DVERS_OIDC_ENABLED must be true or false", op)
	}

	statically := fresh(yaml.MappingNode)
	if err := insert(statically, "listeners", listeners); err != nil {
		return nil, err
	}

	if err := insert(statically, "clusters", clusters); err != nil {
		return nil, err
	}

	if err := insert(base, "static_resources", statically); err != nil {
		return nil, err
	}

	expandFlowObjects(base)

	var output bytes.Buffer
	fmt.Fprintf(&output, "# Code generated for Envoy (%s); DO NOT EDIT.\n# Regenerate with make -C deploy/gateway render-%s.\n", name, name)
	enc := yaml.NewEncoder(&output)
	enc.SetIndent(2)
	if err := enc.Encode(base); err != nil {
		return nil, fmt.Errorf("%s: encode Envoy configuration: %w", op, err)
	}

	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("%s: close encoder: %w", op, err)
	}

	return output.Bytes(), nil
}

func output(path string, value []byte, check bool) error {
	const op = "render.output"

	if check {
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("%s: %s: %w", op, path, err)
		}

		if !bytes.Equal(value, data) {
			return fmt.Errorf("%s: stale generated file %s", op, path)
		}

		return nil
	}

	f, err := os.CreateTemp(filepath.Dir(path), ".envoy-render-*")
	if err != nil {
		return fmt.Errorf("%s: create temporary output: %w", op, err)
	}

	defer os.Remove(f.Name())
	if _, err := f.Write(value); err != nil {
		_ = f.Close()
		return fmt.Errorf("%s: write temporary output: %w", op, err)
	}

	if err := f.Chmod(0o644); err != nil {
		_ = f.Close()
		return fmt.Errorf("%s: set output permissions: %w", op, err)
	}

	if err := f.Close(); err != nil {
		return fmt.Errorf("%s: close temporary output: %w", op, err)
	}

	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("%s: replace output: %w", op, err)
	}

	return nil
}

func main() {
	root := flag.String("root", "deploy/gateway/config", "configuration source directory")
	name := flag.String("env", "", "environment: hamravesh or local")
	path := flag.String("out", "", "standalone Envoy YAML output")
	check := flag.Bool("check", false, "compare without writing")
	envFile := flag.String("env-file", "", "optional non-secret deployment settings")
	flag.Parse()

	if *path == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}

	data, err := renderWithEnv(*root, *name, *envFile)
	if err == nil {
		err = output(*path, data, *check)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

//go:build development

package fakereply

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"

	_ "google.golang.org/genproto/googleapis/rpc/errdetails" // Register standard Any detail types.
	statuspb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/anypb"
	"gopkg.in/yaml.v3"
)

type document struct {
	Version  int                        `yaml:"version"`
	Services map[string]serviceDocument `yaml:"services"`
}

type serviceDocument struct {
	Methods map[string]methodDocument `yaml:"methods"`
}

type methodDocument struct {
	Rules     []ruleDocument `yaml:"rules"`
	Otherwise *replyDocument `yaml:"otherwise"`
}

type ruleDocument struct {
	Match    yaml.Node           `yaml:"match"`
	Response yaml.Node           `yaml:"response"`
	Error    *rpcError           `yaml:"error"`
	Simulate *simulationDocument `yaml:"simulate"`
}

type replyDocument struct {
	Response yaml.Node           `yaml:"response"`
	Error    *rpcError           `yaml:"error"`
	Simulate *simulationDocument `yaml:"simulate"`
}

type rpcError struct {
	Code    string    `yaml:"code"`
	Message string    `yaml:"message"`
	Details yaml.Node `yaml:"details"`
}

type simulationDocument struct {
	Outcome string `yaml:"outcome"`
}

// Load parses one fixture document for the supplied set of service descriptors.
func Load(path string, services ...protoreflect.ServiceDescriptor) (*Conn, error) {
	return LoadWithSimulation(path, nil, services...)
}

// LoadWithSimulation additionally permits named outcomes on designated stateful
// methods. These methods may return a configured error, but not a static response.
func LoadWithSimulation(path string, outcomes map[string][]string, services ...protoreflect.ServiceDescriptor) (*Conn, error) {
	const op = "fakereply.LoadWithSimulation"

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%s: open fixture: %w", op, err)
	}

	defer file.Close()

	return ParseWithSimulation(file, outcomes, services...)
}

// Parse parses a single YAML fixture document without simulation hooks.
func Parse(r io.Reader, services ...protoreflect.ServiceDescriptor) (*Conn, error) {
	return ParseWithSimulation(r, nil, services...)
}

// ParseWithSimulation validates rules against exact service/method descriptors.
// Outcome keys use the generated gRPC name /package.Service/Method. An empty
// slice designates a method on which only gRPC errors can be configured.
func ParseWithSimulation(r io.Reader, outcomes map[string][]string, services ...protoreflect.ServiceDescriptor) (*Conn, error) {
	const op = "fakereply.ParseWithSimulation"

	if r == nil || len(services) == 0 {
		return nil, fmt.Errorf("%s: fixture and service descriptors are required", op)
	}

	var cfg document

	if err := DecodeDocument(r, &cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	if cfg.Version != 1 || len(cfg.Services) != len(services) {
		return nil, fmt.Errorf("%s: version 1 and the exact expected services are required", op)
	}

	conn := &Conn{methods: make(map[string]method)}
	seen := make(map[protoreflect.FullName]bool)

	for _, svc := range services {
		if svc == nil || seen[svc.FullName()] {
			return nil, fmt.Errorf("%s: nil or duplicate service descriptor", op)
		}

		seen[svc.FullName()] = true
		entry, ok := cfg.Services[string(svc.FullName())]
		if !ok || len(entry.Methods) != svc.Methods().Len() {
			return nil, fmt.Errorf("%s: %s requires exactly the descriptor methods", op, svc.FullName())
		}

		for i := range svc.Methods().Len() {
			rpc := svc.Methods().Get(i)
			full := "/" + string(svc.FullName()) + "/" + string(rpc.Name())
			config, exists := entry.Methods[string(rpc.Name())]
			if !exists {
				return nil, fmt.Errorf("%s: missing method %s", op, full)
			}

			accepted, simulated := outcomes[full]
			if simulated && accepted == nil {
				accepted = []string{} // A designated method with no supported outcomes is error-only.
			}

			compiled, err := compileMethod(rpc, config, accepted)
			if err != nil {
				return nil, fmt.Errorf("%s: method %s: %w", op, full, err)
			}

			conn.methods[full] = compiled
		}
	}

	for name := range outcomes {
		if _, ok := conn.methods[name]; !ok {
			return nil, fmt.Errorf("%s: simulation references an unknown method", op)
		}
	}

	return conn, nil
}

func compileMethod(rpc protoreflect.MethodDescriptor, cfg methodDocument, outcomes []string) (method, error) {
	const op = "fakereply.compileMethod"

	if rpc.IsStreamingClient() || rpc.IsStreamingServer() {
		return method{}, fmt.Errorf("%s: streaming is not supported", op)
	}

	if cfg.Otherwise == nil {
		return method{}, fmt.Errorf("%s: otherwise is required", op)
	}

	fallback, err := compileReply(rpc.Output(), *cfg.Otherwise, outcomes)
	if err != nil {
		return method{}, fmt.Errorf("%s: otherwise: %w", op, err)
	}

	out := method{rpc: rpc, otherwise: fallback}
	for i, entry := range cfg.Rules {
		condition, err := compileMatch(rpc.Input(), entry.Match)
		if err != nil {
			return method{}, fmt.Errorf("%s: rule %d match: %w", op, i+1, err)
		}

		for j, old := range out.rules {
			if overlap(old.match, condition) {
				return method{}, fmt.Errorf("%s: rules %d and %d overlap", op, j+1, i+1)
			}
		}

		action := replyDocument{Response: entry.Response, Error: entry.Error, Simulate: entry.Simulate}
		reply, err := compileReply(rpc.Output(), action, outcomes)
		if err != nil {
			return method{}, fmt.Errorf("%s: rule %d: %w", op, i+1, err)
		}

		out.rules = append(out.rules, rule{match: condition, reply: reply})
	}

	return out, nil
}

func compileReply(desc protoreflect.MessageDescriptor, cfg replyDocument, outcomes []string) (result, error) {
	const op = "fakereply.compileReply"

	hasResponse := cfg.Response.Kind != 0
	if (hasResponse && (cfg.Error != nil || cfg.Simulate != nil)) ||
		(cfg.Error != nil && cfg.Simulate != nil) || (!hasResponse && cfg.Error == nil && cfg.Simulate == nil) {
		return result{}, fmt.Errorf("%s: exactly one response, error, or simulate action is required", op)
	}

	switch {
	case cfg.Simulate != nil:
		if cfg.Simulate.Outcome == "" || !slices.Contains(outcomes, cfg.Simulate.Outcome) {
			return result{}, fmt.Errorf("%s: unsupported simulation outcome", op)
		}

		return result{simulate: cfg.Simulate.Outcome}, nil

	case cfg.Error != nil:
		st, err := compileStatus(*cfg.Error)
		if err != nil {
			return result{}, err
		}

		return result{status: st}, nil

	default:
		if outcomes != nil {
			return result{}, fmt.Errorf("%s: static response not allowed on a stateful RPC", op)
		}

		if cfg.Response.Tag == "!!null" {
			return result{}, fmt.Errorf("%s: response cannot be null", op)
		}

		msg := dynamicpb.NewMessage(desc)
		if err := parseProto(cfg.Response, msg); err != nil {
			return result{}, err
		}

		data, err := proto.Marshal(msg)
		if err != nil {
			return result{}, fmt.Errorf("%s: could not encode response", op)
		}

		return result{response: data}, nil
	}
}

func compileStatus(cfg rpcError) (*status.Status, error) {
	const op = "fakereply.compileStatus"

	code := codes.Canceled
	if cfg.Code != "CANCELED" {
		if err := code.UnmarshalJSON([]byte(strconv.Quote(cfg.Code))); err != nil || code == codes.OK {
			return nil, fmt.Errorf("%s: invalid gRPC error code", op)
		}
	}

	pb := &statuspb.Status{Code: int32(code), Message: cfg.Message}
	if cfg.Details.Kind != 0 {
		if cfg.Details.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("%s: error details must be a sequence of typed protobuf documents", op)
		}

		data, ok := yamlValue(cfg.Details)
		if !ok {
			return nil, fmt.Errorf("%s: invalid error details", op)
		}

		raw, err := json.Marshal(map[string]any{"details": data})
		if err != nil {
			return nil, fmt.Errorf("%s: invalid error details", op)
		}

		details := &statuspb.Status{}
		if err := protojson.Unmarshal(raw, details); err != nil {
			return nil, fmt.Errorf("%s: invalid protobuf Any details", op)
		}

		pb.Details = details.GetDetails()
		for _, rawDetail := range pb.Details {
			detail, err := anypb.UnmarshalNew(rawDetail, proto.UnmarshalOptions{})
			if err != nil || !definedEnums(detail.ProtoReflect()) {
				return nil, fmt.Errorf("%s: invalid protobuf Any detail values", op)
			}
		}
	}

	return status.FromProto(pb), nil
}

func parseProto(node yaml.Node, target proto.Message) error {
	const op = "fakereply.parseProto"

	value, ok := yamlValue(node)
	if !ok {
		return fmt.Errorf("%s: unsupported YAML value or duplicate protobuf field", op)
	}

	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("%s: could not encode protobuf JSON", op)
	}

	if err := protojson.Unmarshal(raw, target); err != nil {
		return fmt.Errorf("%s: invalid protobuf field, type, or value for %s", op, target.ProtoReflect().Descriptor().FullName())
	}

	if !definedEnums(target.ProtoReflect()) {
		return fmt.Errorf("%s: undefined numeric enum in %s", op, target.ProtoReflect().Descriptor().FullName())
	}

	return nil
}

// yamlValue preserves JSON types and rejects duplicate/non-string mapping
// keys, custom tags, and any YAML alias or merge in a protobuf payload.
func yamlValue(node yaml.Node) (any, bool) {
	switch node.Kind {
	case yaml.MappingNode:
		out := make(map[string]any)

		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return nil, false
			}

			if _, duplicate := out[key.Value]; duplicate {
				return nil, false
			}

			v, ok := yamlValue(*node.Content[i+1])
			if !ok {
				return nil, false
			}

			out[key.Value] = v
		}

		return out, true

	case yaml.SequenceNode:
		out := make([]any, 0, len(node.Content))

		for _, child := range node.Content {
			v, ok := yamlValue(*child)
			if !ok {
				return nil, false
			}

			out = append(out, v)
		}

		return out, true

	case yaml.ScalarNode:
		switch node.Tag {
		case "!!str", "!!timestamp":
			return node.Value, true

		case "!!bool", "!!int", "!!float", "!!null":
			var out any

			err := node.Decode(&out)

			return out, err == nil
		}
	}

	return nil, false
}

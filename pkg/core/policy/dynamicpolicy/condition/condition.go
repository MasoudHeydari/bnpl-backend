// Package condition provides a bounded, typed predicate language. It does not
// execute scripts, SQL, reflection, or arbitrary field access.
package condition

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// Kind is the type of a fact exposed by a particular policy family.
type Kind string

const (
	String  Kind = "string"
	Integer Kind = "integer"
	Boolean Kind = "boolean"
)

// Value preserves integers exactly; monetary values never pass through float64.
type Value struct {
	kind   Kind
	text   string
	number int64
	flag   bool
}

func StringValue(s string) Value { return Value{kind: String, text: s} }
func IntegerValue(n int64) Value { return Value{kind: Integer, number: n} }
func BooleanValue(b bool) Value  { return Value{kind: Boolean, flag: b} }

// Expression has exactly one shape: all, any, not, or a leaf predicate.
// A nil expression is an unconditional match.
type Expression struct {
	All      []Expression    `json:"all,omitempty"`
	Any      []Expression    `json:"any,omitempty"`
	Not      *Expression     `json:"not,omitempty"`
	Field    string          `json:"field,omitempty"`
	Operator string          `json:"operator,omitempty"`
	Value    json.RawMessage `json:"value,omitempty"`
}

type predicate func(map[string]Value) (bool, error)

// Predicate is a validated immutable expression, safe for concurrent calls.
type Predicate struct{ evaluate predicate }

func (p Predicate) Match(facts map[string]Value) (bool, error) {
	if p.evaluate == nil {
		return false, fmt.Errorf("uncompiled predicate")
	}
	return p.evaluate(facts)
}

// Compile validates the complete expression, limits resource use, and resolves
// typed constants once, rather than parsing JSON in the request hot path.
func Compile(expr *Expression, fields map[string]Kind) (Predicate, error) {
	if expr == nil {
		return Predicate{func(map[string]Value) (bool, error) { return true, nil }}, nil
	}
	nodes := 0
	p, err := compile(*expr, fields, 0, &nodes)
	return Predicate{p}, err
}

func compile(e Expression, fields map[string]Kind, depth int, nodes *int) (predicate, error) {
	*nodes++
	if depth > 8 || *nodes > 128 {
		return nil, fmt.Errorf("condition complexity limit exceeded")
	}
	shapes := 0
	if e.All != nil {
		shapes++
	}
	if e.Any != nil {
		shapes++
	}
	if e.Not != nil {
		shapes++
	}
	if e.Field != "" || e.Operator != "" || len(e.Value) > 0 {
		shapes++
	}
	if shapes != 1 {
		return nil, fmt.Errorf("condition requires exactly one expression shape")
	}
	if e.Not != nil {
		child, err := compile(*e.Not, fields, depth+1, nodes)
		if err != nil {
			return nil, err
		}
		return func(f map[string]Value) (bool, error) {
			v, err := child(f)
			if err != nil {
				return false, err
			}
			return !v, nil
		}, nil
	}
	if e.All != nil || e.Any != nil {
		all := e.All != nil
		list := e.Any
		if all {
			list = e.All
		}
		if len(list) == 0 {
			return nil, fmt.Errorf("condition group cannot be empty")
		}
		children := make([]predicate, 0, len(list))
		for _, item := range list {
			p, err := compile(item, fields, depth+1, nodes)
			if err != nil {
				return nil, err
			}
			children = append(children, p)
		}
		// Evaluate every leaf so a missing fact never becomes a grant through NOT
		// or through a short-circuited branch of an OR expression.
		return func(f map[string]Value) (bool, error) {
			out := all
			for _, p := range children {
				v, err := p(f)
				if err != nil {
					return false, err
				}
				if all {
					out = out && v
				} else {
					out = out || v
				}
			}
			return out, nil
		}, nil
	}
	kind, ok := fields[e.Field]
	if !ok {
		return nil, fmt.Errorf("unknown fact %q", e.Field)
	}
	op := e.Operator
	switch op {
	case "eq", "neq", "in", "not_in":
	case "gt", "gte", "lt", "lte", "between":
		if kind != Integer {
			return nil, fmt.Errorf("operator %s requires integer fact", op)
		}
	default:
		return nil, fmt.Errorf("unknown operator %q", op)
	}
	var values []Value
	if op == "in" || op == "not_in" || op == "between" {
		var raw []json.RawMessage
		if err := json.Unmarshal(e.Value, &raw); err != nil || len(raw) == 0 || len(raw) > 100 {
			return nil, fmt.Errorf("invalid condition list")
		}
		for _, r := range raw {
			v, err := decode(kind, r)
			if err != nil {
				return nil, err
			}
			values = append(values, v)
		}
		if op == "between" && (len(values) != 2 || values[0].number > values[1].number) {
			return nil, fmt.Errorf("invalid inclusive range")
		}
	} else {
		v, err := decode(kind, e.Value)
		if err != nil {
			return nil, err
		}
		values = []Value{v}
	}
	field := e.Field
	return func(f map[string]Value) (bool, error) {
		actual, ok := f[field]
		if !ok || actual.kind != kind {
			return false, fmt.Errorf("missing or invalid fact %q", field)
		}
		v := values[0]
		switch op {
		case "eq":
			return actual == v, nil
		case "neq":
			return actual != v, nil
		case "gt":
			return actual.number > v.number, nil
		case "gte":
			return actual.number >= v.number, nil
		case "lt":
			return actual.number < v.number, nil
		case "lte":
			return actual.number <= v.number, nil
		case "between":
			return actual.number >= v.number && actual.number <= values[1].number, nil
		case "in", "not_in":
			found := false
			for _, candidate := range values {
				if candidate == actual {
					found = true
					break
				}
			}
			if op == "not_in" {
				found = !found
			}
			return found, nil
		}
		return false, fmt.Errorf("invalid compiled operator")
	}, nil
}

func decode(kind Kind, raw json.RawMessage) (Value, error) {
	switch kind {
	case String:
		var s string
		if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &s) == nil && len(s) <= 256 {
			return StringValue(s), nil
		}
	case Integer:
		n, err := strconv.ParseInt(string(raw), 10, 64)
		if err == nil {
			return IntegerValue(n), nil
		}
	case Boolean:
		if string(raw) == "true" {
			return BooleanValue(true), nil
		}
		if string(raw) == "false" {
			return BooleanValue(false), nil
		}
	}
	return Value{}, fmt.Errorf("invalid %s condition value", kind)
}

// DecodeFact parses a hypothetical fact with the same exact type rules as
// condition constants. It is not a trusted runtime fact source.
func DecodeFact(kind Kind, raw json.RawMessage) (Value, error) { return decode(kind, raw) }

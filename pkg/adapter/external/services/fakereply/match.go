//go:build development

package fakereply

import (
	"fmt"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
	"gopkg.in/yaml.v3"
)

type match map[protoreflect.FieldNumber]criterion

type criterion struct {
	field  protoreflect.FieldDescriptor
	absent bool
	nested match
	value  protoreflect.Value
}

func compileMatch(desc protoreflect.MessageDescriptor, node yaml.Node) (match, error) {
	const op = "fakereply.compileMatch"

	if node.Kind != yaml.MappingNode || len(node.Content) == 0 {
		return nil, fmt.Errorf("%s: match must specify at least one request field", op)
	}

	sample := dynamicpb.NewMessage(desc)
	if err := parseProto(node, sample); err != nil {
		return nil, err
	}

	return buildMatch(node, sample.ProtoReflect())
}

func buildMatch(node yaml.Node, sample protoreflect.Message) (match, error) {
	const op = "fakereply.buildMatch"

	out := make(match)
	fields := sample.Descriptor().Fields()

	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i].Value
		item := node.Content[i+1]
		field := fields.ByJSONName(key)
		if field == nil {
			field = fields.ByName(protoreflect.Name(key))
		}

		if field == nil {
			return nil, fmt.Errorf("%s: unknown request field", op)
		}

		if _, duplicate := out[field.Number()]; duplicate {
			return nil, fmt.Errorf("%s: duplicate spelling for %s", op, field.FullName())
		}

		test := criterion{field: field}
		switch {
		case item.Tag == "!!null":
			if !field.HasPresence() || sample.Has(field) {
				return nil, fmt.Errorf("%s: null requires an absent presence-bearing field: %s", op, field.FullName())
			}

			test.absent = true

		case partialMessage(field, item):
			sub, err := buildMatch(*item, sample.Get(field).Message())
			if err != nil {
				return nil, err
			}

			test.nested = sub

		default:
			test.value = sample.Get(field)
		}

		out[field.Number()] = test
	}

	return out, nil
}

func partialMessage(field protoreflect.FieldDescriptor, node *yaml.Node) bool {
	if field.IsList() || field.IsMap() || field.Message() == nil || node.Kind != yaml.MappingNode {
		return false
	}

	// These object-shaped well-known values do not encode normal protobuf
	// fields as object members. Treat the whole value as one criterion.
	switch field.Message().FullName() {
	case "google.protobuf.Any", "google.protobuf.Struct", "google.protobuf.Value":
		return false

	default:
		return true
	}
}

func (m match) matches(input protoreflect.Message) bool {
	for num, test := range m {
		field := input.Descriptor().Fields().ByNumber(num)
		present := input.Has(field)

		switch {
		case test.absent:
			if present {
				return false
			}

		case field.HasPresence() && !present:
			return false

		case test.nested != nil:
			if !test.nested.matches(input.Get(field).Message()) {
				return false
			}

		case !test.value.Equal(input.Get(field)):
			return false
		}
	}

	return true
}

// overlap reports whether there is some message satisfying both conjunctions.
// Fields not mentioned in a conjunction are unconstrained.
func overlap(a, b match) bool {
	for num, left := range a {
		if right, ok := b[num]; ok && !compatible(left, right) {
			return false
		}

		group := left.field.ContainingOneof()
		if group == nil || left.absent {
			continue
		}

		for other, right := range b {
			if other != num && !right.absent && right.field.ContainingOneof() == group {
				return false
			}
		}
	}

	return true
}

func compatible(a, b criterion) bool {
	if a.absent || b.absent {
		return a.absent && b.absent
	}

	if a.nested != nil && b.nested != nil {
		return overlap(a.nested, b.nested)
	}

	return a.value.Equal(b.value)
}

func definedEnums(msg protoreflect.Message) bool {
	ok := true
	msg.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		switch {
		case field.IsMap():
			value.Map().Range(func(_ protoreflect.MapKey, item protoreflect.Value) bool {
				ok = isDefined(field.MapValue(), item)

				return ok
			})

		case field.IsList():
			values := value.List()

			for i := 0; i < values.Len() && ok; i++ {
				ok = isDefined(field, values.Get(i))
			}

		default:
			ok = isDefined(field, value)
		}

		return ok
	})

	return ok
}

func isDefined(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
	if enum := field.Enum(); enum != nil {
		return enum.Values().ByNumber(value.Enum()) != nil
	}

	if field.Message() != nil {
		return definedEnums(value.Message())
	}

	return true
}

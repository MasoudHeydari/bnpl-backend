package dynamicpolicy

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

// Family is a code-owned, typed policy contract exposed to Policy Maker.
// Validate must decode the configuration strictly and validate all invariants.
// Composition is declared by the Family developer, never chosen by an Admin.
type Family struct {
	Code               string
	SchemaVersion      int
	EvaluatorVersion   string
	Schema             json.RawMessage
	Scopes             []string
	Fields             map[string]condition.Kind
	Composition        Composition
	Validate           func(json.RawMessage) error
	ImplicitConditions func(json.RawMessage) (*condition.Expression, error)
	// ClassifyEffect is required when Composition is deny_overrides.
	ClassifyEffect ClassifyEffectFn
}

// Registry is immutable after construction. A family is not exposed until its
// evaluator and its runtime integration have been reviewed.
type Registry struct{ families map[string]Family }

func NewRegistry(families ...Family) (*Registry, error) {
	r := &Registry{families: make(map[string]Family, len(families))}
	for _, f := range families {
		if f.Code == "" || f.SchemaVersion < 1 || f.EvaluatorVersion == "" || !json.Valid(f.Schema) || f.Validate == nil {
			return nil, fmt.Errorf("incomplete policy family %q", f.Code)
		}
		if err := validateComposition(f); err != nil {
			return nil, err
		}
		if _, ok := r.families[f.Code]; ok {
			return nil, fmt.Errorf("duplicate policy family %q", f.Code)
		}
		r.families[f.Code] = cloneFamily(f)
	}
	return r, nil
}
func cloneFamily(f Family) Family {
	f.Composition = NormalizeComposition(f.Composition)
	f.Scopes = append([]string(nil), f.Scopes...)
	if len(f.Scopes) == 0 {
		f.Scopes = []string{"global"}
	}
	f.Schema = append(json.RawMessage(nil), f.Schema...)
	fields := make(map[string]condition.Kind, len(f.Fields))
	for k, v := range f.Fields {
		fields[k] = v
	}
	f.Fields = fields
	return f
}
func (r *Registry) Family(code string) (Family, bool) {
	f, ok := r.families[code]
	return cloneFamily(f), ok
}
func (r *Registry) Families() []Family {
	out := make([]Family, 0, len(r.families))
	for _, f := range r.families {
		out = append(out, cloneFamily(f))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

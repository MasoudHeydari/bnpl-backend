package dynamicpolicy

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

// Family is a code-owned, typed policy contract exposed to Policy Maker.
// Validate must decode the configuration strictly and validate all invariants.
// Composition and ScopePrecedence are declared by the Family developer, never
// chosen by an Admin.
type Family struct {
	Code             string
	SchemaVersion    int
	EvaluatorVersion string
	Schema           json.RawMessage
	// Scopes lists subject types this Family admits for activation.
	Scopes []string
	// ScopePrecedence orders those scopes from highest business precedence to
	// lowest. Priority is compared only inside one scope/subject; precedence
	// decides which scope wins when several scopes match. Empty defaults to
	// Scopes order. Caller-supplied scope slice order must not change results.
	ScopePrecedence []string
	Fields          map[string]condition.Kind
	Composition     Composition
	Validate        func(json.RawMessage) error
	// Factory binds the exact persisted generation to its executable rule.
	Factory            Executable
	ImplicitConditions func(json.RawMessage) (*condition.Expression, error)
	// ClassifyEffect is required when Composition is deny_overrides.
	ClassifyEffect ClassifyEffectFn
}

// EvaluatorKey uniquely identifies one Family evaluator generation.
// Policy identity and configuration version are separate from this key.
type EvaluatorKey struct {
	Code             string
	SchemaVersion    int
	EvaluatorVersion string
}

// Registry is immutable after construction. Each Family Code has exactly one
// current evaluator used for new publishes/activations. Additional historical
// evaluators for the same Code may be registered so existing obligations keep
// resolving against the evaluator that produced them.
type Registry struct {
	current map[string]Family
	byKey   map[EvaluatorKey]Family
}

// NewRegistry registers current Family definitions. Duplicate Codes are rejected.
func NewRegistry(families ...Family) (*Registry, error) {
	return NewRegistryWithHistorical(families, nil)
}

// NewRegistryWithHistorical registers current Families plus historical evaluator
// generations. A historical entry must share Code with a current Family and must
// differ in SchemaVersion and/or EvaluatorVersion. Historical evaluators are
// never returned by Family() and therefore cannot be stamped onto new drafts.
func NewRegistryWithHistorical(current []Family, historical []Family) (*Registry, error) {
	r := &Registry{
		current: make(map[string]Family, len(current)),
		byKey:   make(map[EvaluatorKey]Family, len(current)+len(historical)),
	}

	for _, f := range current {
		if err := r.add(f, true); err != nil {
			return nil, err
		}
	}

	for _, f := range historical {
		if err := r.add(f, false); err != nil {
			return nil, err
		}
	}

	return r, nil
}

func (r *Registry) add(f Family, asCurrent bool) error {
	if f.Code == "" || f.SchemaVersion < 1 || f.EvaluatorVersion == "" || !json.Valid(f.Schema) || f.Validate == nil {
		return fmt.Errorf("incomplete policy family %q", f.Code)
	}

	if f.Factory != nil && !f.Factory.hasEvaluatorFactory() {
		return fmt.Errorf("nil executable evaluator for policy family %q", f.Code)
	}

	if err := validateComposition(f); err != nil {
		return err
	}

	cloned := cloneFamily(f)
	if err := validateScopePrecedence(cloned); err != nil {
		return err
	}

	key := EvaluatorKey{
		Code:             cloned.Code,
		SchemaVersion:    cloned.SchemaVersion,
		EvaluatorVersion: cloned.EvaluatorVersion,
	}
	if _, ok := r.byKey[key]; ok {
		return fmt.Errorf("duplicate evaluator %s schema=%d evaluator=%s", key.Code, key.SchemaVersion, key.EvaluatorVersion)
	}

	if asCurrent {
		if _, ok := r.current[cloned.Code]; ok {
			return fmt.Errorf("duplicate current policy family %q", cloned.Code)
		}

		r.current[cloned.Code] = cloned
	} else {
		if _, ok := r.current[cloned.Code]; !ok {
			return fmt.Errorf("historical evaluator for unknown current family %q", cloned.Code)
		}

		cur := r.current[cloned.Code]
		if cur.Factory == nil || cloned.Factory == nil || !cur.Factory.compatibleWith(cloned.Factory) {
			return fmt.Errorf("incompatible historical executable for policy family %q", cloned.Code)
		}

		if cur.SchemaVersion == cloned.SchemaVersion && cur.EvaluatorVersion == cloned.EvaluatorVersion {
			return fmt.Errorf("historical evaluator collides with current for family %q", cloned.Code)
		}
	}

	r.byKey[key] = cloned
	return nil
}

func validateScopePrecedence(f Family) error {
	allowed := make(map[string]bool, len(f.Scopes))
	for _, scope := range f.Scopes {
		if scope == "" {
			return fmt.Errorf("family %q has empty scope", f.Code)
		}

		if allowed[scope] {
			return fmt.Errorf("family %q has duplicate scope %q", f.Code, scope)
		}

		allowed[scope] = true
	}

	seen := make(map[string]bool, len(f.ScopePrecedence))
	for _, scope := range f.ScopePrecedence {
		if !allowed[scope] {
			return fmt.Errorf("family %q scope precedence references unsupported scope %q", f.Code, scope)
		}

		if seen[scope] {
			return fmt.Errorf("family %q has duplicate scope precedence entry %q", f.Code, scope)
		}

		seen[scope] = true
	}

	if len(f.ScopePrecedence) != len(f.Scopes) {
		return fmt.Errorf("family %q scope precedence must list every supported scope exactly once", f.Code)
	}

	return nil
}

func cloneFamily(f Family) Family {
	f.Composition = NormalizeComposition(f.Composition)
	f.Scopes = append([]string(nil), f.Scopes...)
	if len(f.Scopes) == 0 {
		f.Scopes = []string{"global"}
	}

	f.ScopePrecedence = append([]string(nil), f.ScopePrecedence...)
	if len(f.ScopePrecedence) == 0 {
		f.ScopePrecedence = append([]string(nil), f.Scopes...)
	}

	f.Schema = append(json.RawMessage(nil), f.Schema...)
	fields := make(map[string]condition.Kind, len(f.Fields))
	for k, v := range f.Fields {
		fields[k] = v
	}

	f.Fields = fields
	return f
}

// Family returns the current evaluator contract for Code. New drafts, publishes
// and activations must use this definition only.
func (r *Registry) Family(code string) (Family, bool) {
	if r == nil {
		return Family{}, false
	}

	f, ok := r.current[code]
	return cloneFamily(f), ok
}

// Evaluator resolves a specific Family+Schema+Evaluator generation for
// historical obligation replay. Unknown combinations fail closed.
func (r *Registry) Evaluator(code string, schemaVersion int, evaluatorVersion string) (Family, bool) {
	if r == nil {
		return Family{}, false
	}

	f, ok := r.byKey[EvaluatorKey{
		Code:             code,
		SchemaVersion:    schemaVersion,
		EvaluatorVersion: evaluatorVersion,
	}]
	return cloneFamily(f), ok
}

// Families returns current Family definitions ordered by Code.
func (r *Registry) Families() []Family {
	if r == nil {
		return nil
	}

	out := make([]Family, 0, len(r.current))
	for _, f := range r.current {
		out = append(out, cloneFamily(f))
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

package dynamicpolicy

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/policy"
)

// ErrEvaluatorUnavailable marks a configuration whose exact executable policy
// generation is not present in this process. Callers must fail closed.
var ErrEvaluatorUnavailable = errors.New("managed policy evaluator unavailable")

// Executable holds a typed constructor in a heterogeneous family registry.
// Only Factory may implement it; callers never handle an untyped evaluator.
type Executable interface {
	isEvaluatorFactory()
	hasEvaluatorFactory() bool
	compatibleWith(Executable) bool
}

// Factory binds immutable configuration and its reference to a versioned,
// family-specific executable. A clock location is only used by calendar
// policies; arithmetic and temporal decisions never read a system clock.
type Factory[T any] func(policy.Ref, json.RawMessage, *time.Location) (T, error)

func (Factory[T]) isEvaluatorFactory()         {}
func (f Factory[T]) hasEvaluatorFactory() bool { return f != nil }

func (Factory[T]) compatibleWith(other Executable) bool {
	_, ok := other.(Factory[T])
	return ok
}

// ConfiguredFactory adapts the common constructor that does not need a locale.
func ConfiguredFactory[T any](build func(policy.Ref, json.RawMessage) (T, error)) Factory[T] {
	return func(ref policy.Ref, raw json.RawMessage, _ *time.Location) (T, error) {
		return build(ref, raw)
	}
}

// BuildEvaluator uses the exact registered generation, never the family's
// current implementation as a fallback. T is the stable contract for a family.
func BuildEvaluator[T any](r *Registry, key EvaluatorKey, ref policy.Ref, raw json.RawMessage, location *time.Location) (T, error) {
	var zero T
	// Internal immutable lookup avoids copying JSON schemas and condition maps
	// on every policy execution.
	if r != nil {
		if f, ok := r.byKey[key]; ok {
			if factory, ok := f.Factory.(Factory[T]); ok && factory != nil {
				return factory(ref, raw, location)
			}
		}
	}

	return zero, fmt.Errorf(
		"%w: family=%s schema=%d evaluator=%s",
		ErrEvaluatorUnavailable,
		key.Code,
		key.SchemaVersion,
		key.EvaluatorVersion,
	)
}

// BuildCandidate uses the identity stamped on the selected durable assignment.
func BuildCandidate[T any](r *Registry, c Candidate, location *time.Location) (T, error) {
	key := EvaluatorKey{Code: c.Family, SchemaVersion: c.SchemaVersion, EvaluatorVersion: c.EvaluatorVersion}
	return BuildEvaluator[T](
		r,
		key,
		policy.Ref{ID: c.PolicyID, Version: c.Version},
		c.Configuration,
		location,
	)
}

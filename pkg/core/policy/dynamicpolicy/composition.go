package dynamicpolicy

import (
	"encoding/json"
	"fmt"
)

// Composition is the code-owned selection strategy for a Family. Admins cannot
// pick an arbitrary strategy; each Family declares one at registration time.
type Composition string

const (
	// CompositionFirstMatch selects the single highest-priority match. Equal
	// matching priorities fail closed with ErrConflict.
	CompositionFirstMatch Composition = "first_match"

	// CompositionCollectMatches returns every matching candidate ordered by
	// descending priority then assignment identity. Ties are allowed. Empty
	// matches fail closed with ErrNotConfigured.
	CompositionCollectMatches Composition = "collect_matches"

	// CompositionDenyOverrides evaluates every match. Any Deny effect wins;
	// otherwise the highest-priority Allow is selected (ties fail closed).
	// Families that register this strategy must supply ClassifyEffect.
	CompositionDenyOverrides Composition = "deny_overrides"
)

// Effect classifies a matching candidate for deny_overrides composition.
type Effect string

const (
	EffectAllow Effect = "allow"
	EffectDeny  Effect = "deny"
)

// ValidComposition reports whether the strategy is one of the supported contracts.
func ValidComposition(c Composition) bool {
	switch c {
	case CompositionFirstMatch, CompositionCollectMatches, CompositionDenyOverrides:
		return true
	default:
		return false
	}
}

// NormalizeComposition defaults an empty value to first_match for existing
// Family registrations. Unknown values are rejected by the Registry.
func NormalizeComposition(c Composition) Composition {
	if c == "" {
		return CompositionFirstMatch
	}
	return c
}

// ClassifyEffectFn maps a validated configuration to Allow or Deny. It is
// required for deny_overrides and must never invent a silent Allow on error.
type ClassifyEffectFn func(configuration json.RawMessage) (Effect, error)

func validateComposition(f Family) error {
	c := NormalizeComposition(f.Composition)
	if !ValidComposition(c) {
		return fmt.Errorf("unsupported composition %q for family %q", f.Composition, f.Code)
	}
	if c == CompositionDenyOverrides && f.ClassifyEffect == nil {
		return fmt.Errorf("family %q requires ClassifyEffect for deny_overrides", f.Code)
	}
	return nil
}

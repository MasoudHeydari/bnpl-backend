package model

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// ErrCreditKindAlreadyRegistered is returned when a credit kind code is
// registered twice.
var ErrCreditKindAlreadyRegistered = errors.New("credit kind already registered")

var creditKindCodePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// CreditKindDefinition describes one registered credit kind.
//
// The in-process registry mirrors the credit_kinds table seeded by the baseline
// schema. Database rows make credit_kind columns referentially safe; the
// registry decides which codes the application recognises.
//
// Registering a kind is deliberately separate from financially activating it:
//
//   - A kind may be registered with Enabled=false so schema data and Financing
//     Plans can reference it while it is not yet usable.
//   - Enabled=true means customers may be financed with the kind. A kind whose
//     RequiresEvaluatorVersion is true must only be enabled together with the
//     code registration of its Checkout Policy evaluator; otherwise no
//     decision can ever be produced for it.
//
// Adding a new kind therefore needs (1) a credit_kinds row through a reviewed
// migration, (2) RegisterCreditKind in application code, and (3) the evaluator
// registration, before Enabled is flipped to true.
type CreditKindDefinition struct {
	// Code is the persisted credit kind code.
	Code CreditKind

	// DisplayName is the human-readable product name.
	DisplayName string

	// Enabled reports whether the kind is financially active.
	Enabled bool

	// RequiresEvaluatorVersion reports whether financing under this kind needs a
	// registered Checkout Policy evaluator version.
	RequiresEvaluatorVersion bool
}

type creditKindRegistry struct {
	mu    sync.RWMutex
	kinds map[CreditKind]CreditKindDefinition
}

var creditKinds = newCreditKindRegistry()

func newCreditKindRegistry() *creditKindRegistry {
	r := &creditKindRegistry{kinds: map[CreditKind]CreditKindDefinition{}}

	// Built-ins mirror the credit_kinds seed rows in 000_schema.sql.
	r.kinds[PayInInstallmentsCreditKind] = CreditKindDefinition{
		Code:                     PayInInstallmentsCreditKind,
		DisplayName:              "Pay in installments",
		Enabled:                  true,
		RequiresEvaluatorVersion: true,
	}
	r.kinds[PayNextMonthCreditKind] = CreditKindDefinition{
		Code:                     PayNextMonthCreditKind,
		DisplayName:              "Pay next month",
		Enabled:                  true,
		RequiresEvaluatorVersion: true,
	}

	return r
}

// RegisterCreditKind adds a credit kind to the application registry.
//
// It never touches the database; the matching credit_kinds row must exist
// through a reviewed migration. See CreditKindDefinition for the activation
// contract.
func RegisterCreditKind(def CreditKindDefinition) error {
	const op = "model.RegisterCreditKind"

	if !creditKindCodePattern.MatchString(string(def.Code)) {
		return fmt.Errorf("%s: invalid credit kind code %q", op, def.Code)
	}

	if strings.TrimSpace(def.DisplayName) == "" {
		return fmt.Errorf("%s: display name is required", op)
	}

	creditKinds.mu.Lock()
	defer creditKinds.mu.Unlock()

	if _, ok := creditKinds.kinds[def.Code]; ok {
		return fmt.Errorf("%s: %w: %q", op, ErrCreditKindAlreadyRegistered, def.Code)
	}

	creditKinds.kinds[def.Code] = def

	return nil
}

// LookupCreditKind returns the registered definition for kind.
func LookupCreditKind(kind CreditKind) (CreditKindDefinition, bool) {
	creditKinds.mu.RLock()
	defer creditKinds.mu.RUnlock()

	def, ok := creditKinds.kinds[kind]

	return def, ok
}

// RegisteredCreditKinds returns every registered credit kind ordered by code.
func RegisteredCreditKinds() []CreditKindDefinition {
	creditKinds.mu.RLock()
	defer creditKinds.mu.RUnlock()

	out := make([]CreditKindDefinition, 0, len(creditKinds.kinds))
	for _, def := range creditKinds.kinds {
		out = append(out, def)
	}

	slices.SortFunc(out, func(a, b CreditKindDefinition) int {
		return strings.Compare(string(a.Code), string(b.Code))
	})

	return out
}

// IsEnabled reports whether the kind is registered and financially active.
func (k CreditKind) IsEnabled() bool {
	def, ok := LookupCreditKind(k)

	return ok && def.Enabled
}

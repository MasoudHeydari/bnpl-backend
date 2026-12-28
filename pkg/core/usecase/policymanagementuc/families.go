package policymanagementuc

import (
	"encoding/json"

	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

func (uc *UseCase) Families() []FamilyDescription {
	out := []FamilyDescription{}
	for _, f := range uc.registry.Families() {
		out = append(out, FamilyDescription{
			Code:             f.Code,
			SchemaVersion:    f.SchemaVersion,
			EvaluatorVersion: f.EvaluatorVersion,
			Schema:           f.Schema,
			Facts:            f.Fields,
			Scopes:           f.Scopes,
			ScopePrecedence:  append([]string(nil), f.ScopePrecedence...),
			Composition:      string(f.Composition),
		})
	}

	return out
}

// FamilyDescription is the UI-facing schema; no executable code is exposed.
type FamilyDescription struct {
	Code             string                    `json:"code"`
	SchemaVersion    int                       `json:"schema_version"`
	EvaluatorVersion string                    `json:"evaluator_version"`
	Schema           json.RawMessage           `json:"schema"`
	Facts            map[string]condition.Kind `json:"facts"`
	Scopes           []string                  `json:"scopes"`
	// Composition is the code-owned selection strategy declared by the family
	// (first_match, collect_matches or deny_overrides). Admins cannot change it.
	Composition string `json:"composition"`
	// ScopePrecedence is the code-owned ranking of scopes from highest to lowest.
	// Admins manage priority only inside one scope/subject.
	ScopePrecedence []string `json:"scope_precedence"`
}

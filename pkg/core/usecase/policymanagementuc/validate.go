package policymanagementuc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

// ValidateInput supports the UI's dry validation without persisting a draft.
type ValidateInput struct {
	Configuration json.RawMessage `json:"configuration"`
	Conditions    json.RawMessage `json:"conditions"`
}

// Validate checks both the family-specific schema and bounded predicate tree.
func (uc *UseCase) Validate(family string, configuration, conditions json.RawMessage) (*condition.Expression, error) {
	f, ok := uc.registry.Family(family)
	if !ok {
		return nil, cerr.InvalidArgument(fmt.Errorf("unknown policy family"))
	}

	if len(configuration) == 0 || len(configuration) > 32768 || len(conditions) > 32768 {
		return nil, cerr.InvalidArgument(fmt.Errorf("invalid policy document size"))
	}

	if err := f.Validate(configuration); err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	var expr *condition.Expression
	if len(conditions) > 0 {
		d := json.NewDecoder(bytes.NewReader(conditions))
		d.DisallowUnknownFields()
		if err := d.Decode(&expr); err != nil {
			return nil, cerr.InvalidArgument(err)
		}

		if d.Decode(new(any)) != io.EOF {
			return nil, cerr.InvalidArgument(fmt.Errorf("trailing condition data"))
		}
	}

	if _, err := dynamicpolicy.CompileConditions(f, configuration, expr); err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	return expr, nil
}

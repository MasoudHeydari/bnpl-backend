package catalog

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	initialcreditlimitv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit/v1"
	initialcreditlimitv2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit/v2"
	initialcreditlimitv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit/v3"
)

// DefaultRef returns the policy for customers without an explicit assignment.
func DefaultRef() policy.Ref { return initialcreditlimitv1.New().Ref() }

// GroupInitialLimitRef returns the initial-credit policy for the higher
// fixed-limit tier (initial-credit-limit v2) that credit allocation rules may
// reference for a group.
func GroupInitialLimitRef() policy.Ref { return initialcreditlimitv2.New().Ref() }

// MonthlyRef governs the separate pay-next-month credit capacity.
func MonthlyRef() policy.Ref { return initialcreditlimitv3.New().Ref() }

// NewRegistry constructs the immutable compiled initial-credit policy registry.
func NewRegistry() (*initialcreditlimit.Registry, error) {
	const op = "catalog.NewRegistry"

	registry, err := initialcreditlimit.NewRegistry(initialcreditlimitv1.New(), initialcreditlimitv2.New(), initialcreditlimitv3.New())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return registry, nil
}

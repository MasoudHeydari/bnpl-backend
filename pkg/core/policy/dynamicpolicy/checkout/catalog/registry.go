package catalog

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	checkoutv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
	checkoutv2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v2"
	checkoutv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v3"
)

// DefaultRef returns the checkout policy used when a subject has no explicit assignment.
func DefaultRef() policy.Ref { return checkoutv1.New().Ref() }

// ThreeInstallmentRef returns the checkout policy for the three-installment
// product (checkout v2).
func ThreeInstallmentRef() policy.Ref { return checkoutv2.New().Ref() }

// MonthlyRef identifies the separately governed next-month-credit product.
func MonthlyRef() policy.Ref { return checkoutv3.New().Ref() }

// NewRegistry constructs the immutable compiled checkout policy registry for
// the active build profile. Development builds may register additional
// cadence variants; Production keeps the reviewed default catalog only.
func NewRegistry() (*checkout.Registry, error) {
	const op = "catalog.NewRegistry"

	registry, err := checkout.NewRegistry(registeredPolicies()...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return registry, nil
}

func basePolicies() []checkout.Policy {
	return []checkout.Policy{
		checkoutv1.New(),
		checkoutv2.New(),
		checkoutv3.New(),
	}
}

//go:build development

package catalog

import (
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/fastdev"
)

func registeredPolicies() []checkout.Policy {
	return append(basePolicies(), fastdev.New())
}

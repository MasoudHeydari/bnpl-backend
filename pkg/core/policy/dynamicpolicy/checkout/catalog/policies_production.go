//go:build production

package catalog

import "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"

func registeredPolicies() []checkout.Policy {
	return basePolicies()
}

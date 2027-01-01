package policymanagementuc

import (
	"fmt"
	"regexp"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// UseCase validates configuration and commits lifecycle changes together with
// significant governance decisions. Explicit command IDs make retries safe.
type UseCase struct {
	pool      repo.Pool
	policies  repo.ManagedPolicy
	decisions repo.Decision
	clock     clock.Clock
	registry  *dynamicpolicy.Registry
}

func New(pool repo.Pool, policies repo.ManagedPolicy, decisions repo.Decision, clk clock.Clock, registry *dynamicpolicy.Registry) (*UseCase, error) {
	if pool == nil || policies == nil || decisions == nil || clk == nil || registry == nil {
		return nil, fmt.Errorf("policymanagementuc.New: all dependencies required")
	}

	return &UseCase{pool: pool, policies: policies, decisions: decisions, clock: clk, registry: registry}, nil
}

// Registry exposes the runtime policy-family definitions.
func (uc *UseCase) Registry() *dynamicpolicy.Registry { return uc.registry }

var codePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

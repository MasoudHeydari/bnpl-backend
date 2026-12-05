package merchantprovisioninguc

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	coremetrics "github.com/parstis/bnpl-backend/pkg/core/metrics"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// UseCase coordinates provisioning and durable result delivery.
type UseCase struct {
	pool            repo.Pool
	inbox           repo.Inbox
	participation   repo.MerchantParticipation
	merchantProfile repo.MerchantProfile
	client          merchant.Client
	clock           clock.Clock
	ids             identifier.Generator
	logger          log.Logger
	managedRuntime  *policymanagementuc.Runtime
	businessMetrics coremetrics.BusinessMetrics
}

// New requires all collaborators at construction.
func New(
	pool repo.Pool,
	inbox repo.Inbox,
	participation repo.MerchantParticipation,
	merchantProfile repo.MerchantProfile,
	client merchant.Client,
	clk clock.Clock,
	ids identifier.Generator,
	logger log.Logger,
	businessMetrics coremetrics.BusinessMetrics,
) (*UseCase, error) {
	const op = "merchantprovisioninguc.New"

	if pool == nil ||
		inbox == nil ||
		participation == nil ||
		merchantProfile == nil ||
		client == nil ||
		clk == nil ||
		ids == nil ||
		logger == nil {
		return nil, fmt.Errorf("%s: all dependencies are required", op)
	}

	if businessMetrics == nil {
		return nil, fmt.Errorf("%s: business metrics is required", op)
	}

	return &UseCase{
		pool:            pool,
		inbox:           inbox,
		participation:   participation,
		merchantProfile: merchantProfile,
		client:          client,
		clock:           clk,
		ids:             ids,
		logger:          logger,
		businessMetrics: businessMetrics,
	}, nil
}

// WithManagedPolicies wires the mandatory database-backed policy runtime.
// Bootstrap calls this once, before publishing the use case to workers. A
// missing business policy fails closed; there is no compiled fallback.
func (uc *UseCase) WithManagedPolicies(runtime *policymanagementuc.Runtime) error {
	const op = "merchantprovisioninguc.UseCase.WithManagedPolicies"

	if runtime == nil {
		return fmt.Errorf("%s: managed policy runtime is required", op)
	}

	uc.managedRuntime = runtime

	return nil
}

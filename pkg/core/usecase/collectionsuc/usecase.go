package collectionsuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/fingerprint"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	coremetrics "github.com/parstis/bnpl-backend/pkg/core/metrics"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// UseCase assesses collections default entry and recovery for customers.
type UseCase struct {
	managedRuntime      *policymanagementuc.Runtime
	pool                repo.Pool
	customerProfile     repo.CustomerProfile
	sharedCredit        repo.SharedCredit
	installment         repo.Installment
	decision            repo.Decision
	defaultEpisode      repo.DefaultEpisode
	customerRestriction repo.CustomerRestriction
	collectionsCase     repo.CollectionsCase
	outbox              repo.Outbox
	clock               clock.Clock
	idGenerator         identifier.Generator
	fingerprintHasher   fingerprint.Hasher
	businessMetrics     coremetrics.BusinessMetrics
	policies            *collections.Registry
	auditDestination    string
	batchSize           int
	onAssessmentFailure func(context.Context, model.CustomerID, error)
}

// New constructs a collections assessment use case.
func New(
	pool repo.Pool,
	customerProfile repo.CustomerProfile,
	installment repo.Installment,
	decision repo.Decision,
	defaultEpisode repo.DefaultEpisode,
	customerRestriction repo.CustomerRestriction,
	collectionsCase repo.CollectionsCase,
	outbox repo.Outbox,
	clk clock.Clock,
	idGenerator identifier.Generator,
	fingerprintHasher fingerprint.Hasher,
	businessMetrics coremetrics.BusinessMetrics,
	auditDestination string,
	batchSize int,
	policies *collections.Registry,
	sharedCredit repo.SharedCredit,
) (*UseCase, error) {
	const op = "collectionsuc.New"

	if policies == nil {
		return nil, fmt.Errorf("%s: collections policies are required", op)
	}

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if customerProfile == nil {
		return nil, fmt.Errorf("%s: customer profile repository is required", op)
	}

	if sharedCredit == nil {
		return nil, fmt.Errorf("%s: shared credit repository is required", op)
	}

	if installment == nil {
		return nil, fmt.Errorf("%s: installment repository is required", op)
	}

	if decision == nil {
		return nil, fmt.Errorf("%s: decision repository is required", op)
	}

	if defaultEpisode == nil {
		return nil, fmt.Errorf("%s: default episode repository is required", op)
	}

	if customerRestriction == nil {
		return nil, fmt.Errorf("%s: customer restriction repository is required", op)
	}

	if collectionsCase == nil {
		return nil, fmt.Errorf("%s: collections case repository is required", op)
	}

	if outbox == nil {
		return nil, fmt.Errorf("%s: outbox repository is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if idGenerator == nil {
		return nil, fmt.Errorf("%s: id generator is required", op)
	}

	if fingerprintHasher == nil {
		return nil, fmt.Errorf("%s: fingerprint hasher is required", op)
	}

	if businessMetrics == nil {
		return nil, fmt.Errorf("%s: business metrics is required", op)
	}

	if auditDestination == "" {
		return nil, fmt.Errorf("%s: audit destination is required", op)
	}

	if batchSize <= 0 {
		return nil, fmt.Errorf("%s: batch size must be positive", op)
	}

	return &UseCase{
		pool:                pool,
		customerProfile:     customerProfile,
		sharedCredit:        sharedCredit,
		installment:         installment,
		decision:            decision,
		defaultEpisode:      defaultEpisode,
		customerRestriction: customerRestriction,
		collectionsCase:     collectionsCase,
		outbox:              outbox,
		clock:               clk,
		idGenerator:         idGenerator,
		fingerprintHasher:   fingerprintHasher,
		businessMetrics:     businessMetrics,
		policies:            policies,
		auditDestination:    auditDestination,
		batchSize:           batchSize,
	}, nil
}

// WithAssessmentFailureObserver installs per-customer failure reporting before
// the use case starts. The observer must be safe for concurrent assessments.
func (uc *UseCase) WithAssessmentFailureObserver(observer func(context.Context, model.CustomerID, error)) *UseCase {
	uc.onAssessmentFailure = observer
	return uc
}

func (uc *UseCase) nextUUID() (uuid.UUID, error) {
	id, err := uuid.Parse(uc.idGenerator.Generate())
	if err != nil || id == uuid.Nil {
		return uuid.Nil, cerr.InternalError(fmt.Errorf("collections identifier generator returned invalid UUID"))
	}
	return id, nil
}

// WithManagedPolicies wires the mandatory shared policy runtime before serving
// requests. A nil runtime is a wiring error; methods never re-check it.
func (uc *UseCase) WithManagedPolicies(runtime *policymanagementuc.Runtime) error {
	const op = "collectionsuc.UseCase.WithManagedPolicies"

	if runtime == nil {
		return fmt.Errorf("%s: managed policy runtime is required", op)
	}

	uc.managedRuntime = runtime

	return nil
}

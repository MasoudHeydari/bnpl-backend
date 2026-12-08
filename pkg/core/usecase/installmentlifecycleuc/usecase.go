package installmentlifecycleuc

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	coremetrics "github.com/parstis/bnpl-backend/pkg/core/metrics"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// UseCase orchestrates installment lifecycle batch maintenance.
type UseCase struct {
	managedRuntime    *policymanagementuc.Runtime
	pool              repo.Pool
	installment       repo.Installment
	installmentCharge repo.InstallmentCharge
	outbox            repo.Outbox
	clock             clock.Clock
	auditDestination  string
	idGenerator       identifier.Generator
	businessMetrics   coremetrics.BusinessMetrics
	observer          Observer
	// MarkDueBatchSize is the maximum scheduled-to-due transitions per run.
	MarkDueBatchSize int
	// MarkOverdueBatchSize is the maximum due-to-overdue transitions per run.
	MarkOverdueBatchSize int
	// AssessLateFeeBatchSize is the maximum overdue installments assessed per run.
	AssessLateFeeBatchSize int
}

// New constructs an installment lifecycle use case.
func New(
	pool repo.Pool,
	installment repo.Installment,
	installmentCharge repo.InstallmentCharge,
	outbox repo.Outbox,
	clk clock.Clock,
	auditDestination string,
	idGenerator identifier.Generator,
	markDueBatchSize int,
	markOverdueBatchSize int,
	assessLateFeeBatchSize int,
	businessMetrics coremetrics.BusinessMetrics,
	observer Observer,
	managedRuntime *policymanagementuc.Runtime,
) (*UseCase, error) {
	const op = "installmentlifecycleuc.New"

	if err := managedRuntime.Validate(); err != nil {
		return nil, fmt.Errorf("%s: managed policy runtime is required: %w", op, err)
	}

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if installment == nil {
		return nil, fmt.Errorf("%s: installment repository is required", op)
	}

	if installmentCharge == nil {
		return nil, fmt.Errorf("%s: installment charge repository is required", op)
	}

	if outbox == nil {
		return nil, fmt.Errorf("%s: outbox repository is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if auditDestination == "" {
		return nil, fmt.Errorf("%s: installment lifecycle audit destination is required", op)
	}

	if idGenerator == nil {
		return nil, fmt.Errorf("%s: installment lifecycle id generator is required", op)
	}

	if markDueBatchSize <= 0 {
		return nil, fmt.Errorf("%s: installment mark due batch size must be positive", op)
	}

	if markOverdueBatchSize <= 0 {
		return nil, fmt.Errorf("%s: installment mark overdue batch size must be positive", op)
	}

	if assessLateFeeBatchSize <= 0 {
		return nil, fmt.Errorf("%s: installment assess late fee batch size must be positive", op)
	}

	if businessMetrics == nil {
		return nil, fmt.Errorf("%s: business metrics is required", op)
	}

	if observer == nil {
		return nil, fmt.Errorf("%s: observer is required", op)
	}

	return &UseCase{
		managedRuntime:         managedRuntime,
		pool:                   pool,
		installment:            installment,
		installmentCharge:      installmentCharge,
		outbox:                 outbox,
		clock:                  clk,
		auditDestination:       auditDestination,
		idGenerator:            idGenerator,
		businessMetrics:        businessMetrics,
		observer:               observer,
		MarkDueBatchSize:       markDueBatchSize,
		MarkOverdueBatchSize:   markOverdueBatchSize,
		AssessLateFeeBatchSize: assessLateFeeBatchSize,
	}, nil
}

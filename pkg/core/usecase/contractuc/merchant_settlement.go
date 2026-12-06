package contractuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
)

// MerchantSettlementPlanner assesses merchant commission and owns the
// settlement plan lifecycle around contract activation and cancellation.
// Implemented by merchantsettlementuc.UseCase.
type MerchantSettlementPlanner interface {
	// QuoteActivation assesses commission before the Financial Core
	// entitlement call. An error must abort activation (fail closed).
	QuoteActivation(ctx context.Context, contract model.Contract) (merchantsettlementuc.ActivationQuote, error)

	// RecordActivationTx persists commission and plan in the activation
	// transaction, anchored at the authoritative activation instant.
	RecordActivationTx(
		ctx context.Context,
		tx repo.Tx,
		quote merchantsettlementuc.ActivationQuote,
		activatedAt time.Time,
	) error

	// EnsureCancelableTx rejects a cancellation start while settlement is in
	// flight.
	EnsureCancelableTx(ctx context.Context, tx repo.Tx, contractID model.ContractID) error

	// CancelForContractTx cancels the unpaid settlement after Financial Core
	// accepted the contract cancellation.
	CancelForContractTx(
		ctx context.Context,
		tx repo.Tx,
		contractID model.ContractID,
	) (merchantsettlementuc.CancelOutcome, error)
}

// WithMerchantSettlement wires commission assessment and settlement planning
// into activation. Without it activation sends a zero merchant transaction
// fee and creates no plan.
func (uc *UseCase) WithMerchantSettlement(planner MerchantSettlementPlanner) error {
	const op = "contractuc.UseCase.WithMerchantSettlement"

	if planner == nil {
		return fmt.Errorf("%s: merchant settlement planner is required", op)
	}

	uc.merchantSettlement = planner

	return nil
}

// WithMerchantSettlement wires settlement cancellation into the accepted
// cancellation step. Without it the step leaves settlement untouched.
func (d *CancellationSagaDefinition) WithMerchantSettlement(planner MerchantSettlementPlanner) (*CancellationSagaDefinition, error) {
	const op = "contractuc.CancellationSagaDefinition.WithMerchantSettlement"

	if planner == nil {
		return nil, fmt.Errorf("%s: merchant settlement planner is required", op)
	}

	d.acceptedStep.merchantSettlement = planner

	return d, nil
}

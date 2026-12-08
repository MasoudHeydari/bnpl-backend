package contractuc

import (
	"context"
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

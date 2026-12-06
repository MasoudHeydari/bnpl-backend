package merchantsettlementuc

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Disabled is the activation and cancellation hook used when merchant
// settlement is not wired: it assesses no commission (zero merchant
// transaction fee), creates no plan, and never blocks cancellation.
type Disabled struct{}

// QuoteActivation returns an unassessed quote.
func (Disabled) QuoteActivation(context.Context, model.Contract) (ActivationQuote, error) {
	return ActivationQuote{}, nil
}

// RecordActivationTx records nothing.
func (Disabled) RecordActivationTx(context.Context, repo.Tx, ActivationQuote, time.Time) error {
	return nil
}

// EnsureCancelableTx never blocks cancellation.
func (Disabled) EnsureCancelableTx(context.Context, repo.Tx, model.ContractID) error {
	return nil
}

// CancelForContractTx cancels nothing.
func (Disabled) CancelForContractTx(context.Context, repo.Tx, model.ContractID) (CancelOutcome, error) {
	return CancelOutcome{}, nil
}

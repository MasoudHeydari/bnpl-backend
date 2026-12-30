package repaymentbatchuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// PaySingleForCustomer creates or replays the shared immutable collection and
// starts only its original authorized first payment. A missing Prepare receipt
// leaves a readable durable collection, not a legacy payment attempt.
func (uc *UseCase) PaySingleForCustomer(ctx context.Context, subject model.ExternalSubjectID,
	contractID model.ContractID, installmentID model.InstallmentID, channel model.PaymentChannel,
	key, provider string, urls extcollection.ReturnURLs,
) (CustomerPaymentObservation, error) {
	if provider == "" || !urls.IsComplete() {
		return CustomerPaymentObservation{}, cerr.InternalError(fmt.Errorf("repayment provider/return URL are not configured"))
	}
	row, err := uc.CreateSingleForCustomer(ctx, subject, contractID, installmentID, channel, key)
	if err != nil {
		return CustomerPaymentObservation{}, err
	}
	if row.Status.IsTerminal() || row.FinancialCollectionPaymentID == nil ||
		row.SnapshotExpiresAt == nil || !uc.now().Before(*row.SnapshotExpiresAt) {
		return uc.GetForCustomer(ctx, subject, row.ID)
	}

	// Use a server-derived key distinct from Prepare. If an earlier Start
	// already exists, preserve its exact durable parameters across config
	// changes and concurrent access through the shared batch endpoint.
	startKey := "single-collection-start:" + row.ID.String()
	if row.StartIdempotencyKey != nil {
		command, err := startCommandFromRow(row)
		if err != nil {
			return CustomerPaymentObservation{}, err
		}
		startKey, provider, urls = command.Key, command.Provider, command.URLs
	}
	if _, err := uc.StartForCustomer(ctx, subject, row.ID, startKey, provider, urls); err != nil {
		return CustomerPaymentObservation{}, err
	}
	return uc.GetForCustomer(ctx, subject, row.ID)
}

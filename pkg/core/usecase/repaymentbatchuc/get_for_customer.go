package repaymentbatchuc

import (
	"context"

	"github.com/google/uuid"

	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CustomerPaymentObservation is a read-only view of a durable batch and its
// current customer action. The optional observation comes from a read-only
// FC query and never replaces the durable BNPL accounting status.
type CustomerPaymentObservation struct {
	Batch              repo.RepaymentBatchRow
	RedirectURL        string
	SelectionID        uuid.UUID
	ProviderOutcome    extcollection.ProviderOutcome
	PostingOutcome     extcollection.PostingOutcome
	ReplacementCreated *bool
}

func (uc *UseCase) GetForCustomer(ctx context.Context, subject model.ExternalSubjectID, id uuid.UUID) (CustomerPaymentObservation, error) {
	row, err := uc.RequireCustomerBatch(ctx, subject, id)
	if err != nil {
		return CustomerPaymentObservation{}, err
	}
	out := CustomerPaymentObservation{Batch: row}
	if row.Status.IsTerminal() || row.FinancialCollectionPaymentID == nil ||
		row.SnapshotExpiresAt == nil {
		return out, nil
	}
	result, err := uc.financial.GetByID(ctx, *row.FinancialCollectionPaymentID)
	if err != nil {
		// The durable BNPL state remains readable; unavailable FC evidence
		// cannot be presented as authorization or a fresh payment link.
		return out, nil
	}
	// Re-read the local fence after the network observation without writing it.
	latest, err := uc.load(ctx, row.ID)
	if err != nil {
		return out, nil
	}
	row = latest
	out.Batch = row
	if row.Status.IsTerminal() || validateAggregateObservation(row, result) != nil {
		return out, nil
	}
	if _, err := uc.validateAndBindSnapshot(ctx, row, result); err != nil {
		return out, nil
	}
	out.ProviderOutcome = result.ProviderOutcome
	out.PostingOutcome = result.PostingOutcome
	if result.SepRetryLineage != nil {
		created := result.SepRetryLineage.ReplacementPaymentIntentID != nil &&
			result.SepRetryLineage.ReplacementPaymentAttemptID != nil
		out.ReplacementCreated = &created
	}
	// Expiry suppresses customer actions, not read-only reconciliation evidence.
	if !uc.now().Before(*row.SnapshotExpiresAt) {
		return out, nil
	}
	if result.Status == extcollection.RequiresCustomerAction && !collectionPositiveEvidence(result) {
		out.RedirectURL = result.PaymentLink
	}
	if initial, err := startCommandFromRow(row); err == nil && initial.Provider == "sep" {
		out.SelectionID = CollectionRetrySelectionID(result)
	}
	return out, nil
}

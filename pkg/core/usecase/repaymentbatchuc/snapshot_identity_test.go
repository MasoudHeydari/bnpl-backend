package repaymentbatchuc

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestCollectionSnapshotIdentityCannotFollowAggregateRevision(t *testing.T) {
	t.Parallel()

	root, id := uuid.New(), uuid.NewString()
	row := repo.RepaymentBatchRow{ID: root, FinancialCollectionPaymentID: &id, SnapshotRevision: 1}
	result := extcollection.Result{
		SourceID: root, CollectionPaymentID: id, SnapshotRevision: 1, AggregateRevision: 999,
	}
	require.NoError(t, validateCollectionSnapshotIdentity(row, result))

	for _, tc := range []struct {
		name string
		edit func(*extcollection.Result)
	}{
		{"different source", func(r *extcollection.Result) { r.SourceID = uuid.New() }},
		{"different collection", func(r *extcollection.Result) { r.CollectionPaymentID = uuid.NewString() }},
		{"empty collection", func(r *extcollection.Result) { r.CollectionPaymentID = "" }},
		{"missing snapshot revision", func(r *extcollection.Result) { r.SnapshotRevision = 0 }},
		{"changed snapshot revision", func(r *extcollection.Result) { r.SnapshotRevision = r.AggregateRevision }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := result
			tc.edit(&changed)
			require.Error(t, validateCollectionSnapshotIdentity(row, changed))
		})
	}

	// An unbound batch may accept its first matching FC snapshot, never a
	// different root, even during recovery of a lost Prepare response.
	row.FinancialCollectionPaymentID = nil
	row.SnapshotRevision = 0
	require.NoError(t, validateCollectionSnapshotIdentity(row, result))
	result.SourceID = uuid.New()
	require.Error(t, validateCollectionSnapshotIdentity(row, result))
}

func TestDurableCollectionStartCommandCannotBeRebound(t *testing.T) {
	t.Parallel()
	id := uuid.NewString()
	cmd := startCommand{
		CollectionID: id, Revision: 1, Key: "a|b", Provider: "sep",
		URLs: extcollection.ReturnURLs{Success: "https://local.test/success", Failure: "https://local.test/fail", Cancel: "https://local.test/cancel"},
	}
	body, fingerprint, err := cmd.encode()
	require.NoError(t, err)
	row := repo.RepaymentBatchRow{
		FinancialCollectionPaymentID: &id, SnapshotRevision: 1, StartIdempotencyKey: &cmd.Key,
		StartRequest: body, StartFingerprint: &fingerprint,
	}
	replayed, err := startCommandFromRow(row)
	require.NoError(t, err)
	require.Equal(t, cmd, replayed)

	for _, change := range []func(*startCommand){
		func(c *startCommand) { c.Key = "a" },
		func(c *startCommand) { c.Provider = "b|sep" },
		func(c *startCommand) { c.Revision++ },
		func(c *startCommand) { c.URLs.Success += "/other" },
		func(c *startCommand) { c.URLs.Failure += "/other" },
		func(c *startCommand) { c.URLs.Cancel += "/other" },
		func(c *startCommand) { c.CollectionID = uuid.NewString() },
	} {
		modified := cmd
		change(&modified)
		changedBody, changedFingerprint, err := modified.encode()
		require.NoError(t, err)
		require.NotEqual(t, fingerprint, changedFingerprint)
		changedRow := row
		changedRow.StartRequest = changedBody
		_, err = startCommandFromRow(changedRow)
		require.Error(t, err)
	}
}

func TestReleaseRequiresAbsenceOfAllProviderAndAccountingEvidence(t *testing.T) {
	t.Parallel()
	result := extcollection.Result{ProviderOutcome: extcollection.ProviderNotStarted, PostingOutcome: extcollection.NotPosted}
	require.True(t, collectionNeverBound(result))
	for _, change := range []func(*extcollection.Result){
		func(r *extcollection.Result) { r.ProviderOutcome = extcollection.ProviderUnknown },
		func(r *extcollection.Result) { r.ProviderOutcome = extcollection.ProviderSucceeded },
		func(r *extcollection.Result) { r.PostingOutcome = extcollection.PostingPending },
		func(r *extcollection.Result) { r.PaymentIntentID = uuid.NewString() },
		func(r *extcollection.Result) { r.PaymentAttemptID = uuid.NewString() },
		func(r *extcollection.Result) { r.PaymentSessionID = uuid.NewString() },
		func(r *extcollection.Result) { r.ReceiptFirstAccounting = &extcollection.ReceiptFirstAccounting{} },
		func(r *extcollection.Result) { r.SepRetryLineage = &extcollection.SepRetryLineage{} },
		func(r *extcollection.Result) { r.PostedAllocations = []extcollection.PostedAllocation{{}} },
	} {
		changed := result
		change(&changed)
		require.False(t, collectionNeverBound(changed))
	}
}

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

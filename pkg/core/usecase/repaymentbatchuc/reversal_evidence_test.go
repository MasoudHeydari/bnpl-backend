package repaymentbatchuc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestCollectionReversalObservationIdentity(t *testing.T) {
	at := time.Now().UTC()
	row := repo.RepaymentBatchRow{Currency: model.IRRCurrency}
	result := extcollection.Result{
		Status: extcollection.BankReversed, ProviderOutcome: extcollection.ProviderReversed,
		PostingOutcome: extcollection.ReversalPending, PaymentLink: "https://secret.invalid/token",
		BankReversals: []extcollection.BankReversalEvidence{{
			ReversalID: "opaque-reversal", PaymentAttemptID: "original-attempt",
			ProviderEvidenceReference: "opaque-provider-proof", AmountMinor: 100,
			Currency: model.IRRCurrency, ObservedAt: at, PostingOutcome: extcollection.ReversalPending,
		}},
	}
	first, err := collectionReversalObservations(row, result)
	require.NoError(t, err)
	require.Len(t, first, 2)
	require.Nil(t, first[0].ReversalID)
	require.Nil(t, first[0].IdentityFingerprint)
	require.NotContains(t, string(first[0].Evidence), result.PaymentLink)
	require.Equal(t, "opaque-reversal", *first[1].ReversalID)
	require.Contains(t, string(first[1].Evidence), "opaque-provider-proof")
	repeated, err := collectionReversalObservations(row, result)
	require.NoError(t, err)
	require.Equal(t, first, repeated)

	// Independent accounting outcome and additional evidence do not change
	// the reversal identity and never overwrite the original observation.
	result.BankReversals[0].PostingOutcome = extcollection.Reversed
	result.BankReversals[0].ProviderEvidenceReference = "more-complete-provider-proof"
	result.BankReversals[0].ProviderOccurredAt = &at
	newer, err := collectionReversalObservations(row, result)
	require.NoError(t, err)
	require.Equal(t, *first[1].IdentityFingerprint, *newer[1].IdentityFingerprint)
	require.NotEqual(t, first[1].EvidenceFingerprint, newer[1].EvidenceFingerprint)

	result.BankReversals[0].AmountMinor++
	conflict, err := collectionReversalObservations(row, result)
	require.NoError(t, err)
	require.NotEqual(t, *first[1].IdentityFingerprint, *conflict[1].IdentityFingerprint)

	result.BankReversals = nil
	statusOnly, err := collectionReversalObservations(row, result)
	require.NoError(t, err)
	require.Len(t, statusOnly, 1)
	require.Nil(t, statusOnly[0].ReversalID)
}

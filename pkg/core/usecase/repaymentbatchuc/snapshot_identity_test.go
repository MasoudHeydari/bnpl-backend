package repaymentbatchuc

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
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

func TestDurableCollectionCreateCommandCannotBeRebound(t *testing.T) {
	t.Parallel()
	obligation := recognizedPrincipalObligation()
	instructions, err := NewPrincipalFinancialInstructionsResolver().Resolve(t.Context(), []Obligation{obligation})
	require.NoError(t, err)
	plan := collectionpayment.Plan{ID: uuid.New(), CustomerID: obligation.Contract.CustomerID, ExternalCustomerID: model.ExternalCustomerID(uuid.New()), Currency: model.IRRCurrency, TotalMinor: obligation.PayableMinor, Description: "repayment", Items: []collectionpayment.Item{{
		ID: collectionpayment.ItemIDForInstallment(obligation.Installment.ID), InstallmentID: obligation.Installment.ID, ContractID: obligation.Contract.ID, CreditAccountID: obligation.CreditAccount.ID, CreditKind: obligation.CreditAccount.CreditKind, MerchantID: obligation.Merchant.ExternalMerchantID, MerchantEntitlementID: *obligation.Contract.FinancialMerchantEntitlementID,
		Components: instructions[0].Components, FundingShares: instructions[0].FundingShares,
	}}}
	cmd, err := newCreateCommand(extcollection.CreateInput{Plan: plan, IdempotencyKey: "a|b", ProviderCode: "sep", URLs: extcollection.ReturnURLs{Success: "https://local.test/success", Failure: "https://local.test/failure", Cancel: "https://local.test/cancel"}})
	require.NoError(t, err)
	body, fingerprint, err := cmd.encode()
	require.NoError(t, err)
	snapshot, err := plan.CanonicalSnapshot()
	require.NoError(t, err)
	row := repo.RepaymentBatchRow{ID: plan.ID, CustomerID: plan.CustomerID, ExternalCustomerID: plan.ExternalCustomerID, Currency: plan.Currency, TotalAmountMinor: plan.TotalMinor, IdempotencyKey: cmd.Key, Snapshot: snapshot, CreateRequest: body, CreateFingerprint: fingerprint}
	replayed, err := createCommandFromRow(row)
	require.NoError(t, err)
	require.Equal(t, cmd, replayed)
	for _, change := range []func(*createCommand){
		func(c *createCommand) { c.Key = "a" },
		func(c *createCommand) { c.Provider = "b|sep" },
		func(c *createCommand) {
			c.SnapshotSHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		},
		func(c *createCommand) { c.URLs.Success += "/other" },
		func(c *createCommand) { c.URLs.Failure += "/other" },
		func(c *createCommand) { c.URLs.Cancel += "/other" },
		func(c *createCommand) { c.BatchID = uuid.New() },
	} {
		modified := cmd
		change(&modified)
		changedBody, changedFingerprint, err := modified.encode()
		require.NoError(t, err)
		require.NotEqual(t, fingerprint, changedFingerprint)
		changedRow := row
		changedRow.CreateRequest = changedBody
		_, err = createCommandFromRow(changedRow)
		require.Error(t, err)
	}
}

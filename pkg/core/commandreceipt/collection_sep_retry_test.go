package commandreceipt

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func collectionSepRetryFixture() (CollectionSepRetryIntent, repo.RepaymentBatchRow, extcollection.Result, extcollection.SepRetryAdmission) {
	id, previousIntent, previousAttempt := uuid.NewString(), uuid.NewString(), uuid.NewString()
	fingerprint := strings.Repeat("b", 64)
	row := repo.RepaymentBatchRow{
		ID: uuid.New(), CustomerID: model.CustomerID(uuid.New()), ExternalCustomerID: model.ExternalCustomerID(uuid.New()),
		FinancialCollectionPaymentID: &id, SnapshotFingerprint: &fingerprint, SnapshotRevision: 1, TotalAmountMinor: 10000, Currency: model.IRRCurrency,
		Status: model.ReconcilingRepaymentBatchStatus,
	}
	observed := extcollection.Result{
		SourceID: row.ID, CollectionPaymentID: id, SnapshotRevision: 1, AggregateRevision: 42,
		PaymentIntentID: previousIntent, PaymentAttemptID: previousAttempt, ProviderOutcome: extcollection.ProviderUnknown,
	}
	selection := CollectionSepRetrySelectionID(row.ID, previousAttempt)
	intent := CollectionSepRetryIntent{
		BuyerSubjectID: model.ExternalSubjectID(uuid.New()), ClientKey: "explicit-command", SelectionID: selection,
		DisclosureText: CheckoutSepRetryDisclosure(model.SepRetryUnresolvedAfterWindow), SnapshotFingerprint: fingerprint,
		BatchID: row.ID, CustomerID: row.CustomerID, ExternalCustomerID: row.ExternalCustomerID,
		CollectionPaymentID: id, SnapshotRevision: row.SnapshotRevision,
		PreviousPaymentIntentID: previousIntent, PreviousPaymentAttemptID: previousAttempt,
		AmountMinor: row.TotalAmountMinor, Currency: row.Currency,
		Consent: model.SepRetryConsent{
			OperationID: CollectionSepRetryAdmissionCommandID(selection, "explicit-command"),
			Mode:        model.SepRetryUnresolvedAfterWindow, DisclosureVersion: "sep-unknown-after-window-v1",
			Confirmed: true,
		},
	}
	intent.Consent.EvidenceSHA256, _ = Fingerprint(intent)
	admission := extcollection.SepRetryAdmission{
		SepRetryAdmission: model.SepRetryAdmission{
			ID: uuid.NewString(), PreviousPaymentAttemptID: previousAttempt, AcceptedAt: time.Now().UTC(),
			Mode: intent.Consent.Mode, Status: model.SepRetryRecordedUnconsumed,
		},
		CollectionPaymentID: id, SnapshotRevision: 1, PreviousPaymentIntentID: previousIntent,
	}
	return intent, row, observed, admission
}

func TestCollectionSepRetryPredecessorIsBoundToAcceptedSnapshot(t *testing.T) {
	t.Parallel()

	intent, row, observation, _ := collectionSepRetryFixture()
	require.NoError(t, intent.ValidatePredecessor(row, observation))
	require.False(t, observation.IsAuthoritativelySettled())
	for _, tc := range []struct {
		name string
		edit func(*CollectionSepRetryIntent)
	}{
		{"owner", func(i *CollectionSepRetryIntent) { i.CustomerID = model.CustomerID(uuid.New()) }},
		{"external customer", func(i *CollectionSepRetryIntent) { i.ExternalCustomerID = model.ExternalCustomerID(uuid.New()) }},
		{"batch", func(i *CollectionSepRetryIntent) { i.BatchID = uuid.New() }},
		{"collection", func(i *CollectionSepRetryIntent) { i.CollectionPaymentID = uuid.NewString() }},
		{"aggregate in place of snapshot", func(i *CollectionSepRetryIntent) { i.SnapshotRevision = observation.AggregateRevision }},
		{"previous intent", func(i *CollectionSepRetryIntent) { i.PreviousPaymentIntentID = uuid.NewString() }},
		{"previous attempt", func(i *CollectionSepRetryIntent) { i.PreviousPaymentAttemptID = uuid.NewString() }},
		{"amount", func(i *CollectionSepRetryIntent) { i.AmountMinor++ }},
		{"currency", func(i *CollectionSepRetryIntent) { i.Currency = model.USDCurrency }},
		{"operation", func(i *CollectionSepRetryIntent) { i.Consent.OperationID = uuid.New() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := intent
			tc.edit(&changed)
			require.Error(t, changed.ValidatePredecessor(row, observation))
		})
	}
}

func TestCollectionSepRetryReceiptRejectsOtherSnapshotAndConsumedGrant(t *testing.T) {
	t.Parallel()

	intent, _, _, admission := collectionSepRetryFixture()
	raw, err := json.Marshal(intent)
	require.NoError(t, err)
	fingerprint, err := Fingerprint(intent)
	require.NoError(t, err)
	guard := CollectionSepRetryPrerequisite(intent, admission.ID)
	execution := repo.FinancialCommandExecution{
		CommandID: intent.Consent.OperationID, Operation: CollectionSepRetryAdmissionOperation,
		ImmutableInput: raw, Fingerprint: fingerprint, Status: repo.FinancialCommandSucceeded,
	}
	for _, tc := range []struct {
		name string
		edit func(*extcollection.SepRetryAdmission)
	}{
		{"other collection", func(a *extcollection.SepRetryAdmission) { a.CollectionPaymentID = uuid.NewString() }},
		{"other snapshot", func(a *extcollection.SepRetryAdmission) { a.SnapshotRevision++ }},
		{"other intent", func(a *extcollection.SepRetryAdmission) { a.PreviousPaymentIntentID = uuid.NewString() }},
		{"other predecessor", func(a *extcollection.SepRetryAdmission) { a.PreviousPaymentAttemptID = uuid.NewString() }},
		{"other admission", func(a *extcollection.SepRetryAdmission) { a.ID = uuid.NewString() }},
		{"consumed", func(a *extcollection.SepRetryAdmission) {
			a.Status = model.SepRetryConsumed
			replacementIntent, replacementAttempt := uuid.NewString(), uuid.NewString()
			a.ReplacementPaymentIntentID, a.ReplacementPaymentAttemptID = &replacementIntent, &replacementAttempt
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := admission
			tc.edit(&changed)
			row := execution
			var err error
			row.Result, err = json.Marshal(changed)
			require.NoError(t, err)
			require.Error(t, guard.Validate(row))
		})
	}

	execution.Result, err = json.Marshal(admission)
	require.NoError(t, err)
	require.NoError(t, guard.Validate(execution))
	changed := intent
	changed.Consent.EvidenceSHA256 = strings.Repeat("b", 64)
	require.Error(t, CollectionSepRetryPrerequisite(changed, admission.ID).Validate(execution))
}

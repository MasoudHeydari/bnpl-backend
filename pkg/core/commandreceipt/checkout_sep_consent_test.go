package commandreceipt

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestCheckoutSepConsentBindsAuthenticatedCommandAndDisclosure(t *testing.T) {
	t.Parallel()

	base, predecessor, _ := checkoutSepRetryFixture()
	buyer := model.CustomerProfile{
		ID: base.CustomerID, ExternalSubjectID: model.ExternalSubjectID(uuid.New()),
		ExternalCustomerID: model.ExternalCustomerID(uuid.New()), Status: model.ActiveCustomerStatus,
	}
	clientCommand := uuid.New()
	selection := CheckoutSepRetrySelection{
		PreviousAttemptID: predecessor.ID, Mode: model.SepRetryUnresolvedAfterWindow,
		DisclosureVersion: "sep-unknown-after-window-v1", Confirmed: true,
	}
	intent, err := BuildCheckoutSepRetryIntent(buyer, buyer.ExternalSubjectID, predecessor, clientCommand, selection)
	require.NoError(t, err)
	require.NoError(t, intent.ValidateConsentEvidence(buyer, predecessor))
	require.Contains(t, intent.DisclosureText, "کسر موقت")
	require.NotContains(t, intent.DisclosureText, "۷۲")
	require.Len(t, intent.Consent.EvidenceSHA256, 64)

	repeated, err := BuildCheckoutSepRetryIntent(buyer, buyer.ExternalSubjectID, predecessor, clientCommand, selection)
	require.NoError(t, err)
	require.Equal(t, intent, repeated)
	otherCommand, err := BuildCheckoutSepRetryIntent(buyer, buyer.ExternalSubjectID, predecessor, uuid.New(), selection)
	require.NoError(t, err)
	require.NotEqual(t, intent.Consent.OperationID, otherCommand.Consent.OperationID)
	require.NotEqual(t, intent.Consent.EvidenceSHA256, otherCommand.Consent.EvidenceSHA256)

	// A client cannot select another customer's attempt or forge the digest
	// by changing a previously accepted disclosure or command.
	for _, tc := range []struct {
		name string
		edit func(*CheckoutSepRetryIntent)
	}{
		{"different subject", func(i *CheckoutSepRetryIntent) { i.BuyerSubjectID = model.ExternalSubjectID(uuid.New()) }},
		{"changed command", func(i *CheckoutSepRetryIntent) { i.ClientCommandID = uuid.New() }},
		{"changed disclosure", func(i *CheckoutSepRetryIntent) { i.DisclosureText = "different disclosure" }},
		{"changed proof", func(i *CheckoutSepRetryIntent) { i.Consent.EvidenceSHA256 = otherCommand.Consent.EvidenceSHA256 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := intent
			tc.edit(&changed)
			require.Error(t, changed.ValidateConsentEvidence(buyer, predecessor))
		})
	}

	wrong := selection
	wrong.Confirmed = false
	_, err = BuildCheckoutSepRetryIntent(buyer, buyer.ExternalSubjectID, predecessor, clientCommand, wrong)
	require.Error(t, err)
	wrong = selection
	wrong.DisclosureVersion = model.SepRetryNeverDispatched.DisclosureVersion()
	_, err = BuildCheckoutSepRetryIntent(buyer, buyer.ExternalSubjectID, predecessor, clientCommand, wrong)
	require.Error(t, err)
	_, err = BuildCheckoutSepRetryIntent(buyer, model.ExternalSubjectID(uuid.New()), predecessor, clientCommand, selection)
	require.Error(t, err)
}

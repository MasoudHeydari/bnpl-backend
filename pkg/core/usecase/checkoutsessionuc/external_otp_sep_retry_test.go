package checkoutsessionuc

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestSepOTPContextBindsIdentityCommandGenerationAndDisclosure(t *testing.T) {
	t.Parallel()
	session := model.CheckoutSessionID(uuid.New())
	customer := model.ExternalCustomerID(uuid.New())
	mode := model.SepRetryNeverDispatched
	selection := commandreceipt.CheckoutSepRetrySelection{PreviousAttemptID: model.PaymentAttemptID(uuid.New()), Mode: mode, DisclosureVersion: mode.DisclosureVersion(), Confirmed: true}
	contextFor := func(generation int, id model.ExternalCustomerID, key string, s *commandreceipt.CheckoutSepRetrySelection) string {
		t.Helper()
		version, err := checkoutOTPContextVersion(generation, newOTPSepRetryInstruction(session, id, key, s))
		require.NoError(t, err)
		return version
	}
	exact := contextFor(1, customer, "command-a", &selection)
	require.Equal(t, exact, contextFor(1, customer, "command-a", &selection))
	require.NotEqual(t, exact, contextFor(1, customer, "command-b", &selection))
	require.NotEqual(t, exact, contextFor(1, model.ExternalCustomerID(uuid.New()), "command-a", &selection))
	require.NotEqual(t, exact, contextFor(2, customer, "command-a", &selection))
	require.NotEqual(t, exact, contextFor(1, customer, "command-a", nil))
	changed := selection
	changed.PreviousAttemptID = model.PaymentAttemptID(uuid.New())
	require.NotEqual(t, exact, contextFor(1, customer, "command-a", &changed))
	changed = selection
	changed.Mode = model.SepRetryUnresolvedAfterWindow
	changed.DisclosureVersion = changed.Mode.DisclosureVersion()
	require.NotEqual(t, exact, contextFor(1, customer, "command-a", &changed))
	changed.Confirmed = false
	_, err := checkoutOTPContextVersion(1, newOTPSepRetryInstruction(session, customer, "command-a", &changed))
	require.Error(t, err)
}

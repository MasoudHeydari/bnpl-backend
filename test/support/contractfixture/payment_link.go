package contractfixture

import (
	"testing"

	"github.com/stretchr/testify/require"

	merchantfake "github.com/parstis/bnpl-backend/pkg/adapter/external/merchant/fake"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
)

// UnusedPaymentLinkAdmission supplies an isolated guard for unrelated unit flows.
func UnusedPaymentLinkAdmission(t *testing.T, clk clock.Clock) *merchantadmission.PaymentLinkGuard {
	t.Helper()

	guard, err := merchantadmission.NewPaymentLinkGuard(
		mock.NewMerchantPaymentLink(t),
		mock.NewMerchantOutlet(t),
		mock.NewMerchantPresence(t),
		merchantfake.NewPresenceClient(),
		clk,
	)
	require.NoError(t, err)

	return guard
}

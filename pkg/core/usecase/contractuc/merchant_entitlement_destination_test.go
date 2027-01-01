package contractuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestNonPointRecognitionPinsAuthoritativeDestinationAcrossRetry(t *testing.T) {
	uc, _, contract, input, client := pointEntitlementFixture(t, false)
	contract.PointCheckoutSessionID = nil
	input.SettlementDestination = nil
	merchant, err := model.ParseExternalMerchantID(input.ExternalMerchantID)
	require.NoError(t, err)
	destination := model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 7, ObservedAt: time.Unix(100, 123456789).UTC()}
	client.EXPECT().ReadSettlementDestination(t.Context(), merchant).Return(destination, nil).Once()
	pinned, err := uc.pinMerchantEntitlementDestination(t.Context(), contract, input)
	require.NoError(t, err)
	require.Equal(t, destination, *pinned.SettlementDestination)
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, pinned).Return(extcheckoutpayment.RecordMerchantEntitlementResult{}, cerr.ExternalServiceUnavailable(nil)).Once()
	_, err = uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contract, pinned)
	require.Error(t, err)
	// The next recognition uses stored evidence even after FC's current
	// destination changes. There is deliberately no second readiness call.
	recovered, err := uc.pinMerchantEntitlementDestination(t.Context(), contract, input)
	require.NoError(t, err)
	require.Equal(t, pinned, recovered)
	changed := input
	changed.MerchantPayableAmountMinor++
	_, err = uc.pinMerchantEntitlementDestination(t.Context(), contract, changed)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
}

//go:build development

package fake_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestFixtureSharedSettlementNeverReusesFailedAllocation(t *testing.T) {
	ctx := t.Context()
	client, err := financialcorefake.NewWithFixtures(financialcorefake.Config{}, fixedClock(), sampleFixture, "")
	require.NoError(t, err)
	merchant := model.ExternalMerchantID(uuid.MustParse("11111111-1111-4111-8111-111111111111"))
	destination, err := client.ReadSettlementDestination(ctx, merchant)
	require.NoError(t, err)
	version := int64(1)
	recognize := func() (string, model.ExternalMerchantEntitlementID) {
		source := uuid.NewString()
		e, err := client.RecordMerchantEntitlement(ctx, checkoutpayment.RecordMerchantEntitlementInput{SourceType: "bnpl_contract", SourceID: source, SourceVersion: &version, ExternalMerchantID: merchant.String(), ExternalCustomerID: uuid.NewString(), Currency: "IRR", ReceivableAmountMinor: 100, MerchantPayableAmountMinor: 100, SettlementDestination: &destination})
		require.NoError(t, err)
		return source, e.MerchantEntitlementID
	}
	source, ent := recognize()
	_, otherEnt := recognize()
	lookup, err := client.LookupSettlementPosition(ctx, ent)
	require.NoError(t, err)
	require.Equal(t, extmerchantsettlement.PositionLookupNoActive, lookup.Outcome)
	positionInput := extmerchantsettlement.NewPositionCommand{RequestID: uuid.New(), PositionID: uuid.New(), MerchantID: merchant, EntitlementID: ent.String()}
	pos, err := client.ActivateNewPosition(ctx, positionInput)
	require.NoError(t, err)
	replayPos, err := client.ActivateNewPosition(ctx, positionInput)
	require.NoError(t, err)
	require.Equal(t, pos, replayPos)
	lookup, err = client.LookupSettlementPosition(ctx, otherEnt)
	require.NoError(t, err)
	require.Equal(t, extmerchantsettlement.PositionLookupActive, lookup.Outcome)
	require.Equal(t, pos, lookup.Position)
	in := extmerchantsettlement.SettlementCommand{RequestID: uuid.New(), EntitlementID: ent.String(), MerchantID: merchant, AmountMinor: 60, Currency: model.IRRCurrency, SourceType: "bnpl_contract", SourceID: source, SourceVersion: 1, Position: pos, Destination: destination, ProviderCode: "bnpl-local-settlement-failed"}
	accepted, err := client.RequestSettlement(ctx, in)
	require.NoError(t, err)
	status, err := client.GetSettlementPayoutStatus(ctx, uuid.MustParse(accepted.PayoutID))
	require.NoError(t, err)
	require.Equal(t, extmerchantsettlement.PayoutFailed, status.Status)
	replayed, err := client.RequestSettlement(ctx, in)
	require.NoError(t, err)
	require.Equal(t, accepted, replayed)
	in.RequestID = uuid.New()
	_, err = client.RequestSettlement(ctx, in)
	require.Error(t, err, "failed allocation still consumes its original 60 units")
	in.AmountMinor = 40
	in.ProviderCode = "bnpl-local-settlement-success"
	remaining, err := client.RequestSettlement(ctx, in)
	require.NoError(t, err)
	status, err = client.GetSettlementPayoutStatus(ctx, uuid.MustParse(remaining.PayoutID))
	require.NoError(t, err)
	require.Equal(t, extmerchantsettlement.PayoutSucceeded, status.Status)
}

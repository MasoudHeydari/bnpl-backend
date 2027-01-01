//go:build development

package fake_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	collectiongrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/collectionpayment/grpc"
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	collectiondomain "github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
)

func TestCollectionOfficialPrincipalWithoutFundingShare(t *testing.T) {
	t.Parallel()

	clk := fixedClock()
	client, err := financialcorefake.New(financialcorefake.Config{}, clk)
	require.NoError(t, err)
	// Use an actual entitlement recorded by the simulated FC, not an
	// arbitrary Claim or Recognition UUID.
	plan := collectionPlan(t, client, clk.Now())
	item := &plan.Items[0]
	item.FundingShares = nil
	component := &item.Components[0]
	allocation := &component.Allocations[0]
	allocation.FundingShareID = nil
	allocation.BeneficiaryType = "platform"
	allocation.BeneficiaryID = ""
	allocation.RuleReference = "bnpl.principal.receivable_recovery"
	allocation.RuleVersion = "1"
	allocation.RecognitionReference = item.MerchantEntitlementID.String()
	component.FinancialClaimID = item.MerchantEntitlementID.String()

	wire, err := collectiongrpc.WirePlan(plan, "principal-prepare")
	require.NoError(t, err)
	wireItem := wire.Items[0]
	require.Empty(t, wireItem.FundingShares)
	require.Equal(t, item.InstallmentID.String(), wireItem.Source.Id)
	wireComponent := wireItem.Components[0]
	require.Equal(t, item.MerchantEntitlementID.String(), wireComponent.GetFinancialClaimId())
	wireAllocation := wireComponent.Allocations[0]
	require.Nil(t, wireAllocation.FundingShareId)
	require.Nil(t, wireAllocation.Beneficiary.PartyId)
	require.Equal(t, item.MerchantEntitlementID.String(), wireAllocation.GetRecognitionReference())
	require.EqualValues(t, component.NetMinor, wireAllocation.Amount.AmountMinor)

	first, err := client.Create(t.Context(), extcollection.CreateInput{Plan: plan, IdempotencyKey: "principal-create", ProviderCode: "test", URLs: collectionURLs()})
	require.NoError(t, err)
	require.Equal(t, extcollection.RequiresCustomerAction, first.Status)
	item.FundingShares = []collectiondomain.FundingShare{}
	replayed, err := client.Create(t.Context(), extcollection.CreateInput{Plan: plan, IdempotencyKey: "principal-create", ProviderCode: "test", URLs: collectionURLs()})
	require.NoError(t, err)
	require.Equal(t, first, replayed, "absent and empty repeated shares are the same accepted debt")
}

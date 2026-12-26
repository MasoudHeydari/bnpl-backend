package contractuc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestPointContractCannotRetargetPublishedDestination(t *testing.T) {
	pinned := model.SettlementDestinationReference{
		ID: model.ExternalSettlementDestinationID{1}, Version: 2, ObservedAt: time.Unix(1, 0).UTC(),
	}
	observed := pinned
	observed.ObservedAt = observed.ObservedAt.Add(time.Second)
	require.True(t, pointActivationDestinationMatches(&pinned, observed))

	observed.Version++
	require.False(t, pointActivationDestinationMatches(&pinned, observed))
	require.True(t, pointActivationDestinationMatches(nil, observed), "shadow preparation has no active publication")
	observed = pinned
	observed.ID = model.ExternalSettlementDestinationID{2}
	require.False(t, pointActivationDestinationMatches(&pinned, observed))
	observed = pinned
	observed.ObservedAt = observed.ObservedAt.Add(-time.Nanosecond)
	require.False(t, pointActivationDestinationMatches(&pinned, observed))
}

func TestPointEntitlementRequiresExactDurableConfirmation(t *testing.T) {
	session := model.CheckoutSessionID{1}
	contract := model.Contract{
		ID:                     model.ContractID{2},
		DecisionID:             model.DecisionID{3},
		CustomerID:             model.CustomerID{4},
		MerchantProfileID:      model.MerchantProfileID{5},
		PointCheckoutSessionID: &session,
	}
	now := time.Unix(1, 0).UTC()
	claim := model.PointCheckoutFinancialConfirmation{
		Source: model.PointCheckoutSource{
			SessionID: session, CustomerID: contract.CustomerID, MerchantProfileID: contract.MerchantProfileID,
		},
		ContractID: contract.ID, DecisionID: contract.DecisionID, ActivationRevision: 1, ClaimedAt: now,
		Destination: model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID{6}, Version: 2, ObservedAt: now},
	}
	require.True(t, pointConfirmationMatchesContract(claim, contract))
	for name, different := range map[string]func(*model.PointCheckoutFinancialConfirmation){
		"wrong checkout":      func(c *model.PointCheckoutFinancialConfirmation) { c.Source.SessionID[0]++ },
		"wrong customer":      func(c *model.PointCheckoutFinancialConfirmation) { c.Source.CustomerID[0]++ },
		"wrong merchant":      func(c *model.PointCheckoutFinancialConfirmation) { c.Source.MerchantProfileID[0]++ },
		"wrong decision":      func(c *model.PointCheckoutFinancialConfirmation) { c.DecisionID[0]++ },
		"wrong contract":      func(c *model.PointCheckoutFinancialConfirmation) { c.ContractID[0]++ },
		"missing activation":  func(c *model.PointCheckoutFinancialConfirmation) { c.ActivationRevision = 0 },
		"missing claim time":  func(c *model.PointCheckoutFinancialConfirmation) { c.ClaimedAt = time.Time{} },
		"missing destination": func(c *model.PointCheckoutFinancialConfirmation) { c.Destination.Version = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			changed := claim
			different(&changed)
			require.False(t, pointConfirmationMatchesContract(changed, contract))
		})
	}
}

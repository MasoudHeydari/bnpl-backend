package merchantparticipationuc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type registrationReference struct {
	OnboardingReference
	ref merchant.MerchantRef
}

func (r registrationReference) GetMerchant(_ context.Context, _ model.ExternalMerchantID) (merchant.MerchantRef, error) {
	return r.ref, nil
}

func TestObserveRegistrationRequiresActiveMerchant(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	owner := model.ExternalMerchantID{1}
	individual, completed, no := merchant.IndividualMerchantType, merchant.CompletedBaseRegistration, false
	for _, tc := range []struct {
		status merchant.OperationalStatus
		code   cerr.Code
	}{
		{status: merchant.OperationalStatusActive},
		{status: merchant.OperationalStatusInactive, code: cerr.CodeConflict},
		{status: merchant.OperationalStatusSuspended, code: cerr.CodeConflict},
		{status: merchant.OperationalStatusClosed, code: cerr.CodeConflict},
		{status: merchant.OperationalStatusUnspecified, code: cerr.CodeExternalServiceUnavailable},
	} {
		t.Run(string(tc.status), func(t *testing.T) {
			u := &OnboardingDrafts{
				clock: adapterclock.NewFixed(now, time.UTC),
				reference: registrationReference{ref: merchant.MerchantRef{
					MerchantID: owner, CommercialStatus: tc.status, AggregateVersion: 1,
					ObservedAt: now, TradeName: "Merchant", MerchantType: &individual,
					BaseRegistration: &completed, HasPhysicalOutlet: &no,
				}},
			}
			facts, name, err := u.observeRegistration(t.Context(), owner)
			if tc.code != "" {
				require.True(t, cerr.IsCode(err, tc.code), "status=%s err=%v", tc.status, err)
				require.Zero(t, facts)
				require.Empty(t, name)
				return
			}

			require.NoError(t, err)
			require.Equal(t, owner, facts.Owner)
			require.Equal(t, "Merchant", name)
		})
	}
}

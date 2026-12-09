package merchantadmission

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestCheckEffectivePresenceUsesAuthoritativeLocalVersion(t *testing.T) {
	t.Parallel()

	merchant := model.MerchantProfile{
		ID:                 model.MerchantProfileID(uuid.New()),
		ExternalMerchantID: model.ExternalMerchantID(uuid.New()),
		Status:             model.ActiveMerchantStatus,
	}
	outlet := model.MerchantOutlet{
		ID:                 model.MerchantOutletID(uuid.New()),
		MerchantProfileID:  merchant.ID,
		ExternalMerchantID: merchant.ExternalMerchantID,
		ExternalOutletID:   model.ExternalOutletID(uuid.New()),
		Status:             model.ActiveOutletStatus,
	}
	evidence := extmerchant.PresenceRef{
		PresenceID:       model.ExternalMerchantPresenceID(uuid.New()),
		MerchantID:       merchant.ExternalMerchantID,
		OutletID:         outlet.ExternalOutletID,
		Kind:             model.OutletPresenceVirtual,
		Status:           extmerchant.OperationalStatusActive,
		AggregateVersion: 2,
	}
	presence := model.MerchantPresence{
		ID:                model.MerchantPresenceID(uuid.New()),
		MerchantProfileID: merchant.ID, MerchantOutletID: outlet.ID,
		ExternalMerchantID: merchant.ExternalMerchantID, ExternalOutletID: outlet.ExternalOutletID,
		ExternalPresenceID: evidence.PresenceID, Kind: evidence.Kind,
		Status: model.ActiveMerchantPresenceStatus, AggregateVersion: 2,
	}
	require.NoError(t, CheckEffectivePresence(merchant, outlet, presence, evidence))

	conflicting := presence
	conflicting.Status = model.ClosedMerchantPresenceStatus
	err := CheckEffectivePresence(merchant, outlet, conflicting, evidence)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
	require.NotErrorIs(t, err, ErrDenied)

	conflicting.AggregateVersion++
	require.ErrorIs(t, CheckEffectivePresence(merchant, outlet, conflicting, evidence), ErrDenied)

	merchant.Status = model.SuspendedMerchantStatus
	require.ErrorIs(t, CheckEffectivePresence(merchant, outlet, presence, evidence), ErrDenied)
}

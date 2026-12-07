package merchant_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	merchantfake "github.com/parstis/bnpl-backend/pkg/adapter/external/merchant/fake"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestAdmitPaymentLinkCreateFailClosedOnMismatchedOutlet(t *testing.T) {
	t.Parallel()

	client := merchantfake.NewPresenceClient()
	merchantID := model.ExternalMerchantID(uuid.New())
	outletID := model.ExternalOutletID(uuid.New())
	otherOutlet := model.ExternalOutletID(uuid.New())
	presenceID := model.ExternalMerchantPresenceID(uuid.New())

	client.SetPresence(merchant.PresenceRef{
		PresenceID:       presenceID,
		MerchantID:       merchantID,
		OutletID:         otherOutlet,
		Kind:             model.OutletPresenceVirtual,
		Status:           merchant.OperationalStatusActive,
		AggregateVersion: 1,
	})

	_, err := merchant.AdmitPaymentLinkCreate(
		context.Background(),
		client,
		merchantID,
		outletID,
		presenceID,
	)
	require.Error(t, err)
	require.True(t, errors.Is(err, merchant.ErrPaymentLinkCreateNotAllowed))
}

func TestAdmitPaymentLinkCreateAllowsAttributableActivePresence(t *testing.T) {
	t.Parallel()

	client := merchantfake.NewPresenceClient()
	merchantID := model.ExternalMerchantID(uuid.New())
	outletID := model.ExternalOutletID(uuid.New())
	presenceID := model.ExternalMerchantPresenceID(uuid.New())

	client.SetPresence(merchant.PresenceRef{
		PresenceID:       presenceID,
		MerchantID:       merchantID,
		OutletID:         outletID,
		Kind:             model.OutletPresenceVirtual,
		Status:           merchant.OperationalStatusActive,
		AggregateVersion: 3,
	})

	got, err := merchant.AdmitPaymentLinkCreate(
		context.Background(),
		client,
		merchantID,
		outletID,
		presenceID,
	)
	require.NoError(t, err)
	require.Equal(t, presenceID, got.PresenceID)
	require.EqualValues(t, 3, got.AggregateVersion)
}

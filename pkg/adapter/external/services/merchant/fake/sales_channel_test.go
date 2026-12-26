//go:build development

package fake

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestSyntheticSalesChannelReferencePages(t *testing.T) {
	client, err := New("testdata/merchants.yaml")
	require.NoError(t, err)
	owner, err := model.ParseExternalMerchantID("8ae8a0b4-377f-4731-9c25-a44a3afaf201")
	require.NoError(t, err)

	base, err := client.GetMerchant(t.Context(), owner)
	require.NoError(t, err)
	require.Equal(t, merchant.IndividualMerchantType, *base.MerchantType)
	require.Equal(t, merchant.CompletedBaseRegistration, *base.BaseRegistration)
	require.NotNil(t, base.HasPhysicalOutlet)
	require.False(t, *base.HasPhysicalOutlet)

	channel, err := client.GetSalesChannel(t.Context(), owner, "synthetic-social-channel")
	require.NoError(t, err)
	require.Equal(t, "synthetic-network", channel.Social.PlatformCode)
	require.Equal(t, model.ActiveSalesChannel, channel.Status)
	snapshot, err := channel.BindingSnapshot()
	require.NoError(t, err)

	channel.Version++
	displayName := "Renamed profile"
	channel.DisplayName = &displayName
	updated, err := channel.BindingSnapshot()
	require.NoError(t, err)
	require.Equal(t, snapshot.DestinationRevision, updated.DestinationRevision)
	require.NotEqual(t, snapshot.ReferenceVersion, updated.ReferenceVersion)

	first, err := client.ListSalesChannels(t.Context(), owner, 1, "")
	require.NoError(t, err)
	require.Len(t, first.Channels, 1)
	require.Equal(t, "second:synthetic", first.NextPageToken)

	second, err := client.ListSalesChannels(t.Context(), owner, 1, first.NextPageToken)
	require.NoError(t, err)
	require.Len(t, second.Channels, 1)
	require.Equal(t, model.RetiredSalesChannel, second.Channels[0].Status)
	require.Empty(t, second.NextPageToken)

	_, err = client.GetSalesChannel(t.Context(), owner, "absent")
	require.ErrorIs(t, err, merchant.ErrSalesChannelNotFound)
}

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
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

type listOnboardingReference struct {
	OnboardingReference
	list func(context.Context, model.ExternalMerchantID, uint32, string) (merchant.ListSalesChannelsResult, error)
}

func (r listOnboardingReference) ListSalesChannels(ctx context.Context, owner model.ExternalMerchantID, size uint32, token string) (merchant.ListSalesChannelsResult, error) {
	return r.list(ctx, owner, size, token)
}

func TestListOnboardingSalesChannels(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	owner := model.ExternalMerchantID{1}
	actor := permission.AuthContext{SubjectID: model.SubjectID{2}, Permissions: []string{permission.MerchantParticipationsReadMerchant.Code}}
	ctx := permission.WithMerchantWorkspace(t.Context(), permission.MerchantWorkspace{
		MerchantID: owner, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})
	limited := permission.WithMerchantWorkspace(t.Context(), permission.MerchantWorkspace{
		MerchantID: owner, Scope: model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets},
	})
	channel := merchant.SalesChannelReference{ID: "channel", MerchantID: owner, Kind: model.SocialMediaSalesChannel, Status: model.ActiveSalesChannel, Version: 2, ObservedAt: now}
	page := merchant.ListSalesChannelsResult{Channels: []merchant.SalesChannelReference{channel}, NextPageToken: "next", ObservedAt: now}
	calls := 0
	u := &OnboardingDrafts{
		clock: adapterclock.NewFixed(now, time.UTC),
		reference: listOnboardingReference{list: func(_ context.Context, got model.ExternalMerchantID, size uint32, token string) (merchant.ListSalesChannelsResult, error) {
			calls++
			require.Equal(t, owner, got)
			require.Equal(t, uint32(50), size)
			require.Equal(t, "cursor", token)
			return page, nil
		}},
	}
	in := ListOnboardingSalesChannelsInput{Auth: actor, PageToken: "cursor"}
	_, err := u.ListSalesChannels(t.Context(), in)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden))
	_, err = u.ListSalesChannels(limited, in)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden))
	withoutGrant := in
	withoutGrant.Auth.Permissions = nil
	_, err = u.ListSalesChannels(ctx, withoutGrant)
	require.True(t, cerr.IsCode(err, cerr.CodeForbidden))
	oversized := in
	oversized.PageSize = 101
	_, err = u.ListSalesChannels(ctx, oversized)
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))
	require.Zero(t, calls)

	got, err := u.ListSalesChannels(ctx, in)
	require.NoError(t, err)
	require.Equal(t, page, got)
	require.Equal(t, 1, calls)

	for _, tc := range []struct {
		name     string
		result   merchant.ListSalesChannelsResult
		upstream error
		code     cerr.Code
	}{
		{name: "empty", result: merchant.ListSalesChannelsResult{ObservedAt: now}},
		{name: "invalid page token", upstream: merchant.ErrInvalidPageToken, code: cerr.CodeInvalidArgument},
		{name: "unavailable", upstream: merchant.ErrDependencyUnavailable, code: cerr.CodeServiceUnavailable},
		{name: "other merchant", result: merchant.ListSalesChannelsResult{ObservedAt: now, Channels: []merchant.SalesChannelReference{{ID: "foreign", MerchantID: model.ExternalMerchantID{3}}}}, code: cerr.CodeServiceUnavailable},
		{name: "future observation", result: merchant.ListSalesChannelsResult{ObservedAt: now.Add(time.Second)}, code: cerr.CodeServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u.reference = listOnboardingReference{list: func(_ context.Context, got model.ExternalMerchantID, size uint32, token string) (merchant.ListSalesChannelsResult, error) {
				require.Equal(t, owner, got)
				require.Equal(t, uint32(10), size)
				require.Equal(t, "cursor", token)
				return tc.result, tc.upstream
			}}
			in.PageSize = 10
			got, err := u.ListSalesChannels(ctx, in)
			if tc.code != "" {
				require.True(t, cerr.IsCode(err, tc.code), "%v", err)
				require.Zero(t, got)
				return
			}

			require.NoError(t, err)
			require.Empty(t, got.Channels)
		})
	}
}

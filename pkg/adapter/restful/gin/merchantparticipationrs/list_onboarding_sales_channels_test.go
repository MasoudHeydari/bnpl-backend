package merchantparticipationrs

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestOnboardingSalesChannelsResponse(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	name := "فروشگاه"
	label := "اینستاگرام"
	page := merchant.ListSalesChannelsResult{
		ObservedAt:    now,
		NextPageToken: "opaque",
		Channels: []merchant.SalesChannelReference{
			{ID: "social", Kind: model.SocialMediaSalesChannel, Status: model.ActiveSalesChannel, Version: 2, DisplayName: &name, Social: &merchant.SocialDestination{PlatformCode: "instagram", AccountHandle: "shop", PlatformLabel: label}},
			{ID: "bale-social", Kind: model.SocialMediaSalesChannel, Status: model.ActiveSalesChannel, Version: 1, Social: &merchant.SocialDestination{PlatformCode: "bale", AccountHandle: "bale-shop", PlatformLabel: "بله"}},
			{ID: "website", Kind: model.WebsiteSalesChannel, Status: model.InactiveSalesChannel, Version: 1, Website: &merchant.WebsiteDestination{PublicURL: "https://shop.example"}},
		},
	}
	body, err := json.Marshal(toOnboardingSalesChannelsResponse(page))
	require.NoError(t, err)
	require.JSONEq(t, `{"items":[{"sales_channel_id":"social","kind":"social_media","status":"active","display_name":"فروشگاه","channel_version":2,"platform_code":"instagram","platform_label":"اینستاگرام","account_handle":"shop"},{"sales_channel_id":"bale-social","kind":"social_media","status":"active","display_name":null,"channel_version":1,"platform_code":"bale","platform_label":"بله","account_handle":"bale-shop"},{"sales_channel_id":"website","kind":"website","status":"inactive","display_name":null,"channel_version":1,"public_url":"https://shop.example"}],"next_page_token":"opaque","observed_at":"2026-12-30T10:00:00Z"}`, string(body))

	body, err = json.Marshal(toOnboardingSalesChannelsResponse(merchant.ListSalesChannelsResult{ObservedAt: now}))
	require.NoError(t, err)
	require.JSONEq(t, `{"items":[],"observed_at":"2026-12-30T10:00:00Z"}`, string(body))
}

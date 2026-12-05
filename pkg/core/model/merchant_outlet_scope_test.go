package model_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestMerchantOutletScopeAllowsOutlet(t *testing.T) {
	t.Parallel()

	selected := model.ExternalOutletID(uuid.MustParse("11111111-1111-4111-8111-111111111111"))
	other := model.ExternalOutletID(uuid.MustParse("22222222-2222-4222-8222-222222222222"))

	tests := []struct {
		name   string
		scope  model.MerchantOutletScope
		outlet model.ExternalOutletID
		want   bool
	}{
		{"all outlets allows any", model.MerchantOutletScope{Kind: model.AllMerchantOutlets}, other, true},
		{"selected allows listed", model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets, OutletIDs: []model.ExternalOutletID{selected}}, selected, true},
		{"selected rejects unlisted", model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets, OutletIDs: []model.ExternalOutletID{selected}}, other, false},
		{"selected empty rejects", model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets}, selected, false},
		{"zero outlet rejected", model.MerchantOutletScope{Kind: model.AllMerchantOutlets}, model.ExternalOutletID{}, false},
		{"invalid kind rejected", model.MerchantOutletScope{Kind: "NOPE"}, selected, false},
		{"all with ids is invalid", model.MerchantOutletScope{Kind: model.AllMerchantOutlets, OutletIDs: []model.ExternalOutletID{selected}}, selected, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			require.Equal(t, tc.want, tc.scope.AllowsOutlet(tc.outlet))
		})
	}
}

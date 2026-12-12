package merchantpaymentlinkuc

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestManagementUsesCurrentOutletScope(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("scope-first")
	other := model.ExternalOutletID(uuid.New())
	allowed := model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets, OutletIDs: []model.ExternalOutletID{h.outletID, other}}
	denied := model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets, OutletIDs: []model.ExternalOutletID{other}}
	empty := model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets}

	list, err := h.uc.List(h.ctx, ListInput{ExternalMerchantID: h.merchantID, OutletScope: allowed})
	require.NoError(t, err)
	require.Len(t, list.Items, 1)
	require.True(t, list.Items[0].LifecycleUsable)

	for _, scope := range []model.MerchantOutletScope{denied, empty} {
		list, err := h.uc.List(h.ctx, ListInput{ExternalMerchantID: h.merchantID, OutletScope: scope})
		require.NoError(t, err)
		require.NotNil(t, list.Items)
		require.Empty(t, list.Items)
	}

	_, err = h.uc.List(h.ctx, ListInput{ExternalMerchantID: h.merchantID})
	requireCode(t, err, cerr.CodeForbidden)
	_, err = h.uc.Get(h.ctx, GetInput{ExternalMerchantID: h.merchantID, OutletScope: denied, LinkID: first.LinkID})
	requireCode(t, err, cerr.CodeForbidden)
	_, err = h.uc.History(h.ctx, HistoryInput{ExternalMerchantID: h.merchantID, OutletScope: denied, LinkID: first.LinkID})
	requireCode(t, err, cerr.CodeForbidden)
	_, err = h.uc.Rotate(h.ctx, RotateInput{ExternalMerchantID: h.merchantID, OutletScope: denied, LinkID: first.LinkID, IdempotencyKey: "scope-rotate"})
	requireCode(t, err, cerr.CodeForbidden)
	_, err = h.uc.Revoke(h.ctx, RevokeInput{ExternalMerchantID: h.merchantID, OutletScope: denied, LinkID: first.LinkID})
	requireCode(t, err, cerr.CodeForbidden)
	_, err = h.uc.Create(h.ctx, CreateInput{
		ExternalMerchantID: h.merchantID,
		ExternalOutletID:   h.outletID,
		ExternalPresenceID: h.presenceID,
		OutletScope:        denied,
		IdempotencyKey:     "scope-new",
	})
	requireCode(t, err, cerr.CodeForbidden)

	link, err := h.uc.Get(h.ctx, GetInput{ExternalMerchantID: h.merchantID, OutletScope: allowed, LinkID: first.LinkID})
	require.NoError(t, err)
	require.Equal(t, first.LinkID, link.Link.LinkID)
}

func TestCreateIssuanceReplayUsesCurrentScopeAndDurableDelivery(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("create-replay")
	h.presence.SetError(errors.New("reference temporarily unavailable"))
	input := CreateInput{
		ExternalMerchantID: h.merchantID,
		ExternalOutletID:   h.outletID,
		ExternalPresenceID: h.presenceID,
		OutletScope:        model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		IdempotencyKey:     "create-replay",
	}

	replay, err := h.uc.Create(h.ctx, input)
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	require.Equal(t, first.LinkID, replay.LinkID)
	require.Equal(t, first.PublicToken, replay.PublicToken)
	require.Len(t, h.links.links, 1)
	require.Len(t, h.links.deliveries, 1)

	old := input
	old.OutletScope = model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets, OutletIDs: []model.ExternalOutletID{model.ExternalOutletID(uuid.New())}}
	replay, err = h.uc.Create(h.ctx, old)
	requireCode(t, err, cerr.CodeForbidden)
	require.Empty(t, replay.PublicToken)

	old.ExternalOutletID = old.OutletScope.OutletIDs[0]
	replay, err = h.uc.Create(h.ctx, old)
	requireCode(t, err, cerr.CodeForbidden)
	require.Empty(t, replay.PublicToken)

	old = input
	old.ExternalPresenceID = model.ExternalMerchantPresenceID(uuid.New())
	replay, err = h.uc.Create(h.ctx, old)
	requireCode(t, err, cerr.CodeConflict)
	require.Empty(t, replay.PublicToken)

	old = input
	old.IdempotencyKey = "brand-new"
	replay, err = h.uc.Create(h.ctx, old)
	requireCode(t, err, cerr.CodeExternalServiceUnavailable)
	require.Empty(t, replay.PublicToken)

	h.advance(testDeliveryTTL)
	replay, err = h.uc.Create(h.ctx, input)
	requireCode(t, err, cerr.CodeConflict)
	require.Empty(t, replay.PublicToken)
}

func TestCreateReplayAfterRevokeNeverExposesToken(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	first := h.create("before-revoke")
	imp := RevokeInput{
		ExternalMerchantID: h.merchantID,
		OutletScope:        model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		LinkID:             first.LinkID,
	}
	revoke, err := h.uc.Revoke(h.ctx, imp)
	require.NoError(t, err)
	h.advance(time.Second)
	retry, err := h.uc.Revoke(h.ctx, imp)
	require.NoError(t, err)
	require.Equal(t, revoke, retry)

	out, err := h.uc.Create(h.ctx, CreateInput{
		ExternalMerchantID: h.merchantID,
		ExternalOutletID:   h.outletID,
		ExternalPresenceID: h.presenceID,
		OutletScope:        imp.OutletScope,
		IdempotencyKey:     "before-revoke",
	})
	requireCode(t, err, cerr.CodeConflict)
	require.Empty(t, out.PublicToken)
}

func TestCreateUsesEffectiveLocalPresenceAfterUpsert(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		version int64
		code    cerr.Code
	}{
		{name: "newer authoritative closure", version: 2, code: cerr.CodeForbidden},
		{name: "same version has conflicting facts", version: 1, code: cerr.CodeExternalServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			first := h.create("seed-presence")
			_, err := h.presence.GetPresence(h.ctx, h.merchantID, h.presenceID)
			require.NoError(t, err)
			projection := h.presences.presences[0]
			projection.Status = model.MerchantPresenceStatus(extmerchant.OperationalStatusClosed)
			projection.AggregateVersion = tc.version
			h.presences.presences[0] = projection

			out, err := h.uc.Create(h.ctx, CreateInput{
				ExternalMerchantID: h.merchantID,
				ExternalOutletID:   h.outletID,
				ExternalPresenceID: h.presenceID,
				OutletScope:        model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
				IdempotencyKey:     "revalidate",
			})
			requireCode(t, err, tc.code)
			require.Empty(t, out.PublicToken)
			require.Len(t, h.links.links, 1)
			require.Equal(t, first.LinkID, h.links.links[0].ID)
		})
	}
}

package merchantpaymentlinkuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

func TestManagedPointLinksListGetAndHistory(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	outlet := h.create("outlet-link")
	pointID := model.MerchantAcceptancePointID(uuid.New())
	otherPoint := model.MerchantAcceptancePointID(uuid.New())
	revision := int64(3)
	now := h.now
	pointLink := model.ManagedMerchantPaymentLink{
		ID:                model.MerchantPaymentLinkID(uuid.New()),
		MerchantProfileID: h.profiles.profiles[h.merchantID].ID, MerchantAcceptancePointID: &pointID,
		PointActivationRevision: &revision, ExternalMerchantID: h.merchantID,
		PurchaseChannel: model.PaymentLinkPurchaseChannel, Version: 1,
		Status: model.ActiveMerchantPaymentLinkStatus, ValidFrom: now, CreatedAt: now, UpdatedAt: now,
	}
	pointLink.RootLinkID = pointLink.ID
	other := pointLink
	other.ID = model.MerchantPaymentLinkID(uuid.New())
	other.RootLinkID = other.ID
	other.MerchantAcceptancePointID = &otherPoint
	h.links.pointLinks = []model.ManagedMerchantPaymentLink{pointLink, other}

	allOutlets := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	listed, err := h.uc.List(h.ctx, ListInput{ExternalMerchantID: h.merchantID, OutletScope: allOutlets})
	require.NoError(t, err)
	require.Len(t, listed.Items, 3)

	filtered, err := h.uc.List(h.ctx, ListInput{ExternalMerchantID: h.merchantID, OutletScope: allOutlets, PointID: &pointID})
	require.NoError(t, err)
	require.Len(t, filtered.Items, 1)
	require.Equal(t, pointLink.ID, filtered.Items[0].LinkID)
	require.False(t, filtered.Items[0].PreviewOnly)
	require.Equal(t, revision, filtered.Items[0].ActivationRevision)
	require.NotNil(t, filtered.Items[0].PointID)

	got, err := h.uc.Get(h.ctx, GetInput{ExternalMerchantID: h.merchantID, OutletScope: allOutlets, LinkID: pointLink.ID})
	require.NoError(t, err)
	require.False(t, got.Link.PreviewOnly)
	require.Equal(t, pointID, *got.Link.PointID)

	history, err := h.uc.History(h.ctx, HistoryInput{ExternalMerchantID: h.merchantID, OutletScope: allOutlets, LinkID: pointLink.ID})
	require.NoError(t, err)
	require.Len(t, history.Items, 1)
	require.False(t, history.Items[0].PreviewOnly)

	_, err = h.uc.Get(h.ctx, GetInput{
		ExternalMerchantID: model.ExternalMerchantID(uuid.New()), OutletScope: allOutlets, LinkID: pointLink.ID,
	})
	requireCode(t, err, cerr.CodeForbidden)

	selected := model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets, OutletIDs: []model.ExternalOutletID{h.outletID}}
	_, err = h.uc.List(h.ctx, ListInput{ExternalMerchantID: h.merchantID, OutletScope: selected, PointID: &pointID})
	requireCode(t, err, cerr.CodeForbidden)

	outletOnly, err := h.uc.List(h.ctx, ListInput{ExternalMerchantID: h.merchantID, OutletScope: selected})
	require.NoError(t, err)
	require.Len(t, outletOnly.Items, 1)
	require.Equal(t, outlet.LinkID, outletOnly.Items[0].LinkID)
	require.False(t, outletOnly.Items[0].PreviewOnly)

	pointLink.Status = model.RevokedMerchantPaymentLinkStatus
	h.links.pointLinks[0] = pointLink
	history, err = h.uc.History(h.ctx, HistoryInput{ExternalMerchantID: h.merchantID, OutletScope: allOutlets, LinkID: pointLink.ID})
	require.NoError(t, err)
	require.Equal(t, model.RevokedMerchantPaymentLinkStatus, history.Items[0].Status)
	require.False(t, history.Items[0].LifecycleUsable)
	require.False(t, history.Items[0].PreviewOnly, "revocation does not change publication type")
}

func TestPublishedPointLinkRevokeIsIdempotentAndBlocksFurtherManagement(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	pointID := model.MerchantAcceptancePointID(uuid.New())
	revision := int64(3)
	pointLink := model.ManagedMerchantPaymentLink{
		ID:                model.MerchantPaymentLinkID(uuid.New()),
		MerchantProfileID: h.profiles.profiles[h.merchantID].ID, MerchantAcceptancePointID: &pointID,
		PointActivationRevision: &revision, ExternalMerchantID: h.merchantID,
		PurchaseChannel: model.PaymentLinkPurchaseChannel, Version: 1,
		Status: model.ActiveMerchantPaymentLinkStatus, ValidFrom: h.now, CreatedAt: h.now, UpdatedAt: h.now,
	}
	pointLink.RootLinkID = pointLink.ID
	h.links.pointLinks = []model.ManagedMerchantPaymentLink{pointLink}

	allOutlets := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	first, err := h.uc.Revoke(h.ctx, RevokeInput{
		ExternalMerchantID: h.merchantID, OutletScope: allOutlets, LinkID: pointLink.ID,
	})
	require.NoError(t, err)
	require.Equal(t, []model.MerchantPaymentLinkID{pointLink.ID}, first.RevokedIDs)
	require.False(t, first.RevokedAt.IsZero())

	h.advance(time.Minute)
	again, err := h.uc.Revoke(h.ctx, RevokeInput{
		ExternalMerchantID: h.merchantID, OutletScope: allOutlets, LinkID: pointLink.ID,
	})
	require.NoError(t, err)
	require.Equal(t, first.RevokedIDs, again.RevokedIDs)
	require.Equal(t, first.RevokedAt, again.RevokedAt)

	_, err = h.uc.Revoke(h.ctx, RevokeInput{
		ExternalMerchantID: model.ExternalMerchantID(uuid.New()), OutletScope: allOutlets, LinkID: pointLink.ID,
	})
	requireCode(t, err, cerr.CodeForbidden)

	_, err = h.uc.Rotate(h.ctx, RotateInput{
		ExternalMerchantID: h.merchantID, OutletScope: allOutlets, LinkID: pointLink.ID,
		IdempotencyKey: uuid.NewString(),
	})
	require.Error(t, err)
}

func TestPublishedPointLinkRotateFailsClosedWithoutIssuanceSources(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	pointID := model.MerchantAcceptancePointID(uuid.New())
	revision := int64(2)
	pointLink := model.ManagedMerchantPaymentLink{
		ID:                model.MerchantPaymentLinkID(uuid.New()),
		MerchantProfileID: h.profiles.profiles[h.merchantID].ID, MerchantAcceptancePointID: &pointID,
		PointActivationRevision: &revision, ExternalMerchantID: h.merchantID,
		PurchaseChannel: model.PaymentLinkPurchaseChannel, Version: 1,
		Status: model.ActiveMerchantPaymentLinkStatus, ValidFrom: h.now, CreatedAt: h.now, UpdatedAt: h.now,
	}
	pointLink.RootLinkID = pointLink.ID
	h.links.pointLinks = []model.ManagedMerchantPaymentLink{pointLink}

	ctx := permission.WithMerchantWorkspace(h.ctx, permission.MerchantWorkspace{
		MerchantID: h.merchantID, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})
	_, err := h.uc.Rotate(ctx, RotateInput{
		Auth:               permission.AuthContext{SubjectID: model.SubjectID{1}, TenantID: model.TenantID{2}, ContextID: model.ContextID{3}},
		ExternalMerchantID: h.merchantID, OutletScope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		LinkID: pointLink.ID, IdempotencyKey: uuid.NewString(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
}

func TestEvaluatePointPreviewIssuanceFailsClosedWithoutSources(t *testing.T) {
	t.Parallel()

	uc := &UseCase{}
	err := uc.EvaluatePointPreviewIssuance(
		t.Context(),
		permission.AuthContext{SubjectID: model.SubjectID{1}, TenantID: model.TenantID{2}, ContextID: model.ContextID{3}},
		model.MerchantAcceptancePointID{1},
		1,
		model.PointActivationPlanSelection{PlanID: model.FinancingPlanID{1}, PlanVersionID: model.FinancingPlanVersionID{2}},
	)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
}

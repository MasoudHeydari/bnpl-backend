//go:build development && integration

package invariants

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestPaymentLinkPointSourceStorage(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)

	merchant := insertAcceptancePointProfile(t, f)
	other := insertAcceptancePointProfile(t, f)
	point := insertPaymentLinkPoint(t, f, merchant)
	sibling := insertPaymentLinkPoint(t, f, merchant)
	rootID := model.MerchantPaymentLinkID(uuid.New())
	token := uuid.NewString()

	insert := func(id, root model.MerchantPaymentLinkID, previous *model.MerchantPaymentLinkID, version int,
		owner model.MerchantProfile, pointID *model.MerchantAcceptancePointID, outletID *uuid.UUID, token string,
	) error {
		const statement = `INSERT INTO bnpl.merchant_payment_links (
			id, root_link_id, previous_link_id, version, merchant_profile_id, external_merchant_id,
			merchant_acceptance_point_id, merchant_outlet_id, external_outlet_id, public_token, status, valid_from
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$8,$9,CASE WHEN $4::bigint = 1 THEN 'active' ELSE 'revoked' END,now())`

		_, err := f.runtime.Pool.Exec(
			f.ctx, statement, id, root, previous, version, owner.ID, owner.ExternalMerchantID, pointID, outletID, token,
		)

		return err
	}

	require.NoError(t, insert(rootID, rootID, nil, 1, merchant, &point, nil, token))

	siblingLink := model.MerchantPaymentLinkID(uuid.New())
	requireConstraint(t, insert(siblingLink, rootID, &rootID, 2, merchant, &sibling, nil, uuid.NewString()),
		"23503", "fk_payment_links_point_root")
	unattributed := model.MerchantPaymentLinkID(uuid.New())
	requireConstraint(t, insert(unattributed, unattributed, nil, 1, merchant, nil, nil, uuid.NewString()),
		"23514", "chk_payment_links_exact_source")
	mixed := model.MerchantPaymentLinkID(uuid.New())
	outlet := uuid.New()
	requireConstraint(t, insert(mixed, mixed, nil, 1, merchant, &point, &outlet, uuid.NewString()),
		"23514", "chk_payment_links_exact_source")
	crossMerchant := model.MerchantPaymentLinkID(uuid.New())
	requireConstraint(t, insert(crossMerchant, crossMerchant, nil, 1, other, &point, nil, uuid.NewString()),
		"23503", "fk_payment_links_point_owner")
	version := model.MerchantPaymentLinkID(uuid.New())
	require.NoError(t, insert(version, rootID, &rootID, 2, merchant, &point, nil, uuid.NewString()))

	_, err := f.admin.Exec(f.ctx,
		`UPDATE bnpl.merchant_payment_links SET merchant_acceptance_point_id = $1 WHERE id = $2`, sibling, rootID)
	require.ErrorContains(t, err, "payment link version identity is immutable")

	require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		outletLinks := merchantpaymentlinkrp.New().Conn(conn)
		_, err := outletLinks.GetByID(ctx, rootID)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

		_, err = outletLinks.GetByPublicToken(ctx, token)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

		_, err = outletLinks.GetActiveByRoot(ctx, rootID)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

		allOutlets := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
		visible, err := outletLinks.ListByMerchant(ctx, merchant.ExternalMerchantID, allOutlets)
		require.NoError(t, err)
		require.Empty(t, visible)

		history, err := outletLinks.ListHistoryByRoot(ctx, rootID)
		require.NoError(t, err)
		require.Empty(t, history)

		return nil
	}))
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))
}

func insertPaymentLinkPoint(t *testing.T, f *securityFixture, owner model.MerchantProfile) model.MerchantAcceptancePointID {
	t.Helper()

	point := model.MerchantAcceptancePointID(uuid.New())
	_, err := f.admin.Exec(
		f.ctx, `INSERT INTO bnpl.merchant_acceptance_points (
			id, merchant_profile_id, external_merchant_id, external_sales_channel_id, sales_channel_kind,
			sales_channel_status, reference_version, destination_revision, observed_at
		) VALUES ($1,$2,$3,$4,'social_media','active','display-1','destination-1',now())`,
		point, owner.ID, owner.ExternalMerchantID, uuid.NewString(),
	)
	require.NoError(t, err)

	return point
}

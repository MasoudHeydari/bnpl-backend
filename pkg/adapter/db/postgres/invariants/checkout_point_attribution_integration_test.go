//go:build development && integration

package invariants

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/pointfixture"
)

func TestCheckoutPointAttribution(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)

	merchant := insertAcceptancePointProfile(t, f)
	other := insertAcceptancePointProfile(t, f)
	point := insertPaymentLinkPoint(t, f, merchant)
	sibling := insertPaymentLinkPoint(t, f, merchant)
	link := uuid.New()
	_, err := f.runtime.Pool.Exec(f.ctx, `INSERT INTO bnpl.merchant_payment_links (
		id, root_link_id, version, merchant_profile_id, external_merchant_id,
		merchant_acceptance_point_id, public_token, status, valid_from
	) VALUES ($1,$1,1,$2,$3,$4,$5,'active',now())`, link, merchant.ID, merchant.ExternalMerchantID, point, uuid.NewString())
	require.NoError(t, err)

	customer := uuid.New()
	_, err = f.admin.Exec(f.ctx, `WITH owner AS (
		INSERT INTO bnpl.credit_owners(national_code) VALUES ('7149036318') RETURNING id
	) INSERT INTO bnpl.customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
	SELECT $1,$2,$3,id,'IR','active' FROM owner`, customer, uuid.New(), uuid.New())
	require.NoError(t, err)

	insert := func(id model.CheckoutSessionID, owner model.MerchantProfileID, pointID model.MerchantAcceptancePointID,
		outletID *uuid.UUID, token model.CheckoutSessionToken, origin, status string,
	) error {
		_, err := f.runtime.Pool.Exec(f.ctx, `INSERT INTO bnpl.checkout_sessions (
			id, public_token, origin, merchant_profile_id, merchant_outlet_id, merchant_acceptance_point_id,
			purchase_channel, merchant_payment_link_id, customer_id, return_destination, return_url,
			merchant_order_id, idempotency_key, requested_amount_minor, currency, status, expires_at
		) VALUES ($1,$2,$3,$4,$5,$6,'payment_link',$7,$8,'merchant','https://example.test/return',
			$9,$10,1000000,'IRR',$11,now()+interval '30 minutes')`,
			id, token, origin, owner, outletID, pointID, link, customer, uuid.NewString(), uuid.NewString(), status)
		return err
	}
	newID := func() model.CheckoutSessionID { return model.CheckoutSessionID(uuid.New()) }
	newToken := func() model.CheckoutSessionToken {
		return model.CheckoutSessionToken("cs_" + strings.ReplaceAll(uuid.NewString()+uuid.NewString(), "-", ""))
	}

	requireConstraint(t, insert(newID(), merchant.ID, sibling, nil, newToken(), "internal", "unavailable"),
		"23503", "fk_checkout_sessions_payment_link_point")
	requireConstraint(t, insert(newID(), other.ID, point, nil, newToken(), "internal", "unavailable"),
		"23503", "fk_checkout_sessions_payment_link_point")
	outlet := uuid.New()
	requireConstraint(t, insert(newID(), merchant.ID, point, &outlet, newToken(), "internal", "unavailable"),
		"23514", "chk_checkout_sessions_exact_source")
	requireConstraint(t, insert(newID(), merchant.ID, point, nil, newToken(), "external_partner", "unavailable"),
		"23514", "chk_checkout_sessions_payment_link_fk")
	requireConstraint(t, insert(newID(), merchant.ID, point, nil, newToken(), "internal", "open"),
		"23514", "chk_checkout_sessions_point_no_payment")

	id, token := newID(), newToken()
	require.NoError(t, insert(id, merchant.ID, point, nil, token, "internal", "unavailable"))

	_, err = f.runtime.Pool.Exec(f.ctx, `UPDATE bnpl.checkout_sessions SET status='open' WHERE id=$1`, id)
	requireConstraint(t, err, "23514", "chk_checkout_sessions_point_no_payment")
	require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		checkout := checkoutsessionrp.New().Conn(conn)
		_, err := checkout.GetByID(ctx, id)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

		_, err = checkout.GetByPublicToken(ctx, token)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

		return nil
	}))

	source := model.PointCheckoutSource{
		SessionID: id, CustomerID: model.CustomerID(customer), EvaluationGeneration: 1,
		MerchantProfileID: merchant.ID, AcceptancePointID: point, PaymentLinkVersionID: model.MerchantPaymentLinkID(link),
	}
	require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return verifyPointOfferSourceFence(t, ctx, tx, source)
		})
	}))

	for name, status := range map[string]string{
		"revoked exact version rejects preparation":        "revoked",
		"retiring version at deadline rejects preparation": "retiring",
	} {
		t.Run(name, func(t *testing.T) {
			rollback := errors.New("restore fixture link")
			err := f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
				return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					_, err := tx.Exec(ctx, `UPDATE bnpl.merchant_payment_links
						SET status=$2,valid_until=now() WHERE id=$1`, link, status)
					if err != nil {
						return err
					}

					pointQ, ok := checkoutsessionrp.New().Tx(tx).(repo.CheckoutSessionPointTxQueryer)
					require.True(t, ok)
					_, err = pointQ.LockPointOfferSource(ctx, source)
					require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
					return rollback
				})
			})
			require.ErrorIs(t, err, rollback)
		})
	}

	t.Run("terminated exact point rejects preparation despite usable link", func(t *testing.T) {
		at := time.Now().UTC()
		require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				pointsQ := merchantacceptancepointrp.New().Tx(tx)
				stored, err := pointsQ.GetByID(ctx, merchant.ID, point)
				if err != nil {
					return err
				}

				event, err := stored.NewTransition(model.TerminatedAcceptancePointStatus, model.SubjectID(uuid.New()), uuid.New(), at)
				if err != nil {
					return err
				}

				governed, decisionErr := pointfixture.WithDecision(ctx, tx, event)

				if decisionErr != nil {

					return decisionErr

				}

				return pointsQ.RecordTransition(ctx, governed)
			})
		}))
		requireClosedPointOfferSource(t, f, source)
	})
}

func requireClosedPointOfferSource(t *testing.T, f *securityFixture, source model.PointCheckoutSource) {
	t.Helper()

	err := f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			pointQ, ok := checkoutsessionrp.New().Tx(tx).(repo.CheckoutSessionPointTxQueryer)
			require.True(t, ok)
			_, err := pointQ.LockPointOfferSource(ctx, source)
			return err
		})
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
}

func verifyPointOfferSourceFence(t *testing.T, ctx context.Context, tx repo.Tx, source model.PointCheckoutSource) error {
	t.Helper()

	point, ok := checkoutsessionrp.New().Tx(tx).(repo.CheckoutSessionPointTxQueryer)
	require.True(t, ok)
	stored, err := point.LockPointOfferSource(ctx, source)
	require.NoError(t, err)
	require.Equal(t, source, stored)

	for name, modify := range map[string]func(*model.PointCheckoutSource){
		"stale generation": func(s *model.PointCheckoutSource) { s.EvaluationGeneration++ },
		"other customer":   func(s *model.PointCheckoutSource) { s.CustomerID = model.CustomerID(uuid.New()) },
		"other merchant":   func(s *model.PointCheckoutSource) { s.MerchantProfileID = model.MerchantProfileID(uuid.New()) },
		"other point":      func(s *model.PointCheckoutSource) { s.AcceptancePointID = model.MerchantAcceptancePointID(uuid.New()) },
		"other link":       func(s *model.PointCheckoutSource) { s.PaymentLinkVersionID = model.MerchantPaymentLinkID(uuid.New()) },
	} {
		t.Run(name, func(t *testing.T) {
			probe := source
			modify(&probe)
			_, err := point.LockPointOfferSource(ctx, probe)
			require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
		})
	}
	return nil
}

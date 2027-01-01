//go:build development && integration

package invariants

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/pointfixture"
)

func TestAcceptancePointLifecycleHistory(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))
	owner := insertAcceptancePointProfile(t, f)
	other := insertAcceptancePointProfile(t, f)
	id := insertAgreementScopePoint(t, f, owner)
	anotherID := insertAgreementScopePoint(t, f, owner)
	store := merchantacceptancepointrp.New()

	read := func(id model.MerchantAcceptancePointID) (point model.MerchantAcceptancePoint) {
		t.Helper()
		err := f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			pointsQ := store.Conn(conn)
			var err error
			point, err = pointsQ.GetByID(ctx, owner.ID, id)
			return err
		})
		require.NoError(t, err)

		return point
	}
	write := func(event model.MerchantAcceptancePointTransition) error {
		return f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				pointsQ := store.Tx(tx)
				governed, decisionErr := pointfixture.WithDecision(ctx, tx, event)
				if decisionErr != nil {
					return decisionErr
				}
				return pointsQ.RecordTransition(ctx, governed)
			})
		})
	}

	point := read(id)
	require.Equal(t, int64(0), point.LifecycleRevision)
	now := time.Unix(1770000000, 0).UTC()
	suspend, err := point.NewTransition(model.SuspendedAcceptancePointStatus, model.SubjectID(uuid.New()), uuid.New(), now)
	require.NoError(t, err)

	forged := suspend
	forged.MerchantProfileID = other.ID
	requireConstraint(t, write(forged), "23503", "fk_acceptance_point_lifecycle_owner")

	gap := suspend
	gap.Revision = 2
	requireConstraint(t, write(gap), "23503", "fk_acceptance_point_lifecycle_predecessor")
	require.NoError(t, write(suspend))

	suspended := read(id)
	require.Equal(t, model.SuspendedAcceptancePointStatus, suspended.Status)
	require.Equal(t, model.ActiveSalesChannel, suspended.SalesChannel.Status)
	require.Equal(t, point.SalesChannel, suspended.SalesChannel)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, read(anotherID).Status)

	resume, err := suspended.NewTransition(model.PendingReadinessAcceptancePointStatus, suspend.Actor, uuid.New(), now.Add(time.Second))
	require.NoError(t, err)

	wrongPriorState := resume
	wrongPriorState.From = model.PendingReadinessAcceptancePointStatus
	wrongPriorState.To = model.TerminatedAcceptancePointStatus
	requireConstraint(t, write(wrongPriorState), "23503", "fk_acceptance_point_lifecycle_predecessor")

	active := resume
	active.To = "active"
	requireConstraint(t, write(active), "23514", "chk_acceptance_point_lifecycle_transition")
	require.NoError(t, write(resume))

	competing := resume
	competing.CommandID = uuid.New()
	competing.To = model.TerminatedAcceptancePointStatus
	requireConstraint(t, write(competing), "23505", "pk_acceptance_point_lifecycle")
	require.Equal(t, int64(2), read(id).LifecycleRevision)

	// Even a structurally complete active event cannot reference made-up
	// local approvals or consent IDs, and leaves pending status intact.
	pending := read(id)
	fakeDocument := func() model.PointOfferAgreementFreeze {
		return model.PointOfferAgreementFreeze{
			ID: model.AgreementID(uuid.New()), TemplateID: model.AgreementTemplateID(uuid.New()),
			TemplateVersion: 1, DocumentSHA256: strings.Repeat("a", 64),
		}
	}
	proof := model.PointActivationEvidence{
		Master:                   fakeDocument(),
		MasterConsentCommandID:   uuid.New(),
		MerchantReferenceVersion: 2, MerchantObservedAt: pending.SalesChannel.ObservedAt,
		Channel: pending.SalesChannel,
		SettlementDestination: model.SettlementDestinationReference{
			ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 2, ObservedAt: pending.SalesChannel.ObservedAt,
		},
	}
	limits := model.PointPurchaseLimits{
		Currency: "IRR", MaxPurchaseAmountMinor: 10000, MaxRepaymentTenureMonths: 3,
		EnableInstallments: true, ProvisioningPolicy: model.AgreementPolicyRef{ID: "provisioning", Version: "1"},
	}
	proof.Plans = []model.PointActivationPlanEvidence{{
		PointActivationPlanSelection: model.PointActivationPlanSelection{PlanID: model.FinancingPlanID{1}, PlanVersionID: model.FinancingPlanVersionID(uuid.New())},
		Annex:                        fakeDocument(), AnnexConsentCommandID: uuid.New(),
		ApprovalRevision: 1, CommissionPolicy: model.AgreementPolicyRef{ID: "wrong-point-commission", Version: "1"}, SettlementPolicy: model.AgreementPolicyRef{ID: "wrong-point-settlement", Version: "1"},
		AcceptedPurchaseLimits: limits, CurrentPurchaseLimits: limits,
	}}
	activation, err := pending.NewActivation(proof, suspend.Actor, uuid.New(), pending.SalesChannel.ObservedAt.Add(time.Second))
	require.NoError(t, err)
	requireConstraint(t, write(activation), "23514", "guard_merchant_acceptance_point_lifecycle")
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, read(id).Status)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, read(anotherID).Status)

	err = f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, err := store.ReadCurrentActivation(ctx, tx, model.MerchantPointPaymentLinkScope{
				AcceptancePointID: id, MerchantProfileID: owner.ID, ExternalMerchantID: owner.ExternalMerchantID,
			})
			return err
		})
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	_, err = f.runtime.Pool.Exec(f.ctx, "DELETE FROM merchant_acceptance_point_lifecycle WHERE acceptance_point_id = $1", id)
	requireConstraint(t, err, "42501", "")
}

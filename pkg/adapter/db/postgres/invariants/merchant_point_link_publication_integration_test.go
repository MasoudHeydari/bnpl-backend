//go:build development && integration

package invariants

import (
	"context"
	"crypto/rand"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/test/support/pointfixture"
)

func TestPointPaymentLinkPublicationRequiresExactCurrentActivation(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))

	owner := insertAcceptancePointProfile(t, f)
	masterID := insertPointActivationMaster(t, f, owner)
	testPointAnnexIssuanceEvidence(t, f, owner, masterID)

	var (
		pointID   model.MerchantAcceptancePointID
		signer    model.SubjectID
		proof     model.PointActivationEvidence
		planProof model.PointActivationPlanEvidence
	)

	err := f.runtime.Pool.QueryRow(f.ctx, `
		SELECT an.acceptance_point_id, mc.actor_subject_id,
			(an.terms_snapshot #>> '{merchant_terms,0,plan_version_id}')::uuid,
			m.id, m.template_id, m.template_version, m.document_sha256, mc.command_id,
			an.id, an.template_id, an.template_version, an.document_sha256, ac.command_id
		FROM agreements m
		JOIN merchant_onboarding_consents mc ON mc.agreement_id = m.id
		JOIN agreements an ON an.master_agreement_id = m.id AND an.status = 'active'
		JOIN merchant_onboarding_consents ac ON ac.agreement_id = an.id AND ac.actor_subject_id = mc.actor_subject_id
		WHERE m.id = $1 AND m.status = 'active'`, masterID,
	).Scan(
		&pointID,
		&signer,
		&planProof.PlanVersionID,
		&proof.Master.ID,
		&proof.Master.TemplateID,
		&proof.Master.TemplateVersion,
		&proof.Master.DocumentSHA256,
		&proof.MasterConsentCommandID,
		&planProof.Annex.ID,
		&planProof.Annex.TemplateID,
		&planProof.Annex.TemplateVersion,
		&planProof.Annex.DocumentSHA256,
		&planProof.AnnexConsentCommandID,
	)
	require.NoError(t, err)

	policiesAt := time.Now().UTC().Truncate(time.Microsecond)
	planProof.CommissionPolicy = insertActivationPointPolicy(t, f, pointID, "merchant_commission", policiesAt)
	planProof.SettlementPolicy = insertActivationPointPolicy(t, f, pointID, "merchant_settlement", policiesAt)
	planProof.ApprovalRevision = 1
	proof.Plans = []model.PointActivationPlanEvidence{fixtureActivationPlan(t, f, pointID, planProof, policiesAt)}
	proof.MerchantReferenceVersion = 3
	proof.SettlementDestination.ID = model.ExternalSettlementDestinationID(uuid.New())
	proof.SettlementDestination.Version = 2
	scope := model.MerchantPointPaymentLinkScope{
		AcceptancePointID: pointID, MerchantProfileID: owner.ID, ExternalMerchantID: owner.ExternalMerchantID,
	}
	points := merchantacceptancepointrp.New()
	links := merchantpaymentlinkrp.New()
	withTx := func(run repo.TxHandler) error {
		return f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, run)
		})
	}

	shadowID := model.MerchantPaymentLinkID(uuid.New())
	shadowToken := uuid.NewString()
	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		pointLinksQ := links.Tx(tx).(repo.MerchantPointPaymentLinkTxQueryer)
		_, err := pointLinksQ.CreatePointRoot(
			ctx,
			scope,
			shadowID,
			shadowToken,
			time.Now().UTC(),
		)
		return err
	}))

	create := func(
		nextScope model.MerchantPointPaymentLinkScope,
		revision int64,
		now time.Time,
		id model.MerchantPaymentLinkID,
		token string,
	) (model.PublishedMerchantPointPaymentLink, error) {
		var publication model.PublishedMerchantPointPaymentLink
		err := withTx(func(ctx context.Context, tx repo.Tx) error {
			var err error
			publication, err = links.CreatePublishedPointRoot(
				ctx,
				tx,
				nextScope,
				revision,

				id,
				token,
				now,
			)
			return err
		})
		return publication, err
	}

	_, err = create(
		scope,
		1,
		time.Now().UTC(),
		model.MerchantPaymentLinkID(uuid.New()),
		uuid.NewString(),
	)
	require.Error(t, err, "pending points cannot publish")

	activate := func() int64 {
		var revision int64
		require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
			q := points.Tx(tx)
			point, err := q.GetByID(ctx, owner.ID, pointID)
			if err != nil {
				return err
			}

			at := time.Now().UTC().Truncate(time.Microsecond)
			proof.Channel = point.SalesChannel
			proof.Channel.ObservedAt = at
			proof.MerchantObservedAt = at
			proof.SettlementDestination.ObservedAt = at
			ev, err := point.NewActivation(proof, signer, uuid.New(), at)
			if err != nil {
				return err
			}

			revision = ev.Revision
			governed, decisionErr := pointfixture.WithDecision(ctx, tx, ev)
			if decisionErr != nil {
				return decisionErr
			}
			return q.RecordTransition(ctx, governed)
		}))
		return revision
	}

	activation := activate()
	require.EqualValues(t, 1, activation)

	now := time.Now().UTC().Truncate(time.Microsecond)
	otherOwner := scope
	otherOwner.ExternalMerchantID = model.ExternalMerchantID(uuid.New())
	_, err = create(
		otherOwner,
		activation,
		now,
		model.MerchantPaymentLinkID(uuid.New()),
		uuid.NewString(),
	)
	require.Error(t, err, "an owner's active revision is not another merchant's proof")
	_, err = create(
		scope,
		activation+1,
		now,
		model.MerchantPaymentLinkID(uuid.New()),
		uuid.NewString(),
	)
	require.Error(t, err, "a nonexistent revision cannot be published")
	_, err = create(
		scope,
		activation,
		now.Add(-time.Hour),
		model.MerchantPaymentLinkID(uuid.New()),
		uuid.NewString(),
	)
	require.Error(t, err, "a publication cannot predate activation")
	_, err = create(
		scope,
		activation,
		now,
		shadowID,
		shadowToken,
	)
	require.Error(t, err, "a prepared row cannot become a new publication")

	_, err = f.admin.Exec(f.ctx, `
		UPDATE bnpl.merchant_payment_links SET point_activation_revision = $1, status = 'revoked' WHERE id = $2`,
		activation,
		shadowID,
	)
	require.ErrorContains(t, err, "payment link version identity is immutable")

	token := uuid.NewString()
	id := model.MerchantPaymentLinkID(uuid.New())
	publication, err := create(
		scope,
		activation,
		now,
		id,
		token,
	)
	require.NoError(t, err, "the restricted runtime role can publish the exact active Point")
	require.Equal(t, scope, publication.Scope)
	require.Equal(t, activation, publication.ActivationRevision)
	require.Equal(t, id, publication.Link.ID)
	require.Equal(t, id, publication.Link.RootLinkID)
	require.EqualValues(t, 1, publication.Link.Version)
	require.Equal(t, now, publication.ValidFrom.UTC())

	require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		managed, err := links.Conn(conn).GetManagedByID(ctx, id)
		require.NoError(t, err)
		require.True(t, managed.IsPublishedPoint())
		listed, err := links.Conn(conn).ListManagedByMerchant(
			ctx, owner.ExternalMerchantID, model.MerchantOutletScope{Kind: model.AllMerchantOutlets}, &pointID,
		)
		require.NoError(t, err)
		require.NotEmpty(t, listed)
		return nil
	}))

	_, err = f.runtime.Pool.Exec(f.ctx, `
		UPDATE merchant_payment_links SET point_activation_revision = NULL WHERE id = $1`, id,
	)
	require.Error(t, err)
	err = withTx(func(ctx context.Context, tx repo.Tx) error {
		q := links.Tx(tx).(repo.MerchantPointPaymentLinkTxQueryer)
		_, err := q.InsertPointSuccessor(
			ctx,
			scope,
			publication.Link,
			model.MerchantPaymentLinkID(uuid.New()),
			uuid.NewString(),
			now,
		)
		return err
	})
	require.ErrorContains(t, err, "prepared link cannot extend a published root")

	read := func(token string, now time.Time) (model.PublishedMerchantPointPaymentLink, error) {
		var result model.PublishedMerchantPointPaymentLink
		err := f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			var err error
			result, err = links.GetPublishedPointLinkByToken(ctx, conn, token, now)
			return err
		})
		return result, err
	}
	delivery := func(scope model.MerchantPointPaymentLinkScope, revision int64, id model.MerchantPaymentLinkID) (string, error) {
		var token string
		err := withTx(func(ctx context.Context, tx repo.Tx) error {
			var err error
			token, err = links.ReadPublishedPointTokenForDelivery(
				ctx,
				tx,
				scope,
				revision,
				id,
				now,
			)
			return err
		})
		return token, err
	}

	readPublication, err := read(token, now)
	require.NoError(t, err)
	require.Equal(t, publication, readPublication)

	preparation := verifyPublishedPointCheckoutPreparation(t, f, publication, shadowID, token)
	financialConfirmation := verifyPointFinancialConfirmation(
		t,
		f,
		preparation,
		proof,
		shadowID,
		withTx,
	)
	_, err = read(shadowToken, now)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
	_, err = read(token, now.Add(-time.Microsecond))
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
	err = f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		linksQ := links.Conn(conn)
		_, err := linksQ.GetByPublicToken(ctx, token)
		return err
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err, "legacy customer lookup must not resolve point tokens")
	delivered, err := delivery(scope, activation, id)
	require.NoError(t, err)
	require.Equal(t, token, delivered)
	for _, lookup := range []struct {
		scope    model.MerchantPointPaymentLinkScope
		revision int64
		id       model.MerchantPaymentLinkID
	}{
		{scope: otherOwner, revision: activation, id: id},
		{scope: scope, revision: activation + 1, id: id},
		{scope: scope, revision: activation, id: shadowID},
	} {
		delivered, err := delivery(lookup.scope, lookup.revision, lookup.id)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
		require.Empty(t, delivered)
	}

	retiredToken := uuid.NewString()
	retiredID := model.MerchantPaymentLinkID(uuid.New())
	_, err = create(
		scope,
		activation,
		now,
		retiredID,
		retiredToken,
	)
	require.NoError(t, err)
	deadline := now.Add(time.Minute)
	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		q := links.Tx(tx).(repo.MerchantPointPaymentLinkTxQueryer)
		return q.TransitionPointVersion(
			ctx,
			scope,
			retiredID,
			model.ActiveMerchantPaymentLinkStatus,
			model.RetiringMerchantPaymentLinkStatus,
			&deadline,
			now,
		)
	}))
	_, err = read(retiredToken, deadline.Add(-time.Microsecond))
	require.NoError(t, err)
	_, err = read(retiredToken, deadline)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
	_, err = read(retiredToken, deadline.Add(time.Second))
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	graceToken := uuid.NewString()
	graceID := model.MerchantPaymentLinkID(uuid.New())
	_, err = create(scope, activation, now, graceID, graceToken)
	require.NoError(t, err)
	graceDeadline := now.Add(2 * time.Minute)
	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		q := links.Tx(tx).(repo.MerchantPointPaymentLinkTxQueryer)
		return q.TransitionPointVersion(
			ctx,
			scope,
			graceID,
			model.ActiveMerchantPaymentLinkStatus,
			model.RetiringMerchantPaymentLinkStatus,
			&graceDeadline,
			now,
		)
	}))
	_, err = read(graceToken, graceDeadline.Add(-time.Microsecond))
	require.NoError(t, err)
	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		q := links.Tx(tx).(repo.MerchantPointPaymentLinkTxQueryer)
		revoked, revokeErr := q.RevokePointRoot(ctx, scope, graceID, now.Add(time.Second))
		require.NoError(t, revokeErr)
		require.NotEmpty(t, revoked)

		return nil
	}))
	_, err = read(graceToken, now.Add(time.Second))
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	transition := func(to model.MerchantAcceptancePointStatus) {
		require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
			q := points.Tx(tx)
			point, err := q.GetByID(ctx, owner.ID, pointID)
			if err != nil {
				return err
			}

			ev, err := point.NewTransition(to, signer, uuid.New(), time.Now().UTC())
			if err != nil {
				return err
			}

			governed, decisionErr := pointfixture.WithDecision(ctx, tx, ev)

			if decisionErr != nil {

				return decisionErr

			}

			return q.RecordTransition(ctx, governed)
		}))
	}

	transition(model.SuspendedAcceptancePointStatus)
	require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		history, err := links.Conn(conn).ListManagedHistoryByRoot(ctx, publication.Link.RootLinkID)
		require.NoError(t, err)
		require.NotEmpty(t, history, "historical visibility survives point suspension")
		return nil
	}))
	verifySuspendedPointFinancialConfirmation(t, financialConfirmation, withTx)
	err = withTx(func(ctx context.Context, tx repo.Tx) error {
		q := checkoutsessionrp.New().Tx(tx).(repo.CheckoutSessionPointTxQueryer)
		_, err := q.PreparePointCheckout(ctx, preparation)
		return err
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err, "suspension fences new or replayed preparation")
	_, err = read(token, now)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
	_, err = delivery(scope, activation, id)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	transition(model.PendingReadinessAcceptancePointStatus)
	nextRevision := activate()
	require.EqualValues(t, 4, nextRevision)
	_, err = read(token, time.Now().UTC())
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err, "fresh activation does not resurrect an old publication")
	_, err = create(
		scope,
		activation,
		time.Now().UTC(),
		model.MerchantPaymentLinkID(uuid.New()),
		uuid.NewString(),
	)
	require.Error(t, err, "historical active events cannot authorize a fresh root")
	freshToken := uuid.NewString()
	freshID := model.MerchantPaymentLinkID(uuid.New())
	fresh, err := create(
		scope,
		nextRevision,
		time.Now().UTC(),
		freshID,
		freshToken,
	)
	require.NoError(t, err)

	require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		managed, getErr := links.Conn(conn).GetManagedByID(ctx, fresh.Link.ID)
		require.NoError(t, getErr)
		require.True(t, managed.IsPublishedPoint())
		return nil
	}))
	successorID := model.MerchantPaymentLinkID(uuid.New())
	rotatedAt := time.Now().UTC().Truncate(time.Microsecond)
	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		pointLinksQ := links.Tx(tx).(repo.MerchantPointPaymentLinkTxQueryer)
		if _, err := pointLinksQ.LockPointVersion(ctx, scope, fresh.Link.RootLinkID); err != nil {
			return err
		}

		deadline := rotatedAt
		if err := pointLinksQ.TransitionPointVersion(
			ctx, scope, fresh.Link.ID, model.ActiveMerchantPaymentLinkStatus,
			model.RetiringMerchantPaymentLinkStatus, &deadline, rotatedAt,
		); err != nil {
			return err
		}

		if err := pointLinksQ.TransitionPointVersion(
			ctx, scope, fresh.Link.ID, model.RetiringMerchantPaymentLinkStatus,
			model.ExpiredMerchantPaymentLinkStatus, nil, rotatedAt,
		); err != nil {
			return err
		}

		_, err := links.CreatePublishedPointSuccessor(
			ctx, tx, scope, nextRevision, fresh, successorID, uuid.NewString(), rotatedAt,
		)
		return err
	}))
	_, err = read(freshToken, time.Now().UTC())
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err, "rotated token cannot start a new purchase")

	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		pointLinksQ := links.Tx(tx).(repo.MerchantPointPaymentLinkTxQueryer)
		revoked, err := pointLinksQ.RevokePointRoot(ctx, scope, fresh.Link.RootLinkID, time.Now().UTC())
		require.NoError(t, err)
		require.NotEmpty(t, revoked)
		again, err := pointLinksQ.RevokePointRoot(ctx, scope, fresh.Link.RootLinkID, time.Now().UTC())
		require.NoError(t, err)
		require.Equal(t, revoked, again)
		return err
	}))
	require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		history, histErr := links.Conn(conn).ListManagedHistoryByRoot(ctx, fresh.Link.RootLinkID)
		require.NoError(t, histErr)
		require.GreaterOrEqual(t, len(history), 2)
		return nil
	}))

	verifyConfirmedPointTerminalUpfrontFailureRecovery(t, f, financialConfirmation, withTx)
	verifyConcurrentPublishedPointRotateAndRevoke(t, f, links, scope, nextRevision, proof.Plans[0].PointActivationPlanSelection, withTx)
	t.Run("administrative channel restriction is atomic and destination independent", func(t *testing.T) {
		var baseline model.MerchantAcceptancePoint
		require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			var readErr error
			baseline, readErr = points.Conn(conn).GetByID(ctx, owner.ID, pointID)
			return readErr
		}))
		observed := baseline.SalesChannel
		observed.DestinationRevision += "-next"
		replacement, err := model.NewMerchantAcceptancePoint(model.MerchantAcceptancePointID(uuid.New()), owner, observed.ID, observed)
		require.NoError(t, err)
		// A previously bound sibling is still fenced if the channel is held.
		require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
			_, err := points.Tx(tx).Insert(ctx, replacement)
			return err
		}))
		blockedToken := uuid.NewString()
		_, err = create(scope, nextRevision, time.Now().UTC(), model.MerchantPaymentLinkID(uuid.New()), blockedToken)
		require.NoError(t, err)
		hold := func(wrongRevision bool) (model.DecisionID, error) {
			var decision model.DecisionID
			err := withTx(func(ctx context.Context, tx repo.Tx) error {
				q := points.Tx(tx)
				current, err := q.GetByID(ctx, owner.ID, pointID)
				if err != nil {
					return err
				}
				event, err := current.NewTransition(model.SuspendedAcceptancePointStatus, signer, uuid.New(), time.Now().UTC().Truncate(time.Microsecond))
				if err != nil {
					return err
				}
				event, err = pointfixture.WithDecision(ctx, tx, event)
				if err != nil {
					return err
				}
				decision = event.DecisionID
				if err = q.RecordTransition(ctx, event); err != nil {
					return err
				}
				revision := event.Revision
				if wrongRevision {
					revision++
				}
				return q.RecordChannelSuspension(ctx, model.PointChannelSuspension{
					DecisionID: event.DecisionID, PointID: pointID, ProfileID: owner.ID, MerchantID: owner.ExternalMerchantID, ChannelID: baseline.SalesChannel.ID, PointRevision: revision,
					Actor: event.Actor, Tenant: event.ActorTenant, Context: event.ActorContext, PublicReason: event.PublicReason, CreatedAt: event.OccurredAt,
				})
			})
			return decision, err
		}
		failedDecision, err := hold(true)
		requireConstraint(t, err, "23514", "guard_point_channel_suspension")
		var count int
		require.NoError(t, f.runtime.Pool.QueryRow(f.ctx, "SELECT count(*) FROM decisions WHERE id=$1", failedDecision).Scan(&count))
		require.Zero(t, count, "failed hold must roll back its decision")
		_, err = read(blockedToken, time.Now().UTC())
		require.NoError(t, err, "failed hold must roll back lifecycle too")
		decision, err := hold(false)
		require.NoError(t, err)
		// UPDATE permission exists for decision row locks, not mutation of
		// governed evidence; even privileged fixtures cannot delete this fact.
		_, err = f.runtime.Pool.Exec(f.ctx, "UPDATE decisions SET reason_codes=ARRAY['TAMPERED'] WHERE id=$1", decision)
		requireConstraint(t, err, "23514", "guard_point_governance_decision")
		_, err = f.runtime.Pool.Exec(f.ctx, "DELETE FROM decisions WHERE id=$1", decision)
		requireConstraint(t, err, "42501", "")
		_, err = f.admin.Exec(f.ctx, "DELETE FROM bnpl.decisions WHERE id=$1", decision)
		requireConstraint(t, err, "23514", "guard_point_governance_decision")
		requireConstraint(t, withTx(func(ctx context.Context, tx repo.Tx) error {
			q := points.Tx(tx)
			current, err := q.GetByID(ctx, owner.ID, pointID)
			if err != nil {
				return err
			}
			event, err := current.NewTransition(model.TerminatedAcceptancePointStatus, signer, uuid.New(), time.Now().UTC().Truncate(time.Microsecond))
			if err != nil {
				return err
			}
			event.DecisionID = model.DecisionID(uuid.New())
			event.ActorType = model.AdminDecisionActorType
			event.ActorTenant = model.TenantID(uuid.New())
			event.ActorContext = model.ContextID(uuid.New())
			event.ReasonCode = "POINT_TERMINATED"
			event.PublicReason = "forged decision reference"
			return q.RecordTransition(ctx, event)
		}), "23514", "guard_merchant_acceptance_point_lifecycle")
		require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			q := points.Conn(conn)
			sibling, err := q.GetByID(ctx, owner.ID, replacement.ID)
			if err != nil {
				return err
			}
			require.True(t, sibling.ChannelSuspended)
			require.EqualValues(t, 1, sibling.ChannelSuspensionGeneration)
			return nil
		}))
		replacement.ID = model.MerchantAcceptancePointID(uuid.New())
		replacement.SalesChannel.DestinationRevision += "-bypass"
		requireConstraint(t, withTx(func(ctx context.Context, tx repo.Tx) error {
			_, err := points.Tx(tx).Insert(ctx, replacement)
			return err
		}), "23514", "guard_point_channel_binding")
		independent := replacement
		independent.ID = model.MerchantAcceptancePointID(uuid.New())
		independent.SalesChannel.ID = model.ExternalSalesChannelID(uuid.NewString())
		require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
			row, err := points.Tx(tx).Insert(ctx, independent)
			require.NoError(t, err)
			require.False(t, row.ChannelSuspended)
			return nil
		}), "independent channel is unaffected")
		_, err = read(blockedToken, time.Now().UTC())
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
		_, err = create(scope, nextRevision, time.Now().UTC(), model.MerchantPaymentLinkID(uuid.New()), uuid.NewString())
		require.Error(t, err)
		requireConstraint(t, withTx(func(ctx context.Context, tx repo.Tx) error {
			return points.Tx(tx).ReleaseChannelSuspension(ctx, decision, model.DecisionID(uuid.New()), time.Now().UTC())
		}), "23514", "guard_point_channel_suspension")
		var held model.PointChannelSuspension
		require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			var err error
			held, err = points.Conn(conn).GetOpenChannelSuspension(ctx, owner.ExternalMerchantID, baseline.SalesChannel.ID)
			require.NoError(t, err)
			require.Equal(t, decision, held.DecisionID)
			require.Nil(t, held.ReleaseDecision)
			return nil
		}))
		explainPointSuspensionReads(t, f, held, withTx)
	})
}

func verifyConcurrentPublishedPointRotateAndRevoke(
	t *testing.T,
	f *securityFixture,
	links *merchantpaymentlinkrp.Repo,
	scope model.MerchantPointPaymentLinkScope,
	revision int64,
	selection model.PointActivationPlanSelection,
	withTx func(repo.TxHandler) error,
) {
	t.Helper()

	rootToken := uuid.NewString()
	rootID := model.MerchantPaymentLinkID(uuid.New())
	var root model.PublishedMerchantPointPaymentLink
	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		var createErr error
		root, createErr = links.CreatePublishedPointRoot(
			ctx,
			tx,
			scope,
			revision,

			rootID,
			rootToken,
			time.Now().UTC(),
		)
		return createErr
	}))

	successorID := model.MerchantPaymentLinkID(uuid.New())
	successorToken := uuid.NewString()
	var wg sync.WaitGroup
	rotateErr := make(chan error, 1)
	revokeErr := make(chan error, 1)
	wg.Add(2)
	go func() {
		defer wg.Done()
		rotateErr <- withTx(func(ctx context.Context, tx repo.Tx) error {
			pointLinksQ := links.Tx(tx).(repo.MerchantPointPaymentLinkTxQueryer)
			if _, lockErr := pointLinksQ.LockPointVersion(ctx, scope, root.Link.RootLinkID); lockErr != nil {
				return lockErr
			}

			versions, lockErr := pointLinksQ.LockPointLiveVersions(ctx, scope, root.Link.RootLinkID)
			if lockErr != nil {
				return lockErr
			}

			var active model.MerchantPointPaymentLink
			for _, version := range versions {
				if version.Status == model.ActiveMerchantPaymentLinkStatus {
					active = version
				}
			}

			if active.ID.IsZero() {
				return cerr.Conflict(fmt.Errorf("published point root has no active version"))
			}

			now := time.Now().UTC().Truncate(time.Microsecond)
			if transitionErr := pointLinksQ.TransitionPointVersion(
				ctx,
				scope,
				active.ID,
				model.ActiveMerchantPaymentLinkStatus,
				model.RetiringMerchantPaymentLinkStatus,
				&now,
				now,
			); transitionErr != nil {
				return transitionErr
			}

			if transitionErr := pointLinksQ.TransitionPointVersion(
				ctx,
				scope,
				active.ID,
				model.RetiringMerchantPaymentLinkStatus,
				model.ExpiredMerchantPaymentLinkStatus,
				nil,
				now,
			); transitionErr != nil {
				return transitionErr
			}

			_, successorErr := links.CreatePublishedPointSuccessor(
				ctx,
				tx,
				scope,
				revision,
				root,
				successorID,
				successorToken,
				now,
			)
			return successorErr
		})
	}()
	go func() {
		defer wg.Done()
		revokeErr <- withTx(func(ctx context.Context, tx repo.Tx) error {
			pointLinksQ := links.Tx(tx).(repo.MerchantPointPaymentLinkTxQueryer)
			if _, lockErr := pointLinksQ.LockPointVersion(ctx, scope, root.Link.RootLinkID); lockErr != nil {
				return lockErr
			}

			if _, lockErr := pointLinksQ.LockPointLiveVersions(ctx, scope, root.Link.RootLinkID); lockErr != nil {
				return lockErr
			}

			_, revokeRootErr := pointLinksQ.RevokePointRoot(ctx, scope, root.Link.RootLinkID, time.Now().UTC())
			return revokeRootErr
		})
	}()
	wg.Wait()
	rotateResult := <-rotateErr
	revokeResult := <-revokeErr
	require.NoError(t, revokeResult)

	var activeCount int
	require.NoError(t, f.runtime.Pool.QueryRow(f.ctx, `
		SELECT count(*) FROM merchant_payment_links
		WHERE root_link_id=$1 AND status='active'`, root.Link.RootLinkID).Scan(&activeCount))
	require.LessOrEqual(t, activeCount, 1)
	if rotateResult == nil {
		require.Equal(t, 0, activeCount, "revoke after a winning rotation must retire the successor")
	}

	require.NoError(t, f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		_, rootReadErr := links.GetPublishedPointLinkByToken(ctx, conn, rootToken, time.Now().UTC())
		require.Error(t, rootReadErr, "original token remained usable after concurrent rotate/revoke")

		if rotateResult == nil {
			_, successorReadErr := links.GetPublishedPointLinkByToken(ctx, conn, successorToken, time.Now().UTC())
			require.Error(t, successorReadErr, "successor token remained usable after concurrent revoke")
		}

		return nil
	}))
}

func verifyPublishedPointCheckoutPreparation(
	t *testing.T,
	f *securityFixture,
	publication model.PublishedMerchantPointPaymentLink,
	shadowID model.MerchantPaymentLinkID,
	linkToken string,
) repo.PointCheckoutPreparation {
	t.Helper()

	customer := model.CustomerID(uuid.New())
	subject := model.ExternalSubjectID(uuid.New())
	_, err := f.admin.Exec(f.ctx, `
		WITH owner AS (INSERT INTO bnpl.credit_owners(national_code) VALUES ('7149036318') RETURNING id)
		INSERT INTO bnpl.customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
		SELECT $1,$2,$3,id,'IR','active' FROM owner`, customer, subject, uuid.New())
	require.NoError(t, err)
	token, err := model.GenerateCheckoutSessionToken(rand.Reader)
	require.NoError(t, err)

	now := time.Now().UTC()
	input := repo.PointCheckoutPreparation{
		Scope: publication.Scope, LinkID: publication.Link.ID, PublishedActivationRevision: publication.ActivationRevision,
		CustomerID: customer, CommandID: uuid.New(), AmountMinor: 5_000_000, Currency: model.IRRCurrency,
		Token: token, ReturnURL: "https://checkout.test/checkout/" + string(token), Now: now, ExpiresAt: now.Add(time.Minute),
	}
	prepare := func(in repo.PointCheckoutPreparation) (source model.PointCheckoutSource, err error) {
		err = f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				q := checkoutsessionrp.New().Tx(tx).(repo.CheckoutSessionPointTxQueryer)
				var prepareErr error
				source, prepareErr = q.PreparePointCheckout(ctx, in)
				if prepareErr != nil {
					return prepareErr
				}

				_, prepareErr = q.LockPointOfferSource(ctx, source)
				return prepareErr
			})
		})
		return source, err
	}

	created, err := prepare(input)
	require.NoError(t, err)
	require.Equal(t, publication.Link.ID, created.PaymentLinkVersionID)
	require.Equal(t, publication.Scope.AcceptancePointID, created.AcceptancePointID)
	require.Equal(t, customer, created.CustomerID)
	replayed, err := prepare(input)
	require.NoError(t, err)
	require.Equal(t, created, replayed)

	reader := checkoutsessionrp.New()
	owned := repo.PublishedPointBuyerSessionQuery{SessionToken: token, Subject: subject, LinkToken: linkToken, At: now}
	readSession := func(in repo.PublishedPointBuyerSessionQuery) (repo.PublishedPointBuyerSession, error) {
		var session repo.PublishedPointBuyerSession
		err := f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			var err error
			session, err = reader.ReadPublishedPointBuyerSession(ctx, conn, in)

			return err
		})

		return session, err
	}
	read, err := readSession(owned)
	require.NoError(t, err)
	require.Equal(t, created, read.Source)
	require.Equal(t, publication.ActivationRevision, read.ActivationRevision)
	require.True(t, read.SourceUsable)
	require.False(t, read.FinancialClaim)
	require.Nil(t, read.Session.DecisionID, "a newly prepared shared-link session must not invent a decision")
	require.Nil(t, read.Session.ContractID)
	require.False(t, read.SelectedPlan.IsValid())
	require.Empty(t, read.PlanKind)
	require.NotEmpty(t, read.Plans, "eligible plans remain visible before selection")

	wrongBuyer := owned
	wrongBuyer.Subject = model.ExternalSubjectID(uuid.New())
	_, err = readSession(wrongBuyer)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	wrongLink := owned
	wrongLink.LinkToken = uuid.NewString()
	_, err = readSession(wrongLink)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	for _, change := range []func(*repo.PointCheckoutPreparation){
		func(in *repo.PointCheckoutPreparation) { in.PublishedActivationRevision = 0 },
		func(in *repo.PointCheckoutPreparation) { in.PublishedActivationRevision++ },
		func(in *repo.PointCheckoutPreparation) { in.LinkID = shadowID },
	} {
		mismatch := input
		change(&mismatch)
		_, err := prepare(mismatch)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
	}

	var status string
	var noAttempt bool
	err = f.runtime.Pool.QueryRow(f.ctx, "SELECT status, confirmation_attempt_id IS NULL FROM checkout_sessions WHERE id=$1", created.SessionID).Scan(&status, &noAttempt)
	require.NoError(t, err)
	require.Equal(t, "open", status)
	require.True(t, noAttempt, "preparation has no payment authority")

	return input
}

func verifyConfirmedPointTerminalUpfrontFailureRecovery(
	t *testing.T,
	f *securityFixture,
	claim model.PointCheckoutFinancialConfirmation,
	withTx func(repo.TxHandler) error,
) {
	t.Helper()

	contracts := contractrp.New()
	var listed []model.ContractID
	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		ids, err := contracts.Tx(tx).ListConfirmedPointTerminalUpfrontFailureContractIDs(ctx, time.Now().UTC(), 25)
		if err != nil {
			return err
		}

		listed = ids
		return nil
	}))
	require.NotContains(t, listed, claim.ContractID, "confirmed pending contracts without unsuccessful payment evidence stay ineligible")

	installmentID := model.InstallmentID(uuid.New())
	attemptID := model.PaymentAttemptID(uuid.New())
	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO installments (
				id, decision_id, contract_id, customer_id, merchant_profile_id, installment_order, currency,
				principal_amount_minor, total_amount_minor, due_at, status, collections_policy_id,
				collections_policy_version, collections_default_after_days
			) SELECT $1,decision_id,id,customer_id,merchant_profile_id,1,'IRR',100,100,now(),'offered',
				'collections_default','v3',90 FROM contracts WHERE id=$2`,
			installmentID,
			claim.ContractID,
		)
		if err != nil {
			return err
		}

		_, err = tx.Exec(ctx, `
			INSERT INTO payment_attempts (
				id,contract_id,installment_id,amount_minor,currency,purpose,success_return_url,failure_return_url,
				cancel_return_url,state,channel,idempotency_key,request_fingerprint
			) VALUES($1,$2,$3,100,'IRR','checkout_first_installment',
				'https://checkout.test','https://checkout.test','https://checkout.test','created','gateway',
				'point-terminal-fixture','sha256:' || repeat('b',64))`,
			attemptID,
			claim.ContractID,
			installmentID,
		)
		if err != nil {
			return err
		}

		_, err = tx.Exec(ctx, `
			INSERT INTO payment_attempt_items(payment_attempt_id,item_type,source_id,amount_minor,effect)
			VALUES($1,'principal',$2,100,'debit')`,
			attemptID,
			installmentID,
		)
		return err
	}))

	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		ids, err := contracts.Tx(tx).ListConfirmedPointTerminalUpfrontFailureContractIDs(ctx, time.Now().UTC(), 25)
		if err != nil {
			return err
		}

		listed = ids
		return nil
	}))
	require.NotContains(t, listed, claim.ContractID, "unresolved created attempts are not terminal evidence")

	_, err := f.runtime.Pool.Exec(f.ctx, `
		UPDATE payment_attempts
		SET state='failed', failed_at=clock_timestamp(), failure_code='provider_failed',
			financial_outcome_resolved=true, updated_at=clock_timestamp()
		WHERE id=$1`, attemptID)
	require.NoError(t, err)

	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		ids, err := contracts.Tx(tx).ListConfirmedPointTerminalUpfrontFailureContractIDs(ctx, time.Now().UTC(), 25)
		if err != nil {
			return err
		}

		listed = ids
		return nil
	}))
	require.Contains(t, listed, claim.ContractID)

	recovery, err := checkoutsessionuc.NewPointTerminalRecoveryUseCase(
		f.runtime,
		checkoutsessionrp.New(),
		customerprofilerp.New(),
		contracts,
		paymentattemptrp.New(),
		installmentrp.New(),
		installmentchargerp.New(),
		adapterclock.NewFixed(time.Now().UTC().Add(24*time.Hour), time.UTC),
		25,
	)
	require.NoError(t, err)
	recovered, err := recovery.RecoverConfirmedPointTerminalUpfrontFailures(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, recovered)

	var status string
	require.NoError(t, f.runtime.Pool.QueryRow(f.ctx, "SELECT status FROM contracts WHERE id=$1", claim.ContractID).Scan(&status))
	require.Equal(t, string(model.CanceledContractStatus), status)
	require.NoError(t, f.runtime.Pool.QueryRow(f.ctx, "SELECT status FROM installments WHERE id=$1", installmentID).Scan(&status))
	require.Equal(t, "expired", status)

	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		ids, err := contracts.Tx(tx).ListConfirmedPointTerminalUpfrontFailureContractIDs(ctx, time.Now().UTC(), 25)
		if err != nil {
			return err
		}

		listed = ids
		return nil
	}))
	require.NotContains(t, listed, claim.ContractID)

	nextDecision := model.DecisionID(uuid.New())
	nextContract := model.ContractID(uuid.New())
	_, err = f.runtime.Pool.Exec(f.ctx, `
		INSERT INTO decisions(id,type,target_type,target_id,outcome,policy_id,policy_version,jurisdiction,actor_type,expires_at,decided_at)
		SELECT $1,type,target_type,target_id,outcome,policy_id,policy_version,jurisdiction,actor_type,expires_at,decided_at
		FROM decisions WHERE id=$2`,
		nextDecision,
		claim.DecisionID,
	)
	require.NoError(t, err)
	_, err = f.runtime.Pool.Exec(f.ctx, `
		INSERT INTO contracts(
			id,decision_id,checkout_key,customer_id,credit_account_id,merchant_profile_id,purchase_channel,
			credit_kind,financing_plan_version_id,financing_plan_code,agreement_id,agreement_template_id,agreement_template_version,
			currency,requested_amount_minor,approved_financed_amount_minor,installment_count,
			payable_now_amount_minor,remaining_principal_amount_minor,status,expires_at
		) SELECT $1,$2,$3,customer_id,credit_account_id,merchant_profile_id,'online',
			credit_kind,financing_plan_version_id,financing_plan_code,agreement_id,agreement_template_id,agreement_template_version,
			currency,requested_amount_minor,approved_financed_amount_minor,installment_count,
			payable_now_amount_minor,remaining_principal_amount_minor,'payment_pending',expires_at
		FROM contracts WHERE id=$4`,
		nextContract,
		nextDecision,
		"subsequent-"+nextContract.String(),
		claim.ContractID,
	)
	require.NoError(t, err, "canceling the unsuccessful pending contract must release the Credit Owner purchase gate")
}

//go:build development && integration

package invariants

import (
	"context"
	"crypto/rand"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestPointPaymentLinkPublicationRequiresExactCurrentActivation(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))

	owner := insertAcceptancePointProfile(t, f)
	masterID := insertPointActivationMaster(t, f, owner)
	testPointAnnexIssuanceEvidence(t, f, owner, masterID)

	var (
		pointID model.MerchantAcceptancePointID
		signer  model.SubjectID
		proof   model.PointActivationEvidence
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
		&proof.PlanVersionID,
		&proof.Master.ID,
		&proof.Master.TemplateID,
		&proof.Master.TemplateVersion,
		&proof.Master.DocumentSHA256,
		&proof.MasterConsentCommandID,
		&proof.Annex.ID,
		&proof.Annex.TemplateID,
		&proof.Annex.TemplateVersion,
		&proof.Annex.DocumentSHA256,
		&proof.AnnexConsentCommandID,
	)
	require.NoError(t, err)

	policiesAt := time.Now().UTC().Truncate(time.Microsecond)
	proof.CommissionPolicy = insertActivationPointPolicy(t, f, pointID, "merchant_commission", policiesAt)
	proof.SettlementPolicy = insertActivationPointPolicy(t, f, pointID, "merchant_settlement", policiesAt)
	proof.ApprovalRevision = 1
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
			return q.RecordTransition(ctx, ev)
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

			return q.RecordTransition(ctx, ev)
		}))
	}

	transition(model.SuspendedAcceptancePointStatus)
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
	_, err = create(
		scope,
		nextRevision,
		time.Now().UTC(),
		model.MerchantPaymentLinkID(uuid.New()),
		uuid.NewString(),
	)
	require.NoError(t, err)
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
	require.Equal(t, "unavailable", status)
	require.True(t, noAttempt, "preparation has no payment authority")

	return input
}

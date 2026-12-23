//go:build development && integration

package checkoutsessionuc

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantoutletrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/domaincapability"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
)

func TestPostgreSQLPaymentLinkCheckoutConcurrentReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool := openPaymentLinkCheckoutPostgres(t, ctx)
	now := time.Date(
		2026,
		time.December,
		9,
		10,
		0,
		0,
		0,
		time.UTC,
	)
	fixture := newPaymentLinkCheckoutFixture(t, ctx, pool, now)
	link := fixture.newRoot(t, ctx, pool)
	input := CreateFromPaymentLinkInput{
		Link: link, RequestedAmountMinor: 50000000, Currency: model.IRRCurrency,
		IdempotencyKey: "checkout-retry-1", ExternalSubjectID: model.ExternalSubjectID(uuid.New()),
	}
	crs := paymentLinkIntegrationCustomer{output: extcustomer.ResolveBySubjectOutput{
		ExternalCustomerID: model.ExternalCustomerID(uuid.New()), Status: extcustomer.ActiveStatus,
		NationalCode: new(fmt.Sprintf("%010d", uuid.New().ID())),
	}}

	created := runPaymentLinkCheckoutReplayRace(
		t,
		ctx,
		pool,
		now,
		input,
		crs,
		paymentLinkCheckoutReference(link),
	)

	second := fixture.newRoot(t, ctx, pool)
	newRoot := input
	newRoot.Link = second
	secondUC := newPaymentLinkCheckoutIntegrationUseCase(
		t,
		pool,
		now,
		crs,
		paymentLinkCheckoutReference(second),
	)
	otherRoot, err := secondUC.CreateFromPaymentLink(ctx, newRoot)
	require.NoError(t, err)
	require.Equal(t, CreateResultCreated, otherRoot.Result)
	require.NotEqual(t, created.ID, otherRoot.Session.ID)
	require.NotEqual(t, created.MerchantOrderID, otherRoot.Session.MerchantOrderID)

	secondCustomer := input
	secondCustomer.ExternalSubjectID = model.ExternalSubjectID(uuid.New())
	otherCRS := paymentLinkIntegrationCustomer{output: extcustomer.ResolveBySubjectOutput{
		ExternalCustomerID: model.ExternalCustomerID(uuid.New()),
		Status:             extcustomer.ActiveStatus,
		// Independent profiles under one legal person still have separate keys.
		NationalCode: crs.output.NationalCode,
	}}
	otherUC := newPaymentLinkCheckoutIntegrationUseCase(
		t,
		pool,
		now,
		otherCRS,
		paymentLinkCheckoutReference(link),
	)
	otherCustomer, err := otherUC.CreateFromPaymentLink(ctx, secondCustomer)
	require.NoError(t, err)
	require.Equal(t, CreateResultCreated, otherCustomer.Result)
	require.NotEqual(t, created.ID, otherCustomer.Session.ID)
	require.NotEqual(t, created.CustomerID, otherCustomer.Session.CustomerID)

	require.NotEqual(t, created.MerchantOrderID, otherCustomer.Session.MerchantOrderID)

	outletFixture := fixture.newOutlet(t, ctx, pool)
	outletLink := outletFixture.newRoot(t, ctx, pool)
	outletInput := input
	outletInput.Link = outletLink
	outletUC := newPaymentLinkCheckoutIntegrationUseCase(
		t,
		pool,
		now,
		crs,
		paymentLinkCheckoutReference(outletLink),
	)
	otherOutlet, err := outletUC.CreateFromPaymentLink(ctx, outletInput)
	require.NoError(t, err)
	require.Equal(t, CreateResultCreated, otherOutlet.Result)
	require.Equal(t, created.MerchantProfileID, otherOutlet.Session.MerchantProfileID)
	require.NotEqual(t, created.MerchantOutletID, otherOutlet.Session.MerchantOutletID)
	require.NotEqual(t, created.MerchantOrderID, otherOutlet.Session.MerchantOrderID)

	rotated := fixture.rotate(t, ctx, pool, link)
	rotatedInput := input
	rotatedInput.Link = rotated
	rotatedUC := newPaymentLinkCheckoutIntegrationUseCase(
		t,
		pool,
		now,
		crs,
		paymentLinkCheckoutReference(rotated),
	)
	_, err = rotatedUC.CreateFromPaymentLink(ctx, rotatedInput)
	requireCerr(t, err, cerr.CodeIdempotencyConflict, "error.idempotency_key_conflicts_with_an_existing_request")

	var count int
	row := pool.QueryRow(ctx, "SELECT count(*) FROM bnpl.checkout_sessions WHERE merchant_payment_link_id=$1", rotated.ID)
	require.NoError(t, row.Scan(&count))
	require.Zero(t, count, "replay through a rotated version must not create a new checkout")

	original, err := rotatedUC.CreateFromPaymentLink(ctx, input)
	require.NoError(t, err)
	require.Equal(t, CreateResultAlreadyExists, original.Result)
	require.Equal(t, created.ID, original.Session.ID)
	require.Equal(t, &link.ID, original.Session.MerchantPaymentLinkID)
}

func TestPostgreSQLPaymentLinkCheckoutCannotCommitAfterGraceExpiry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool := openPaymentLinkCheckoutPostgres(t, ctx)
	now := time.Date(2026, time.December, 9, 10, 0, 0, 0, time.UTC)
	fixture := newPaymentLinkCheckoutFixture(t, ctx, pool, now)
	link := fixture.newRoot(t, ctx, pool)
	crs := paymentLinkIntegrationCustomer{output: extcustomer.ResolveBySubjectOutput{
		ExternalCustomerID: model.ExternalCustomerID(uuid.New()),
		Status:             extcustomer.ActiveStatus,
		NationalCode:       new(fmt.Sprintf("%010d", uuid.New().ID())),
	}}
	createdUC := newPaymentLinkCheckoutIntegrationUseCase(
		t,
		pool,
		now,
		crs,
		paymentLinkCheckoutReference(link),
	)
	created, err := createdUC.CreateFromPaymentLink(ctx, CreateFromPaymentLinkInput{
		Link:                 link,
		RequestedAmountMinor: 50000000,
		Currency:             model.IRRCurrency,
		IdempotencyKey:       "checkout-before-expiry",
		ExternalSubjectID:    model.ExternalSubjectID(uuid.New()),
	})
	require.NoError(t, err)
	require.Equal(t, CreateResultCreated, created.Result)

	_ = fixture.rotate(t, ctx, pool, link)
	expired := reloadPaymentLinkCheckoutSource(t, ctx, pool, link.ID)
	require.Equal(t, model.RetiringMerchantPaymentLinkStatus, expired.Status)

	later := now.Add(time.Hour)
	laterUC := newPaymentLinkCheckoutIntegrationUseCase(
		t,
		pool,
		later,
		crs,
		paymentLinkCheckoutReference(expired),
	)
	_, err = laterUC.CreateFromPaymentLink(ctx, CreateFromPaymentLinkInput{
		Link:                 expired,
		RequestedAmountMinor: 50000000,
		Currency:             model.IRRCurrency,
		IdempotencyKey:       "checkout-after-expiry",
		ExternalSubjectID:    model.ExternalSubjectID(uuid.New()),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	_, err = laterUC.ConfirmPaymentLink(ctx, ConfirmPaymentLinkInput{
		Token:              created.Session.PublicToken,
		ExternalCustomerID: crs.output.ExternalCustomerID,
		PaymentLinkID:      link.ID,
	})
	requireCerr(t, err, cerr.CodeForbidden, "error.new_checkout_not_allowed")

	session, err := laterUC.GetPaymentLinkSession(ctx, GetPaymentLinkSessionInput{
		Token:              created.Session.PublicToken,
		ExternalCustomerID: crs.output.ExternalCustomerID,
		PaymentLinkID:      link.ID,
	})
	require.NoError(t, err)
	require.Equal(t, created.Session.ID, session.Session.ID)
	require.False(t, session.NewCommitmentAllowed)
}

func reloadPaymentLinkCheckoutSource(
	t *testing.T,
	ctx context.Context,
	pool *postgres.Pool,
	id model.MerchantPaymentLinkID,
) model.MerchantPaymentLink {
	t.Helper()

	var link model.MerchantPaymentLink
	err := pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		linkQ := merchantpaymentlinkrp.New().Conn(conn)
		found, getErr := linkQ.GetByID(ctx, id)
		link = found

		return getErr
	})
	require.NoError(t, err)

	return link
}

func TestPostgreSQLPaymentLinkCheckoutWaitsForRootRevocation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool := openPaymentLinkCheckoutPostgres(t, ctx)
	now := time.Date(
		2026,
		time.December,
		9,
		10,
		0,
		0,
		0,
		time.UTC,
	)
	fixture := newPaymentLinkCheckoutFixture(t, ctx, pool, now)
	link := fixture.newRoot(t, ctx, pool)

	blocker, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer func() {
		rollbackErr := blocker.Rollback(ctx)
		if rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			t.Errorf("roll back revocation fixture: %v", rollbackErr)
		}
	}()

	var blockerPID int
	row := blocker.QueryRow(ctx, "SELECT pg_backend_pid()")
	require.NoError(t, row.Scan(&blockerPID))
	_, err = blocker.Exec(ctx, "UPDATE bnpl.merchant_payment_links SET status='revoked' WHERE id=$1", link.ID)
	require.NoError(t, err)

	crs := paymentLinkIntegrationCustomer{output: extcustomer.ResolveBySubjectOutput{
		ExternalCustomerID: model.ExternalCustomerID(uuid.New()), Status: extcustomer.ActiveStatus,
		NationalCode: new(fmt.Sprintf("%010d", uuid.New().ID())),
	}}
	uc := newPaymentLinkCheckoutIntegrationUseCase(
		t,
		pool,
		now,
		crs,
		paymentLinkCheckoutReference(link),
	)
	done := make(chan error, 1)
	go func() {
		_, err := uc.CreateFromPaymentLink(ctx, CreateFromPaymentLinkInput{
			Link: link, RequestedAmountMinor: 100, Currency: model.IRRCurrency,
			IdempotencyKey: "will-recheck-root", ExternalSubjectID: model.ExternalSubjectID(uuid.New()),
		})
		done <- err
	}()

	require.Eventually(t, func() bool {
		var waiting bool
		active := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_stat_activity "+
			"WHERE $1 = ANY(pg_blocking_pids(pid)) AND query LIKE '%merchant_payment_links%')", blockerPID)
		return active.Scan(&waiting) == nil && waiting
	}, 5*time.Second, 20*time.Millisecond, "checkout must wait on PostgreSQL's root fence")

	require.NoError(t, blocker.Commit(ctx))
	select {
	case err = <-done:
		require.ErrorIs(t, err, merchantadmission.ErrDenied)

	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	var persisted bool
	row = pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM bnpl.customer_profiles WHERE external_customer_id=$1)",
		crs.output.ExternalCustomerID)
	require.NoError(t, row.Scan(&persisted))
	require.False(t, persisted, "rejected originator leaves no customer profile")
	row = pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM bnpl.checkout_sessions WHERE merchant_payment_link_id=$1)", link.ID)
	require.NoError(t, row.Scan(&persisted))
	require.False(t, persisted, "revoked root cannot leave an admitted checkout")
}

func openPaymentLinkCheckoutPostgres(t *testing.T, ctx context.Context) *postgres.Pool {
	t.Helper()

	dsn := os.Getenv("COLLECTIONS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("disposable PostgreSQL integration database not configured")
	}

	config, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	config.ConnConfig.RuntimeParams["search_path"] = "bnpl, pg_catalog"

	pool, err := postgres.NewPool(ctx, config)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	return pool
}

func runPaymentLinkCheckoutReplayRace(
	t *testing.T,
	ctx context.Context,
	pool *postgres.Pool,
	now time.Time,
	input CreateFromPaymentLinkInput,
	crs paymentLinkIntegrationCustomer,
	reference paymentLinkIntegrationReference,
) model.CheckoutSession {
	t.Helper()

	reachedPreflight := make(chan struct{})
	allowPreflight := make(chan struct{})
	contenderReference := reference
	contenderReference.pause = func(ctx context.Context) error {
		close(reachedPreflight)

		select {
		case <-allowPreflight:
			return nil

		case <-ctx.Done():
			return ctx.Err()
		}
	}
	contender := newPaymentLinkCheckoutIntegrationUseCase(
		t,
		pool,
		now,
		crs,
		contenderReference,
	)
	hiddenReplay := &paymentLinkStaleCheckoutRead{CheckoutSession: contender.checkoutSession}
	contender.checkoutSession = hiddenReplay
	type callResult struct {
		output CreateFromPaymentLinkOutput
		err    error
	}
	done := make(chan callResult, 1)
	go func() {
		output, err := contender.CreateFromPaymentLink(ctx, input)
		done <- callResult{output: output, err: err}
	}()

	select {
	case <-reachedPreflight:

	case premature := <-done:
		t.Fatalf("contender did not reach preflight: %v", premature.err)

	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	winner := newPaymentLinkCheckoutIntegrationUseCase(
		t,
		pool,
		now,
		crs,
		reference,
	)
	created, err := winner.CreateFromPaymentLink(ctx, input)
	close(allowPreflight)
	require.NoError(t, err)
	require.Equal(t, CreateResultCreated, created.Result)

	var replay callResult
	select {
	case replay = <-done:

	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	require.NoError(t, replay.err)
	require.True(t, hiddenReplay.observed.Load(), "the raced insert must run against an already committed winner")
	require.Equal(t, CreateResultAlreadyExists, replay.output.Result)
	require.Equal(t, created.Session.ID, replay.output.Session.ID)
	require.Equal(t, created.Session.PublicToken, replay.output.Session.PublicToken)

	changed := input
	changed.RequestedAmountMinor++
	_, err = winner.CreateFromPaymentLink(ctx, changed)
	requireCerr(t, err, cerr.CodeIdempotencyConflict, "error.idempotency_key_conflicts_with_an_existing_request")

	var count, financial int
	row := pool.QueryRow(ctx, "SELECT count(*), count(*) FILTER (WHERE decision_id IS NOT NULL OR contract_id IS NOT NULL) "+
		"FROM bnpl.checkout_sessions WHERE merchant_payment_link_id=$1", input.Link.ID)
	require.NoError(t, row.Scan(&count, &financial))
	require.Equal(t, 1, count)
	require.Zero(t, financial)

	return created.Session
}

type paymentLinkIntegrationCustomer struct {
	output extcustomer.ResolveBySubjectOutput
}

func (c paymentLinkIntegrationCustomer) ResolveBySubject(
	context.Context,
	extcustomer.ResolveBySubjectInput,
) (extcustomer.ResolveBySubjectOutput, error) {
	return c.output, nil
}

type paymentLinkIntegrationReference struct {
	extmerchant.ReferenceClient
	facts extmerchant.OutletRef
	pause func(context.Context) error
}

func (r paymentLinkIntegrationReference) GetMerchant(
	_ context.Context,
	merchant model.ExternalMerchantID,
) (extmerchant.MerchantRef, error) {
	return extmerchant.MerchantRef{
		MerchantID:           merchant,
		ContractingSubjectID: agreementfixture.ContractingSubjectID,
		CommercialStatus:     extmerchant.OperationalStatusActive,
		AggregateVersion:     r.facts.Versions.MerchantAggregateVersion,
	}, nil
}

func (r paymentLinkIntegrationReference) GetOutlet(
	ctx context.Context,
	_ model.ExternalMerchantID,
	_ model.ExternalOutletID,
) (extmerchant.OutletRef, error) {
	if r.pause != nil {
		err := r.pause(ctx)
		if err != nil {
			return extmerchant.OutletRef{}, err
		}
	}

	return r.facts, nil
}

type paymentLinkStaleCheckoutRead struct {
	repo.CheckoutSession
	observed atomic.Bool
}

func (r *paymentLinkStaleCheckoutRead) Tx(tx repo.Tx) repo.CheckoutSessionTxQueryer {
	queryer := r.CheckoutSession.Tx(tx)

	return paymentLinkStaleCheckoutQueryer{CheckoutSessionTxQueryer: queryer, observed: &r.observed}
}

// paymentLinkStaleCheckoutQueryer forces a stale application snapshot in the
// test. The insert, unique-constraint error, rollback, and fresh recovery read
// all use the real PostgreSQL adapter.
type paymentLinkStaleCheckoutQueryer struct {
	repo.CheckoutSessionTxQueryer
	observed *atomic.Bool
}

func (q paymentLinkStaleCheckoutQueryer) GetByMerchantIdempotencyKey(
	ctx context.Context,
	merchantID model.MerchantProfileID,
	key string,
) (model.CheckoutSession, error) {
	session, err := q.CheckoutSessionTxQueryer.GetByMerchantIdempotencyKey(ctx, merchantID, key)
	if err == nil && q.observed.CompareAndSwap(false, true) {
		return model.CheckoutSession{}, cerr.ResourceNotFound(nil)
	}

	return session, err
}

func newPaymentLinkCheckoutIntegrationUseCase(
	t *testing.T,
	pool *postgres.Pool,
	now time.Time,
	crs paymentLinkIntegrationCustomer,
	reference paymentLinkIntegrationReference,
) *UseCase {
	t.Helper()

	clock := adapterclock.NewFixed(now, time.UTC)
	outlets := merchantoutletrp.New()
	guard, err := merchantadmission.NewPaymentLinkGuard(
		merchantpaymentlinkrp.New(),
		outlets,
		merchantreferenceversionrp.New(),
		reference,
		clock,
	)
	require.NoError(t, err)

	jurisdictions, err := domaincapability.NewJurisdictions([]model.Jurisdiction{model.IRJurisdiction})
	require.NoError(t, err)

	return &UseCase{
		pool: pool, checkoutSession: checkoutsessionrp.New(), merchantProfile: merchantprofilerp.New(),
		merchantOutlet: outlets, customerProfile: customerprofilerp.New(), customerSubjectResolver: crs,
		paymentLinkAdmission: guard, clock: clock, jurisdictions: jurisdictions, random: rand.Reader,
		checkoutURLs: mustHarnessCheckoutURLs(t), ttl: 30 * time.Minute,
	}
}

type paymentLinkCheckoutFixture struct {
	source model.MerchantPaymentLink
	now    time.Time
}

func newPaymentLinkCheckoutFixture(
	t *testing.T,
	ctx context.Context,
	pool *postgres.Pool,
	now time.Time,
) paymentLinkCheckoutFixture {
	t.Helper()

	source := model.MerchantPaymentLink{
		MerchantProfileID: model.MerchantProfileID(uuid.New()), ExternalMerchantID: model.ExternalMerchantID(uuid.New()),
		PurchaseChannel: model.PaymentLinkPurchaseChannel, Status: model.ActiveMerchantPaymentLinkStatus, ValidFrom: now,
	}

	_, err := pool.Exec(ctx, "INSERT INTO bnpl.merchant_profiles "+
		"(id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction) "+
		"VALUES($1,$2,'Phase 6 integration','active','low',12,'IR')", source.MerchantProfileID, source.ExternalMerchantID)
	require.NoError(t, err)

	fixture := paymentLinkCheckoutFixture{source: source, now: now}

	return fixture.newOutlet(t, ctx, pool)
}

func (f paymentLinkCheckoutFixture) newOutlet(t *testing.T, ctx context.Context, pool *postgres.Pool) paymentLinkCheckoutFixture {
	t.Helper()

	source := f.source
	source.MerchantOutletID = model.MerchantOutletID(uuid.New())
	source.ExternalOutletID = model.ExternalOutletID(uuid.New())

	_, err := pool.Exec(
		ctx,
		"INSERT INTO bnpl.merchant_outlets "+
			"(id,merchant_profile_id,external_merchant_id,external_outlet_id,status,presences,jurisdiction) "+
			"VALUES($1,$2,$3,$4,'active','[\"VIRTUAL\"]','IR')",
		source.MerchantOutletID,
		source.MerchantProfileID,
		source.ExternalMerchantID,
		source.ExternalOutletID,
	)
	require.NoError(t, err)

	return paymentLinkCheckoutFixture{source: source, now: f.now}
}

func (f paymentLinkCheckoutFixture) newRoot(t *testing.T, ctx context.Context, pool *postgres.Pool) model.MerchantPaymentLink {
	t.Helper()

	link := f.source
	link.ID = model.MerchantPaymentLinkID(uuid.New())
	link.RootLinkID = link.ID
	link.Version = 1
	token, err := merchantpaymentlink.GeneratePublicToken(rand.Reader)
	require.NoError(t, err)

	_, err = pool.Exec(
		ctx,
		"INSERT INTO bnpl.merchant_payment_links "+
			"(id,merchant_profile_id,merchant_outlet_id,external_merchant_id,external_outlet_id,"+
			"public_token,root_link_id,version,status,valid_from) "+
			"VALUES($1,$2,$3,$4,$5,$6,$1,1,'active',$7)",
		link.ID,
		link.MerchantProfileID,
		link.MerchantOutletID,
		link.ExternalMerchantID,
		link.ExternalOutletID,
		token,
		f.now,
	)
	require.NoError(t, err)

	return link
}

func (f paymentLinkCheckoutFixture) rotate(
	t *testing.T,
	ctx context.Context,
	pool *postgres.Pool,
	source model.MerchantPaymentLink,
) model.MerchantPaymentLink {
	t.Helper()

	rotated := source
	rotated.ID = model.MerchantPaymentLinkID(uuid.New())
	rotated.Version = source.Version + 1
	rotated.PreviousLinkID = &source.ID
	rotated.CreatedAt = f.now
	token, err := merchantpaymentlink.GeneratePublicToken(rand.Reader)
	require.NoError(t, err)
	rotated.PublicToken = token

	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			links := merchantpaymentlinkrp.New()
			q := links.Tx(tx)
			_, err := q.LockByID(ctx, source.RootLinkID)
			if err != nil {
				return err
			}

			_, err = q.MarkRetiring(ctx, source.ID, f.now.Add(time.Hour), f.now)
			if err != nil {
				return err
			}

			_, err = q.Create(ctx, rotated)

			return err
		})
	})
	require.NoError(t, err)

	return rotated
}

func paymentLinkCheckoutReference(link model.MerchantPaymentLink) paymentLinkIntegrationReference {
	return paymentLinkIntegrationReference{facts: extmerchant.OutletRef{
		MerchantID: link.ExternalMerchantID, OutletID: link.ExternalOutletID,
		Presences: []model.OutletPresence{model.OutletPresenceVirtual}, Status: extmerchant.OperationalStatusActive, AggregateVersion: 1,
		Versions: extmerchant.ReferenceVersions{MerchantAggregateVersion: 1, OutletAggregateVersion: 1},
	}}
}

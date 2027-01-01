//go:build integration && development

package collectionsuc

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"

	"github.com/parstis/bnpl-backend/test/support/contractfixture"

	"github.com/gin-gonic/gin"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/inboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	reconciliationevent "github.com/parstis/bnpl-backend/pkg/core/event/installmentpaymentreconciliation"
	fc "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	cancellation "github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	checkoutcatalog "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	collectionsv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v1"
	collectionsv2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v2"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/saga"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	reconciliationuc "github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentreconciliationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"

	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/collectionscaserp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerrestrictionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/defaultepisoderp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/outboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/repaymentreminderrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/shortlinkrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/shortlinkrs"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	reminderv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/repaymentreminder/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/shortlinkdestination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/paymentattemptreconciliationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentreminderuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/shortlinkuc"

	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
)

type rejectingOutbox struct{ repo.Outbox }

func (r rejectingOutbox) Tx(tx repo.Tx) repo.OutboxTxQueryer {
	return rejectingOutboxQuery{r.Outbox.Tx(tx)}
}

type rejectingOutboxQuery struct{ repo.OutboxTxQueryer }

func (rejectingOutboxQuery) Create(context.Context, repo.CreateOutboxMessage) (model.OutboxMessage, error) {
	return model.OutboxMessage{}, fmt.Errorf("injected outbox failure")
}

// Every scenario owns a unique schema in an explicitly supplied disposable
// database. No scenario reads another test's history or performs broad cleanup.
type collectionsFixture struct {
	ctx    context.Context
	pool   *postgres.Pool
	uc     *UseCase
	now    time.Time
	clk    adapterclock.Fixed
	exec   func(*testing.T, string, ...any)
	scalar func(*testing.T, string, ...any) int
	seed   func(*testing.T) (model.CustomerID, uuid.UUID)
}

func newCollectionsFixture(t *testing.T, locations ...*time.Location) *collectionsFixture {
	location := time.UTC
	if len(locations) > 0 {
		location = locations[0]
	}
	t.Helper()
	dsn := os.Getenv("COLLECTIONS_TEST_DATABASE_URL")
	require.NotEmpty(t, dsn, "provide a disposable PostgreSQL database")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	schema := "bnpl_it_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.ConnConfig.RuntimeParams["timezone"] = location.String()
	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	// Baseline DDL is shared with the existing integration/E2E infrastructure.
	ddl, err := os.ReadFile("../../../adapter/db/postgres/migrationsrp/000_schema.sql")
	require.NoError(t, err)
	_, err = pool.Pool.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	// Financial triggers and Collections constraints are part of the complete
	// pre-release baseline; never replay old migrations in fresh fixtures.
	baseline := strings.SplitN(string(ddl), "-- MANAGED DATABASE PERMISSIONS: canonical initial grants (pre-release)", 2)[0]
	baseline = rewriteFixtureSchemaSQL(baseline, schema)
	_, err = pool.Pool.Exec(ctx, baseline)
	require.NoError(t, err)
	_, err = pool.Pool.Exec(ctx, financingplanfixture.SeedSQL)
	require.NoError(t, err)
	_, err = pool.Pool.Exec(ctx, agreementfixture.SeedTemplateSQL)
	require.NoError(t, err)

	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	clk := adapterclock.NewFixed(now, location)
	uc, err := New(
		pool,
		customerprofilerp.New(),
		installmentrp.New(),
		decisionrp.New(),
		defaultepisoderp.New(),
		customerrestrictionrp.New(),
		collectionscaserp.New(),
		outboxrp.New(),
		clk,
		uuidgen.New(),
		sha256fingerprint.New(),
		metricsnoop.New(),
		"bnpl.audit.events.v1",
		10,
		currentTestPolicies(location),
		creditaccountrp.NewSharedCredit(),
		managedpolicyfixture.NewRuntime(t, clk),
	)
	require.NoError(t, err)
	exec := func(t *testing.T, sql string, args ...any) {
		t.Helper()
		_, e := pool.Pool.Exec(ctx, sql, args...)
		require.NoError(t, e)
	}
	scalar := func(t *testing.T, sql string, args ...any) int {
		t.Helper()
		var n int
		require.NoError(t, pool.Pool.QueryRow(ctx, sql, args...).Scan(&n))
		return n
	}
	seed := func(t *testing.T) (model.CustomerID, uuid.UUID) {
		t.Helper()
		customer, merchant, account, decision, contract, installment, agreementID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
		exec(t, `WITH created_credit_owner AS (
  INSERT INTO credit_owners(national_code) VALUES (lpad((floor(random()*10000000000)::bigint)::text,10,'0'))
  RETURNING id
) INSERT INTO customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
SELECT $1,$2,$3,id,'IR','active' FROM created_credit_owner`, customer, uuid.New(), uuid.New())
		exec(t, `INSERT INTO merchant_profiles(id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction) VALUES($1,$2,'test','active','low',12,'IR')`, merchant, uuid.New())
		exec(t, agreementfixture.InsertHistoricalMerchantAgreementSQL, merchant, agreementID)
		// Installment/contract lineage must reference a Checkout Policy so
		// repaymentreminderuc can resolve Reminder.LeadDays. Collections
		// restriction decisions are created later by AssessCustomer.
		exec(t, `INSERT INTO decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,decided_at,idempotency_key,idempotency_fingerprint) VALUES($1,'credit_limit','customer_profile',$2,'approved',ARRAY['CHECKOUT_APPROVED'],'checkout_contract_approval','v1','IR','system',$3,$4,$5)`, decision, customer, now, uuid.NewString(), "sha256:"+fmt.Sprintf("%064x", 1))
		exec(t, `INSERT INTO credit_accounts(id,customer_id,currency,status,effective_from) VALUES($1,$2,'IRR','active',$3)`, account, customer, now)
		exec(t, `INSERT INTO contracts(id,decision_id,checkout_key,customer_id,credit_account_id,merchant_profile_id,purchase_channel,credit_kind,financing_plan_version_id,financing_plan_code,agreement_id,agreement_template_id,agreement_template_version,currency,requested_amount_minor,approved_financed_amount_minor,installment_count,payable_now_amount_minor,remaining_principal_amount_minor,status,expires_at,activated_at) VALUES($1,$2,$3,$4,$5,$6,'online','pay_in_installments','07cbd6bd-3c49-4b1f-bb3e-d421860e900e','pay_in_3',$8,'a1111111-1111-4111-8111-111111111101',1,'IRR',100,100,2,0,100,'active',$7,$7)`, contract, decision, uuid.NewString(), customer, account, merchant, now, agreementID)
		for order := 1; order <= 2; order++ {
			id := installment
			due := now.Add(-73 * time.Hour)
			if order == 2 {
				id = uuid.New()
				due = now.Add(30 * 24 * time.Hour)
			}
			// DefaultAfterDays=0 keeps these lifecycle scenarios at the overdue
			// boundary so fixtures do not need a 90-day backdated due_at.
			exec(t, `INSERT INTO installments(id,decision_id,contract_id,customer_id,merchant_profile_id,installment_order,currency,principal_amount_minor,total_amount_minor,due_at,grace_period_days,collections_policy_id,collections_policy_version,collections_default_after_days,status) VALUES($1,$2,$3,$4,$5,$6,'IRR',100,100,$7,2,'collections_default','v3',0,'scheduled')`, id, decision, contract, customer, merchant, order, due)
		}
		return model.CustomerID(customer), installment
	}
	return &collectionsFixture{ctx: ctx, pool: pool, uc: uc, now: now, clk: clk, exec: exec, scalar: scalar, seed: seed}
}
func currentTestPolicies(loc *time.Location) *collections.Registry {
	r, _ := collections.NewRegistry(
		collectionsv3.New(loc),
		collectionsv2.New(loc),
		collectionsv1.New(),
	)
	return r
}

func TestPostgreSQLCollections_DefaultEntryConcurrencyAndRecoveryLineage(t *testing.T) {
	f := newCollectionsFixture(t)
	ctx, pool, uc, now, exec, scalar, seed := f.ctx, f.pool, f.uc, f.now, f.exec, f.scalar, f.seed

	customer, installment := seed(t)
	// The read-only guard closes the task-delay gap without persisting a transition.
	require.Error(t, pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, e := customerprofilerp.New().Tx(tx).LockByID(ctx, customer)
			if e != nil {
				return e
			}
			return uc.AssertNewCreditAllowed(ctx, tx, customer, now)
		})
	}))
	require.Equal(t, 0, scalar(t, `SELECT count(*) FROM default_episodes WHERE customer_id=$1`, customer))
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := uc.AssessCustomer(ctx, customer); results <- e }()
	}
	wg.Wait()
	close(results)
	for e := range results {
		require.NoError(t, e)
	}
	for _, table := range []string{"default_episodes", "customer_restrictions", "collections_cases"} {
		require.Equal(t, 1, scalar(t, `SELECT count(*) FROM `+table+` WHERE customer_id=$1`, customer))
	}
	var episode model.DefaultEpisodeID
	var opening model.DecisionID
	require.NoError(t, pool.Pool.QueryRow(ctx, `SELECT id,opening_decision_id FROM default_episodes WHERE customer_id=$1`, customer).Scan(&episode, &opening))
	require.Equal(t, 1, scalar(t, `SELECT count(*) FROM collections_case_events e JOIN collections_cases c ON c.id=e.case_id WHERE c.customer_id=$1`, customer))
	require.Equal(t, 1, scalar(t, `SELECT count(*) FROM integration_outbox WHERE message_key=$1`, opening.String()))
	f.settleFixture(t, installment, now)
	recovered, e := uc.AssessCustomer(ctx, customer)
	require.NoError(t, e)
	require.Equal(t, AssessTransitionRecovered, recovered.Transition)
	require.Equal(t, 1, scalar(t, `SELECT count(*) FROM decisions WHERE id=$1 AND prior_decision_id=$2`, recovered.ClosingDecisionID, opening))
	require.Equal(t, 1, scalar(t, `SELECT count(*) FROM customer_restrictions WHERE customer_id=$1 AND released_at IS NOT NULL AND default_episode_id=$2`, customer, episode))
	again, e := uc.AssessCustomer(ctx, customer)
	require.NoError(t, e)
	require.Equal(t, AssessTransitionNone, again.Transition)
	// A later independent episode starts a fresh Decision chain and retains all history.
	exec(t, `UPDATE installments SET due_at=$2 WHERE customer_id=$1 AND status='scheduled'`, customer, now.Add(-72*time.Hour))
	next, e := uc.AssessCustomer(ctx, customer)
	require.NoError(t, e)
	require.Equal(t, AssessTransitionDefaulted, next.Transition)
	require.Equal(t, 2, scalar(t, `SELECT count(*) FROM default_episodes WHERE customer_id=$1`, customer))
	require.Equal(t, 2, scalar(t, `SELECT count(*) FROM customer_restrictions WHERE customer_id=$1`, customer))
	require.Equal(t, 2, scalar(t, `SELECT count(*) FROM collections_cases WHERE customer_id=$1`, customer))
	require.Equal(t, 1, scalar(t, `SELECT count(*) FROM decisions WHERE id=$1 AND prior_decision_id IS NULL`, next.OpeningDecisionID))
}

func TestPostgreSQLCollections_TransactionRollback(t *testing.T) {
	f := newCollectionsFixture(t)
	ctx, uc, scalar, seed := f.ctx, f.uc, f.scalar, f.seed

	customer, _ := seed(t)
	uc.auditDestination = ""
	defer func() { uc.auditDestination = "bnpl.audit.events.v1" }()
	_, e := uc.AssessCustomer(ctx, customer)
	require.Error(t, e)
	for _, table := range []string{"default_episodes", "customer_restrictions", "collections_cases"} {
		require.Zero(t, scalar(t, `SELECT count(*) FROM `+table+` WHERE customer_id=$1`, customer))
	}
	require.Equal(t, 1, scalar(t, `SELECT count(*) FROM decisions WHERE target_id=$1`, customer))
}

func TestPostgreSQLCollections_RecoveryRollbackAndRestrictionIdentity(t *testing.T) {
	f := newCollectionsFixture(t)
	ctx, uc, now, scalar, seed := f.ctx, f.uc, f.now, f.scalar, f.seed

	customer, installment := seed(t)
	opened, e := uc.AssessCustomer(ctx, customer)
	require.NoError(t, e)
	f.settleFixture(t, installment, now)
	uc.auditDestination = ""
	_, e = uc.AssessCustomer(ctx, customer)
	uc.auditDestination = "bnpl.audit.events.v1"
	require.Error(t, e)
	require.Equal(t, 1, scalar(t, `SELECT count(*) FROM customer_restrictions WHERE customer_id=$1 AND status='active'`, customer))
	require.Equal(t, 1, scalar(t, `SELECT count(*) FROM default_episodes WHERE customer_id=$1 AND closing_decision_id IS NULL`, customer))
	require.Equal(t, 2, scalar(t, `SELECT count(*) FROM decisions WHERE target_id=$1`, customer))
	require.Equal(t, 1, scalar(t, `SELECT count(*) FROM collections_case_events e JOIN collections_cases c ON c.id=e.case_id WHERE c.customer_id=$1`, customer))
	// Provenance is immutable in PostgreSQL: neither application code nor an
	// operator may detach a restriction from the default episode that caused
	// it. The failed update does not change the pending recovery state.
	_, e = f.pool.Pool.Exec(ctx,
		`UPDATE customer_restrictions SET default_episode_id=NULL WHERE customer_id=$1`,
		customer,
	)
	require.Error(t, e)
	require.ErrorContains(t, e, "Restriction origin and legal owner are immutable")
	require.Equal(t, 1, scalar(t, `SELECT count(*) FROM customer_restrictions WHERE customer_id=$1 AND status='active'`, customer))
	require.Equal(t, 1, scalar(t, `SELECT count(*) FROM customer_restrictions WHERE customer_id=$1 AND default_episode_id=$2`, customer, opened.EpisodeID))

	// Once the independent event can be recorded again, recovery releases
	// precisely that original restriction without rewriting its provenance.
	_, e = uc.AssessCustomer(ctx, customer)
	require.NoError(t, e)
	require.Zero(t, scalar(t, `SELECT count(*) FROM customer_restrictions WHERE customer_id=$1 AND status='active'`, customer))
}

func TestPostgreSQLCollections_ReadSnapshot(t *testing.T) {
	f := newCollectionsFixture(t)
	ctx, pool, now, scalar, seed := f.ctx, f.pool, f.now, f.scalar, f.seed

	customer, installment := seed(t)
	require.NoError(t, pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		return c.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := installmentrp.New().Tx(tx)
			before, e := q.CountUnpaidByCustomerID(ctx, customer)
			if e != nil {
				return e
			}
			f.settleFixture(t, installment, now)
			after, e := q.CountUnpaidByCustomerID(ctx, customer)
			if e != nil {
				return e
			}
			require.Equal(t, before, after)
			require.Equal(t, 2, after)
			return nil
		})
	}))
	require.Equal(t, 1, scalar(t, `SELECT count(*) FROM installments WHERE customer_id=$1 AND status='scheduled'`, customer))
}

func TestPostgreSQLCollections_ReminderAtomicDispatch(t *testing.T) {
	f := newCollectionsFixture(t)
	ctx, pool, now, clk, exec, scalar, seed := f.ctx, f.pool, f.now, f.clk, f.exec, f.scalar, f.seed

	customer, installment := seed(t)
	exec(t, `UPDATE installments SET due_at=$2,grace_period_days=3 WHERE id=$1`, installment, now)
	policy, e := shortlinkdestination.New([]string{"pay.example.com"})
	require.NoError(t, e)
	links, e := shortlinkuc.New(pool, shortlinkrp.New(), policy, clk, uuidgen.New(), metricsnoop.New())
	require.NoError(t, e)
	build := func(outbox repo.Outbox) *repaymentreminderuc.UseCase {
		checkoutPolicies, regErr := checkoutcatalog.NewRegistry()
		require.NoError(t, regErr)
		reminder, e := repaymentreminderuc.New(
			pool,
			installmentrp.New(),
			contractrp.New(),
			repaymentreminderrp.New(),
			paymentattemptrp.New(),
			decisionrp.New(),
			checkoutPolicies,
			outbox,
			links,
			clk,
			uuidgen.New(),
			metricsnoop.New(),
			"bnpl.notifications.v1",
			"s.example.com",
			"https://pay.example.com/installments",
			10,
			managedpolicyfixture.NewRuntime(t, clk, managedpolicyfixture.WithReminder()),
			f.uc,
		)
		require.NoError(t, e)
		return reminder
	}
	initialLinks := scalar(t, `SELECT count(*) FROM short_links`)
	_, e = build(rejectingOutbox{outboxrp.New()}).Dispatch(ctx)
	require.Error(t, e)
	require.Zero(t, scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1`, customer))
	require.Equal(t, initialLinks, scalar(t, `SELECT count(*) FROM short_links`))
	reminders := build(outboxrp.New())
	_, e = reminders.Dispatch(ctx)
	require.NoError(t, e)
	require.Equal(t, 1, scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1`, customer))
	require.Equal(t, 1, scalar(t, `SELECT count(*) FROM integration_outbox o JOIN repayment_reminders r ON o.message_key=r.external_customer_id::text WHERE r.customer_id=$1 AND o.destination='bnpl.notifications.v1'`, customer))
	_, e = reminders.Dispatch(ctx)
	require.NoError(t, e)
	require.Equal(t, initialLinks+1, scalar(t, `SELECT count(*) FROM short_links`))
	var code string
	require.NoError(t, pool.Pool.QueryRow(ctx, `SELECT s.code FROM short_links s JOIN repayment_reminders r ON s.id=r.short_link_id WHERE r.customer_id=$1`, customer).Scan(&code))
	engine := gin.New()
	shortlinkrs.Register(engine, links, shortlinkrs.RegisterOptions{PublicHost: "s.example.com", DynamicCodes: true})
	for _, path := range []string{"/health", "/swagger", "/api/v1"} {
		engine.GET(path, func(c *gin.Context) { c.Status(http.StatusOK) })
	}
	req := httptest.NewRequest(http.MethodGet, "https://s.example.com/s/"+code, nil)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)
	require.Equal(t, "https://pay.example.com/installments", rec.Header().Get("Location"))
	for _, path := range []string{"/health", "/swagger", "/api/v1"} {
		req = httptest.NewRequest(http.MethodGet, "https://api.example.com"+path, nil)
		rec = httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
	}
}

func TestPostgreSQLCollections_GraceBoundaries(t *testing.T) {
	loc, e := time.LoadLocation("America/New_York")
	require.NoError(t, e)
	f := newCollectionsFixture(t, loc)
	ctx, pool, exec, seed := f.ctx, f.pool, f.exec, f.seed

	for _, due := range []time.Time{time.Date(2026, 3, 7, 15, 30, 0, 0, loc), time.Date(2026, 10, 31, 15, 30, 0, 0, loc)} {
		for _, days := range []uint{0, 1, 3, 45} {
			customer, installment := seed(t)
			exec(t, `UPDATE installments SET due_at=$2,grace_period_days=$3,status='due' WHERE id=$1`, installment, due, days)
			boundary := (model.Installment{DueAt: due, GracePeriodDays: days}).OverdueEligibleAt(loc)
			for _, offset := range []time.Duration{-time.Microsecond, 0, 48 * time.Hour} {
				at := boundary.Add(offset)
				require.NoError(t, pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
					candidates, e := installmentrp.New().Conn(c).ListCollectionsAssessmentCustomerPage(ctx, at, model.CustomerID{}, 10000)
					if e != nil {
						return e
					}
					found := false
					for _, id := range candidates {
						found = found || id == customer
					}
					// Candidate scans include all due obligations for recovery;
					// only default policy and overdue claims enforce the grace boundary.
					require.Equal(t, !at.Before(due), found)
					return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
						rows, e := installmentrp.New().Tx(tx).ClaimDueOverdueEligible(ctx, at, 10000)
						if e != nil {
							return e
						}
						found := false
						for _, row := range rows {
							found = found || row.ID.UUID() == installment
						}
						require.Equal(t, offset >= 0, found)
						return nil
					})
				}))
			}
		}
	}
}

func TestPostgreSQLCollections_LongGraceReminderCandidates(t *testing.T) {
	f := newCollectionsFixture(t)
	ctx, pool, now, exec, seed := f.ctx, f.pool, f.now, f.exec, f.seed

	customer, installment := seed(t)
	exec(t, `UPDATE installments SET due_at=$2,grace_period_days=45 WHERE id=$1`, installment, now.Add(-40*24*time.Hour))
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	require.NoError(t, pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		rows, e := installmentrp.New().Conn(c).ListReminderCandidatePage(ctx, day.AddDate(0, 0, -31), day.AddDate(0, 0, 2), day, model.CustomerID{}, 10000, time.UTC.String())
		if e != nil {
			return e
		}
		found := false
		for _, row := range rows {
			found = found || row.Installment.CustomerID == customer
		}
		require.True(t, found)
		return nil
	}))
}

func TestPostgreSQLCollections_BatchFailures(t *testing.T) {
	f := newCollectionsFixture(t)
	ctx, uc, seed := f.ctx, f.uc, f.seed

	for range 15 {
		seed(t)
	}
	observed := 0
	uc.WithAssessmentFailureObserver(func(_ context.Context, _ model.CustomerID, _ error) { observed++ })
	defer uc.WithAssessmentFailureObserver(nil)
	uc.auditDestination = ""
	result, e := uc.AssessBatch(ctx)
	uc.auditDestination = "bnpl.audit.events.v1"
	require.Error(t, e)
	require.GreaterOrEqual(t, result.FailedCount, 15)
	require.Equal(t, result.FailedCount, observed)
	require.Contains(t, e.Error(), "first 10")
}

func TestPostgreSQLCollections_PaymentUncertainty(t *testing.T) {
	f := newCollectionsFixture(t)
	ctx, pool, uc, now, seed := f.ctx, f.pool, f.uc, f.now, f.seed

	customer, _ := seed(t)
	opened, e := uc.AssessCustomer(ctx, customer)
	require.NoError(t, e)
	episode := model.DefaultEpisode{ID: *opened.EpisodeID, CustomerID: customer}
	a, b := model.InstallmentID(uuid.New()), model.InstallmentID(uuid.New())
	for _, ids := range [][]model.InstallmentID{{a}, {a}, {a, b}, {b, a}, {}, {}, {a}, {a}} {
		require.NoError(t, pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
			return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				_, e := customerprofilerp.New().Tx(tx).LockByID(ctx, customer)
				if e != nil {
					return e
				}
				return uc.notePaymentUncertainty(ctx, collectionscaserp.New().Tx(tx), episode, ids, now)
			})
		}))
	}
	rows, e := pool.Pool.Query(ctx, `SELECT e.payload FROM collections_case_events e JOIN collections_cases c ON c.id=e.case_id WHERE c.customer_id=$1 AND event_type='payment_uncertainty_noted' ORDER BY e.occurred_at,e.id`, customer)
	require.NoError(t, e)
	defer rows.Close()
	var states []bool
	for rows.Next() {
		var raw []byte
		require.NoError(t, rows.Scan(&raw))
		var state struct {
			Uncertain bool `json:"has_payment_uncertainty"`
		}
		require.NoError(t, json.Unmarshal(raw, &state))
		states = append(states, state.Uncertain)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, []bool{true, true, false, true}, states)
}

func (f *collectionsFixture) reminders(t *testing.T, at time.Time, outbox repo.Outbox) *repaymentreminderuc.UseCase {
	t.Helper()
	policy, e := shortlinkdestination.New([]string{"pay.example.com"})
	require.NoError(t, e)
	clk := adapterclock.NewFixed(at, f.uc.clock.BusinessLocation())
	links, e := shortlinkuc.New(f.pool, shortlinkrp.New(), policy, clk, uuidgen.New(), metricsnoop.New())
	require.NoError(t, e)
	checkoutPolicies, regErr := checkoutcatalog.NewRegistry()
	require.NoError(t, regErr)
	reminders, e := repaymentreminderuc.New(
		f.pool,
		installmentrp.New(),
		contractrp.New(),
		repaymentreminderrp.New(),
		paymentattemptrp.New(),
		decisionrp.New(),
		checkoutPolicies,
		outbox,
		links,
		clk,
		uuidgen.New(),
		metricsnoop.New(),
		"bnpl.notifications.v1",
		"s.example.com",
		"https://pay.example.com/installments",
		10,
		managedpolicyfixture.NewRuntime(t, clk, managedpolicyfixture.WithReminder()),
		f.uc,
	)
	require.NoError(t, e)
	return reminders
}

func TestPostgreSQLRepaymentReminder_DefaultNotification(t *testing.T) {
	location, e := time.LoadLocation("Asia/Tehran")
	require.NoError(t, e)
	f := newCollectionsFixture(t, location)
	customer, installment := f.seed(t)
	due := time.Date(2026, 11, 1, 18, 0, 0, 0, location)
	f.exec(t, `UPDATE installments SET due_at=$2,grace_period_days=5 WHERE id=$1`, installment, due)
	boundary := (model.Installment{DueAt: due, GracePeriodDays: 5}).OverdueEligibleAt(location)
	f.uc.clock = adapterclock.NewFixed(boundary, location)
	opened, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	require.Equal(t, AssessTransitionDefaulted, opened.Transition)
	// Keep sibling installments outside ordinary reminder windows so this case
	// isolates Default eligibility without relying on a customer-day SMS ceiling.
	f.exec(t, `UPDATE installments SET due_at=$2 WHERE customer_id=$1 AND id<>$3`, customer, boundary.AddDate(0, 0, 30), installment)
	for _, at := range []time.Time{boundary, boundary.Add(12*time.Hour + 59*time.Minute)} {
		result, e := f.reminders(t, at, outboxrp.New()).Dispatch(f.ctx)
		require.NoError(t, e)
		require.Zero(t, result.CreatedCount)
	}
	at := boundary.Add(13 * time.Hour)
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for range 6 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := f.reminders(t, at, outboxrp.New()).Dispatch(f.ctx); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	defaultKey := fmt.Sprintf("default:%s:%s", opened.EpisodeID, installment)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1 AND reminder_type='collections_default' AND template_id='bnpl.collections.default.v1' AND notification_idempotency_key=$2`, customer, defaultKey))
	for _, later := range []time.Time{at.Add(5 * time.Minute), at.AddDate(0, 0, 1)} {
		_, e = f.reminders(t, later, outboxrp.New()).Dispatch(f.ctx)
		require.NoError(t, e)
	}
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1`, customer))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM short_links`))
}

func TestPostgreSQLRepaymentReminder_DefaultNotificationOutboxRetryAndCatchup(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, _ := f.seed(t)
	opened, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	require.Equal(t, AssessTransitionDefaulted, opened.Transition)
	at := f.now.Add(24*time.Hour + time.Hour)
	_, e = f.reminders(t, at, rejectingOutbox{outboxrp.New()}).Dispatch(f.ctx)
	require.Error(t, e)
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM repayment_reminders`))
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM short_links`))
	result, e := f.reminders(t, at.Add(5*time.Minute), outboxrp.New()).Dispatch(f.ctx)
	require.NoError(t, e)
	require.Equal(t, 1, result.CreatedCount)
}

func TestPostgreSQLCollections_CancellationIsNotSettlement(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	_, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	f.exec(t, `UPDATE contracts SET status='canceling',cancellation_idempotency_key='test',cancellation_reason='customer_requested',cancellation_request_fingerprint=$2,cancellation_requested_at=$3,cancellation_financial_core_idempotency_key='test',cancellation_tenant_id=$4,cancellation_context_id=$5 WHERE customer_id=$1`, customer, "sha256:"+fmt.Sprintf("%064x", 1), f.now, uuid.New(), uuid.New())
	result, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	require.Equal(t, AssessTransitionBlocked, result.Transition)
	require.True(t, result.HasPaymentUncertainty)
	_, e = f.reminders(t, f.now.Add(time.Hour), outboxrp.New()).Dispatch(f.ctx)
	require.NoError(t, e)
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM repayment_reminders`))
	// Definitive rejection compensates to active and retains the outstanding debt.
	f.exec(t, `UPDATE contracts SET status='active' WHERE customer_id=$1`, customer)
	result, e = f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	require.Equal(t, AssessTransitionBlocked, result.Transition)
	// This focused repository scenario represents FC-confirmed cancellation;
	// actual Saga/payment paths have separate integration coverage.
	f.exec(t, `UPDATE contracts SET status='canceled',canceled_at=$2 WHERE customer_id=$1`, customer, f.now)
	result, e = f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	require.Equal(t, AssessTransitionRecovered, result.Transition)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM installments WHERE id=$1`, installment))
}

func TestPostgreSQLCollections_IndependentRestrictionSurvivesRecovery(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	opened, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	f.exec(t, `INSERT INTO customer_restrictions(id,customer_id,restriction_type,reason,status,opening_decision_id,applied_at) VALUES($1,$2,'new_credit_usage','administrative_hold','active',$3,$4)`, uuid.New(), customer, opened.OpeningDecisionID, f.now)
	f.settleFixture(t, installment, f.now)
	result, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	require.Equal(t, AssessTransitionRecovered, result.Transition)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM customer_restrictions WHERE customer_id=$1 AND reason='administrative_hold' AND status='active'`, customer))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM customer_restrictions WHERE customer_id=$1 AND reason='collections_default' AND status='released'`, customer))
}

// Only the external boundary is faked. Inbox/Outbox, repositories, monetary
// application, principal release and Collections recovery use production code.
type authoritativePaymentClient struct {
	fc.Client
	status fc.GetPaymentStatusResult
}

func (c authoritativePaymentClient) GetPaymentStatus(context.Context, fc.GetPaymentStatusInput) (fc.GetPaymentStatusResult, error) {
	return c.status, nil
}

func (f *collectionsFixture) settlement(t *testing.T, customer model.CustomerID, installment uuid.UUID, paidAt time.Time, amount int64) (*financialcorepaymentresultuc.UseCase, financialcorepaymentresultuc.ProcessInput) {
	t.Helper()
	f.exec(t, `UPDATE installments SET installment_order=3 WHERE customer_id=$1 AND id<>$2`, customer, installment)
	f.exec(t, `UPDATE installments SET installment_order=2 WHERE id=$1`, installment)
	f.exec(t, `UPDATE contracts SET requested_amount_minor=200,approved_financed_amount_minor=200,remaining_principal_amount_minor=200,installment_count=3 WHERE customer_id=$1`, customer)
	f.exec(t, `UPDATE credit_accounts SET limit_amount_minor=1000,exposure_amount_minor=200 WHERE customer_id=$1`, customer)
	var contract model.ContractID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT contract_id FROM installments WHERE id=$1`, installment).Scan(&contract))
	attempt := uuid.New()
	intent := "fc-" + uuid.NewString()

	tx, e := f.pool.Pool.Begin(f.ctx)
	require.NoError(t, e)
	defer tx.Rollback(f.ctx)
	charges, e := installmentchargerp.New().Tx(&postgres.Tx{Tx: tx}).ListByInstallmentIDs(f.ctx, []model.InstallmentID{model.InstallmentID(installment)})
	require.NoError(t, e)
	row := model.Installment{ID: model.InstallmentID(installment), PrincipalAmountMinor: 100, Currency: model.IRRCurrency, Status: model.ScheduledInstallmentStatus}
	items, e := model.BuildPaymentAttemptItems(row, charges)
	require.NoError(t, e)
	cash, ok := model.PayableAmountFromItems(items)
	require.True(t, ok)
	_, e = tx.Exec(f.ctx, `INSERT INTO payment_attempts(id,contract_id,installment_id,amount_minor,currency,state,channel,idempotency_key,request_fingerprint,financial_payment_intent_id,financial_collection_obligation_id,submitted_at) VALUES($1,$2,$3,$8,'IRR','submitted','gateway',$4,$5,$6,'collection-1',$7)`, attempt, contract, installment, uuid.NewString(), "sha256:"+fmt.Sprintf("%064x", 1), intent, f.now.Add(-time.Hour), cash)
	require.NoError(t, e)
	for _, item := range items {
		_, e = tx.Exec(f.ctx, `INSERT INTO payment_attempt_items(payment_attempt_id,item_type,source_id,amount_minor,effect) VALUES($1,$2,$3,$4,$5)`, attempt, item.ItemType, item.SourceID, item.AmountMinor, item.Effect)
		require.NoError(t, e)
	}
	require.NoError(t, tx.Commit(f.ctx))

	client := authoritativePaymentClient{status: fc.GetPaymentStatusResult{PaymentIntentID: intent, Status: fc.SucceededPaymentStatus, AmountMinor: amount, Currency: "IRR", CompletedAt: paidAt}}
	result, e := financialcorepaymentresultuc.New(f.pool, &contractuc.UseCase{}, &checkoutsessionuc.UseCase{}, client, inboxrp.New(), outboxrp.New(), paymentattemptrp.New(), contractrp.New(), installmentrp.New(), installmentchargerp.New(), creditaccountrp.New(), uuidgen.New(), sha256fingerprint.New(), "fc.payment.applications", "bnpl.audit.events.v1", f.clk, 0, metricsnoop.New(), mustPaymentResultObserver(t))
	require.NoError(t, e)
	result.WithCollectionsCoordination(customerprofilerp.New(), func(ctx context.Context, id model.CustomerID) error { _, e := f.uc.AssessCustomer(ctx, id); return e })
	input := financialcorepaymentresultuc.ProcessInput{EventID: uuid.NewString(), EventType: "financial_core.payment_result.v1", EventVersion: "1", SourceService: "financial-core", RawPayload: json.RawMessage(`{"wake_up":true}`), PaymentPurpose: model.InstallmentRepaymentFinancialCorePaymentPurpose, ContractID: contract, InstallmentID: model.InstallmentID(installment), PaymentIntentID: intent, PaymentStatus: model.SucceededFinancialPaymentResultStatus, EventOccurredAt: f.now}
	return result, input
}

func TestPostgreSQLCollections_PaymentResultConcurrencyAndPromptRecovery(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	// Historical obligations have no frozen official Merchant Legal attribution.
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM agreements a
		JOIN contracts c ON c.agreement_id=a.id WHERE c.customer_id=$1 AND a.party_snapshot='{}'::jsonb`, customer))
	// Financial settlement predates the new default boundary; delivery is delayed.
	paidAt := (model.Installment{DueAt: f.now.Add(-73 * time.Hour), GracePeriodDays: 2}).OverdueEligibleAt(time.UTC).Add(-time.Minute)
	result, input := f.settlement(t, customer, installment, paidAt, 100)
	opened, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	require.Equal(t, AssessTransitionDefaulted, opened.Transition)
	require.True(t, opened.HasPaymentUncertainty)
	_, e = f.reminders(t, f.now.Add(time.Hour), outboxrp.New()).Dispatch(f.ctx)
	require.NoError(t, e)
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM repayment_reminders`))
	var wg sync.WaitGroup
	errs := make(chan error, 9)
	wg.Add(1)
	go func() { defer wg.Done(); _, e := result.Process(f.ctx, input); errs <- e }()
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := f.uc.AssessCustomer(f.ctx, customer); errs <- e }()
	}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e := f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
				return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					_, e := customerprofilerp.New().Tx(tx).LockByID(ctx, customer)
					if e != nil {
						return e
					}
					e = f.uc.AssertNewCreditAllowed(ctx, tx, customer, f.now)
					if e == nil {
						row, loadErr := installmentrp.New().Tx(tx).GetByID(ctx, model.InstallmentID(installment))
						if loadErr != nil {
							return loadErr
						}

						if row.Status != model.PaidInstallmentStatus {
							return fmt.Errorf("credit authorized before authoritative settlement")
						}
					}

					if e != nil && !cerr.IsCode(e, cerr.CodeConflict) {
						return e
					}
					return nil
				})
			})
			errs <- e
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM installments WHERE id=$1 AND status='paid' AND paid_amount_minor=100`, installment))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM default_episodes WHERE customer_id=$1 AND status='recovered'`, customer))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM customer_restrictions WHERE customer_id=$1 AND status='released'`, customer))
	require.Equal(t, 100, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
	require.Equal(t, 100, f.scalar(t, `SELECT remaining_principal_amount_minor FROM contracts WHERE customer_id=$1`, customer))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM collections_case_events e JOIN collections_cases c ON c.id=e.case_id WHERE c.customer_id=$1 AND e.event_type='customer_recovered' AND e.payload->>'late_authoritative_settlement_correction'='true'`, customer))
	_, e = f.reminders(t, f.now.Add(time.Hour), outboxrp.New()).Dispatch(f.ctx)
	require.NoError(t, e)
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM repayment_reminders`))
	// Inbox replay and an independent duplicate success never release twice.
	_, e = result.Process(f.ctx, input)
	require.NoError(t, e)
	input.EventID = uuid.NewString()
	_, e = result.Process(f.ctx, input)
	require.NoError(t, e)
	require.Equal(t, 100, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM default_episodes WHERE customer_id=$1`, customer))
	input.EventID = uuid.NewString()
	input.PaymentStatus = model.FailedFinancialPaymentResultStatus
	_, e = result.Process(f.ctx, input)
	require.NoError(t, e)
	require.Equal(t, 100, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
}

func TestPostgreSQLCollections_MismatchedAmountDoesNotSettle(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	result, input := f.settlement(t, customer, installment, f.now.Add(-time.Minute), 110)
	_, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	got, e := result.Process(f.ctx, input)
	require.NoError(t, e)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultReconciliationRequired, got.Result)
	require.Equal(t, 0, f.scalar(t, `SELECT count(*) FROM installments WHERE id=$1 AND status='paid'`, installment))
	require.Equal(t, 200, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM customer_restrictions WHERE customer_id=$1 AND status='active'`, customer))
}

func TestPostgreSQLCollections_AdditionalChargesRejectedDuringPayment(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	result, input := f.settlement(t, customer, installment, f.now.Add(-time.Minute), 100)
	_, e := f.pool.Pool.Exec(f.ctx, `INSERT INTO installment_charges(installment_id,charge_type,charge_status,amount_minor,currency,payer_type,recipient_type,policy_id,policy_version,assessed_at,metadata) VALUES($1,'late_fee','applied',20,'IRR','customer','platform','test','v1',$2,'{}')`, installment, f.now)
	require.Error(t, e)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, e, &pgErr)
	require.Equal(t, "BN003", pgErr.Code)
	require.Equal(t, "installment_payment_in_progress", pgErr.ConstraintName)
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM installment_charges WHERE installment_id=$1 AND charge_type='late_fee'`, installment))
	got, e := result.Process(f.ctx, input)
	require.NoError(t, e)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultPaymentApplied, got.Result)
	require.Equal(t, 100, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
}

type cancellationClient struct{ accepted bool }

func (c cancellationClient) GetFinancingCancellationStatus(context.Context, cancellation.FinancingCancellationCommand) (cancellation.FinancingCancellationReceipt, error) {
	return cancellation.FinancingCancellationReceipt{}, cancellation.ErrReceiptNotFound
}
func (c cancellationClient) ApplyFinancingCancellation(_ context.Context, cmd cancellation.FinancingCancellationCommand) (cancellation.FinancingCancellationReceipt, error) {
	if !c.accepted {
		return cancellation.FinancingCancellationReceipt{}, cancellation.Ambiguous(fmt.Errorf("fixture cannot establish committed effects"))
	}
	return cancellation.FinancingCancellationReceipt{CancellationID: uuid.NewString(), MerchantEntitlementID: cmd.MerchantEntitlementID, CommittedAt: time.Now().UTC(), DebtAdjustment: cancellation.CancellationDebtAdjustment{AdjustmentID: uuid.NewString(), Currency: cmd.Expected.Currency, PrincipalMinor: cmd.Expected.PrincipalMinor}}, nil
}

func TestPostgreSQLCollections_AuthoritativeCancellationSaga(t *testing.T) {
	for _, test := range []struct {
		name     string
		accepted bool
		claim    bool
		partial  bool
	}{
		{name: "ambiguous_provider"},
		{name: "committed_receipt", accepted: true},
		{name: "repayment_claim_won_before_cancel", accepted: true, claim: true},
		{name: "partially_reduced_principal_cannot_full_cancel", accepted: true, partial: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			accepted := test.accepted && !test.claim && !test.partial
			f := newCollectionsFixture(t)
			customer, installment := f.seed(t)
			_, e := f.uc.AssessCustomer(f.ctx, customer)
			require.NoError(t, e)
			f.exec(t, `UPDATE credit_accounts SET exposure_amount_minor=200 WHERE customer_id=$1`, customer)
			if test.claim {
				batch := uuid.New()
				// Model an immutable local Collection claim before any FC dispatch.
				// The cancellation fence reads the claim, not its financial payload.
				f.exec(t, `INSERT INTO repayment_batches(id,customer_id,external_customer_id,idempotency_key,snapshot,currency,total_amount_minor,status,created_at,updated_at,create_request,create_fingerprint)
SELECT $1,id,external_customer_id,'repayment-wins','{}','IRR',100,'created',$2,$2,'{}','sha256:'||repeat('a',64) FROM customer_profiles WHERE id=$3`, batch, f.now, customer)
				f.exec(t, `INSERT INTO repayment_batch_installment_claims(installment_id,batch_id,created_at) VALUES($1,$2,$3)`, installment, batch, f.now)
			}
			f.exec(t, `UPDATE contracts SET requested_amount_minor=200,approved_financed_amount_minor=200,remaining_principal_amount_minor=200,status='canceling',cancellation_idempotency_key='test',cancellation_reason='customer_requested',cancellation_request_fingerprint=$2,cancellation_requested_at=$3,cancellation_financial_core_idempotency_key='test',cancellation_tenant_id=$4,cancellation_context_id=$5 WHERE customer_id=$1`, customer, "sha256:"+fmt.Sprintf("%064x", 1), f.now, uuid.New(), uuid.New())
			var contract model.ContractID
			require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT contract_id FROM installments WHERE id=$1`, installment).Scan(&contract))
			f.exec(t, `INSERT INTO merchant_commission_quotes (contract_id,merchant_profile_id,purchase_channel,financing_plan_code,gross_purchase_amount_minor,commission_rate_bps,commission_amount_minor,used_default_rate,currency,commission_policy_id,commission_policy_version,settlement_policy_id,settlement_policy_version,selection_evidence,relative_schedule)
SELECT id,merchant_profile_id,purchase_channel,financing_plan_code,requested_amount_minor,0,0,false,currency,'runtime-commission','v1','runtime-settlement','v1',
'[{"family":"merchant_commission","selection_timestamp":"2026-01-01T00:00:00Z","denied":false,"selected":[{"assignment_id":"fixture-commission","policy_id":"runtime-commission","policy_configuration_version":"v1"}]},{"family":"merchant_settlement","selection_timestamp":"2026-01-01T00:00:00Z","denied":false,"selected":[{"assignment_id":"fixture-settlement","policy_id":"runtime-settlement","policy_configuration_version":"v1"}]}]',
'[{"month_offset":1,"day_of_month":10,"share_bps":10000}]' FROM contracts WHERE id=$1`, contract)

			entitlement := model.ExternalMerchantEntitlementID(uuid.New())
			f.exec(t, `UPDATE contracts SET financial_merchant_entitlement_id=$2,financial_receivable_id=$3 WHERE id=$1`, contract, entitlement, uuid.NewString())
			version := int64(1)
			original := fc.RecordMerchantEntitlementInput{SourceType: "bnpl_contract", SourceID: contract.String(), SourceVersion: &version, Currency: "IRR", ReceivableAmountMinor: 200, MerchantPayableAmountMinor: 200}
			fingerprint, err := commandreceipt.Fingerprint(original)
			require.NoError(t, err)
			inputJSON, err := json.Marshal(original)
			require.NoError(t, err)
			var recognized time.Time
			require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT created_at FROM contracts WHERE id=$1", contract).Scan(&recognized))
			evidenceJSON, err := json.Marshal(commandreceipt.MerchantEntitlementEvidence{MerchantEntitlementID: entitlement, RecognizedAt: recognized})
			require.NoError(t, err)
			f.exec(t, `INSERT INTO financial_command_executions(command_id,operation,fingerprint,immutable_input,status,generation,result,created_at,updated_at) VALUES($1,$2,$3,$4::jsonb,'succeeded',1,$5::jsonb,$6,$6)`, commandreceipt.MerchantEntitlementCommandID(contract), commandreceipt.MerchantEntitlementOperation, fingerprint, string(inputJSON), string(evidenceJSON), f.now)

			if test.partial {
				// Fixture represents a prior authoritative reduction of 50; the
				// original entitlement receipt still records the original 200.
				f.exec(t, `UPDATE contracts SET remaining_principal_amount_minor=150 WHERE id=$1`, contract)
				f.exec(t, `UPDATE credit_accounts SET exposure_amount_minor=150 WHERE customer_id=$1`, customer)
			}

			definition, e := contractuc.NewCancellationSagaDefinition(
				f.pool,
				contractrp.New(),
				creditaccountrp.New(),
				cancellationClient{test.accepted},
				f.clk,
				time.Second,
				time.Minute,
				contractfixture.Settlement{},
				customerprofilerp.New(),
				financialcommandexecutionrp.New(), installmentrp.New(), installmentchargerp.New(),
			)
			require.NoError(t, e)
			subjectType, subjectID := "contract", contract.String()
			instance := model.SagaInstance{SubjectType: &subjectType, SubjectID: &subjectID}
			step, ok := definition.Step("contract_cancellation_external_request")
			require.True(t, ok)
			external, e := step.(saga.ExternalStep).Execute(f.ctx, instance)
			require.NoError(t, e)
			before, e := f.uc.AssessCustomer(f.ctx, customer)
			require.NoError(t, e)
			require.Equal(t, AssessTransitionBlocked, before.Transition)
			require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
				return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					if accepted {
						require.Equal(t, saga.StepOutcomeCompleted, external.Outcome)
						step, ok := definition.Step("contract_cancellation_external_accepted")
						require.True(t, ok)
						_, e = step.(saga.TransactionalStep).ExecuteTx(ctx, tx, instance)
					} else {
						require.Equal(t, saga.StepOutcomeReconcile, external.Outcome)
					}
					return e
				})
			}))
			after, e := f.uc.AssessCustomer(f.ctx, customer)
			require.NoError(t, e)
			if accepted {
				require.Equal(t, AssessTransitionRecovered, after.Transition)
				require.Zero(t, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
			} else {
				require.Equal(t, AssessTransitionBlocked, after.Transition)
				expected := 200
				if test.partial {
					expected = 150
				}
				require.Equal(t, expected, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
				if test.claim || test.partial {
					require.Zero(t, f.scalar(t, `SELECT count(*) FROM financial_command_executions WHERE operation='financing_cancellation_apply'`))
					require.NotNil(t, external.Reason)
					if test.claim {
						require.Contains(t, *external.Reason, "unreleased repayment batch claims")
						require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM repayment_batch_installment_claims WHERE installment_id=$1 AND released_at IS NULL`, installment))
					} else {
						require.Contains(t, *external.Reason, "original entitlement economics")
					}
				}
			}
		})
	}
}

func TestPostgreSQLCollections_ReconciledSettlementTriggersRecovery(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	result, input := f.settlement(t, customer, installment, f.now.Add(-time.Minute), 100)
	var attempt model.PaymentAttemptID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT id FROM payment_attempts WHERE financial_payment_intent_id=$1`, input.PaymentIntentID).Scan(&attempt))
	f.exec(t, `UPDATE payment_attempts SET state='reconciliation_required',reconciliation_reason='financial_core_status_still_unknown',reconciliation_requested_at=$2,reconciliation_attempt_count=1 WHERE id=$1`, attempt, f.now)
	individualDeny := f.denyAllocationForInstallment(t, installment)
	useRestrictedRuntime(t, f)
	individualDeny(t)

	_, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	uc, e := reconciliationuc.New(f.pool, result, inboxrp.New(), outboxrp.New(), paymentattemptrp.New(), contractrp.New(), installmentrp.New(), installmentchargerp.New(), creditaccountrp.New(), sha256fingerprint.New(), uuidgen.New(), "fc.reconciliation.acks", "bnpl.audit.events.v1", time.Second, time.Minute, f.clk, lognoop.New(), newFinancialCorePaymentReconciliationObserver())
	require.NoError(t, e)
	paidAt := f.now.Add(-time.Minute)
	message := reconciliationuc.ProcessInput{EventID: uuid.NewString(), EventType: reconciliationevent.ReconciliationResultEventType, EventVersion: "1", SourceService: "financial-core", RawPayload: json.RawMessage(`{"resolved":true}`), Data: reconciliationevent.ResultEventData{RequestEventID: reconciliationevent.RequestEventID(attempt, 1), BNPLPaymentAttemptID: attempt, ReconciliationGeneration: 1, Status: reconciliationevent.SucceededResultStatus, FinancialPaymentIntentID: &input.PaymentIntentID, PaidAt: &paidAt, AmountMinor: 100, Currency: "IRR", OccurredAt: f.now}}
	got, e := uc.Process(f.ctx, message)
	require.NoError(t, e)
	require.Equal(t, reconciliationuc.ProcessResultResolvedSucceeded, got.Result)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM default_episodes WHERE customer_id=$1 AND status='recovered'`, customer))
	require.Equal(t, 100, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
	got, e = uc.Process(f.ctx, message)
	require.NoError(t, e)
	require.Equal(t, reconciliationuc.ProcessResultAlreadyProcessed, got.Result)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM credit_transactions WHERE reference_id=$1 AND type='exposure_decreased'`, installment))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM installments WHERE id=$1 AND status='paid' AND paid_amount_minor=100`, installment))
	individualDeny(t)
	require.Equal(t, 100, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
}

func TestPostgreSQLCollections_HistoricalPolicyRemainsV1(t *testing.T) {
	f := newCollectionsFixture(t)
	historical, err := collections.NewRegistry(collectionsv1.New())
	require.NoError(t, err)
	f.uc.policies = historical
	customer, installment := f.seed(t)
	// Seed stamps current (v3) identity; rewrite to a historical v1 snapshot so
	// opening/recovery stay pinned to the legacy rule under test.
	f.exec(t, `UPDATE installments SET collections_policy_id='collections_default', collections_policy_version='v1', collections_default_after_days=0 WHERE customer_id=$1`, customer)
	opening, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	f.uc.policies = currentTestPolicies(time.UTC)
	f.settleFixture(t, installment, f.now)
	recovered, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM decisions WHERE id=$1 AND prior_decision_id=$2 AND policy_id='collections_default' AND policy_version='v1'`, recovered.ClosingDecisionID, opening.OpeningDecisionID))
}

func TestPostgreSQLPaymentAttempt_StaleCreatedDoesNotAutoRediscoverSession(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	var contract model.ContractID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT contract_id FROM installments WHERE id=$1`, installment).Scan(&contract))
	attemptID := uuid.New()
	createdAt := f.now.Add(-10 * time.Minute)
	tx, beginErr := f.pool.Pool.Begin(f.ctx)
	require.NoError(t, beginErr)
	defer tx.Rollback(f.ctx)
	_, execErr := tx.Exec(f.ctx, `
INSERT INTO payment_attempts(
	id, contract_id, installment_id, amount_minor, currency, state, channel, purpose,
	idempotency_key, request_fingerprint, financial_session_create_attempt_count,
	created_at, updated_at
) VALUES (
	$1, $2, $3, 100, 'IRR', 'created', 'gateway', 'installment_repayment',
	$4, $5, 1, $6, $6
)`, attemptID, contract, installment, uuid.NewString(), "sha256:"+strings.Repeat("a", 64), createdAt)
	require.NoError(t, execErr)
	_, execErr = tx.Exec(f.ctx, `
INSERT INTO payment_attempt_items(payment_attempt_id, item_type, source_id, amount_minor, effect)
VALUES ($1, 'principal', $2, 100, 'debit')
`, attemptID, installment)
	require.NoError(t, execErr)
	require.NoError(t, tx.Commit(f.ctx))

	recoverer := newStubPaymentStatusRecoverer()
	reconUC, err := paymentattemptreconciliationuc.New(
		f.pool,
		paymentattemptrp.New(),
		contractrp.New(),
		outboxrp.New(),
		uuidgen.New(),
		recoverer,
		"bnpl.audit.events.v1",
		10,
		time.Minute,
		time.Second,
		time.Minute,
		5,
		adapterclock.NewFixed(f.now, time.UTC),
		newPaymentAttemptReconciliationObserver(),
	)
	require.NoError(t, err)
	require.NoError(t, reconUC.ProcessDue(f.ctx))
	require.Empty(t, recoverer.calls, "stale created attempts must not invoke payment status recovery")

	require.Equal(t, 1, f.scalar(t, `
SELECT count(*) FROM payment_attempts
WHERE id=$1
  AND state='created'
  AND financial_outcome_resolved=false
  AND failure_code IS NULL
`, attemptID))
	require.Equal(t, 0, f.scalar(t, `
SELECT count(*) FROM integration_outbox
WHERE destination='bnpl.installment_payment_reconciliation_requests'
  AND message_key=$1
`, attemptID.String()))
	_ = customer
}

func TestPostgreSQLRepaymentReminder_IndependentEpisodesWithoutDailyCeiling(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	first, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	at := f.now.Add(time.Hour)
	_, e = f.reminders(t, at, outboxrp.New()).Dispatch(f.ctx)
	require.NoError(t, e)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1`, customer))
	// Repository fixture for notification history. Monetary settlement itself is
	// exercised separately through the actual authoritative FC application path.
	f.settleFixture(t, installment, f.now)
	recovered, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	require.Equal(t, AssessTransitionRecovered, recovered.Transition)
	f.exec(t, `UPDATE installments SET due_at=$2 WHERE customer_id=$1 AND status='scheduled'`, customer, f.now.Add(-73*time.Hour))
	second, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	require.NotEqual(t, first.EpisodeID, second.EpisodeID)
	// Next business day creates the second episode Default independently.
	// Semantic keys differ by episode+installment; there is no customer-day ceiling.
	_, e = f.reminders(t, at.AddDate(0, 0, 1), outboxrp.New()).Dispatch(f.ctx)
	require.NoError(t, e)
	require.Equal(t, 2, f.scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1 AND reminder_type='collections_default'`, customer))
	_, e = f.reminders(t, at.AddDate(0, 0, 1).Add(5*time.Minute), outboxrp.New()).Dispatch(f.ctx)
	require.NoError(t, e)
	require.Equal(t, 2, f.scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1 AND reminder_type='collections_default'`, customer))
	require.Equal(t, 2, f.scalar(t, `SELECT count(DISTINCT notification_idempotency_key) FROM repayment_reminders WHERE customer_id=$1`, customer))
	require.Equal(t, 2, f.scalar(t, `SELECT count(*) FROM default_episodes WHERE customer_id=$1`, customer))
}

func TestPostgreSQLCollections_ZeroAndNegativeCashNeedReconciliation(t *testing.T) {
	for _, discount := range []int{100, 101} {
		t.Run(fmt.Sprint(discount), func(t *testing.T) {
			f := newCollectionsFixture(t)
			customer, installment := f.seed(t)
			f.exec(t, `INSERT INTO installment_charges(installment_id,charge_type,charge_status,amount_minor,currency,payer_type,recipient_type,policy_id,policy_version,assessed_at,metadata) VALUES($1,'discount','applied',$2,'IRR','customer','platform','test','v1',$3,'{}')`, installment, discount, f.now)
			got, e := f.uc.AssessCustomer(f.ctx, customer)
			require.NoError(t, e)
			require.Equal(t, AssessTransitionNone, got.Transition)
			require.Zero(t, f.scalar(t, `SELECT count(*) FROM default_episodes WHERE customer_id=$1`, customer))
			require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
				return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					_, e := customerprofilerp.New().Tx(tx).LockByID(ctx, customer)
					require.NoError(t, e)
					require.Error(t, f.uc.AssertNewCreditAllowed(ctx, tx, customer, f.now))
					return nil
				})
			}))
			_, e = f.reminders(t, f.now.Add(time.Hour), outboxrp.New()).Dispatch(f.ctx)
			require.NoError(t, e)
			require.Zero(t, f.scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1`, customer))
			require.Zero(t, f.scalar(t, `SELECT count(*) FROM installments WHERE customer_id=$1 AND status='paid'`, customer))
		})
	}
}

func TestPostgreSQLRepaymentReminder_SettledTriggerWithAnotherDueWithinGrace(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	result, input := f.settlement(t, customer, installment, f.now.Add(-time.Minute), 100)
	f.exec(t, `UPDATE installments SET due_at=$2,grace_period_days=5 WHERE customer_id=$1 AND id<>$3`, customer, f.now.Add(-time.Hour), installment)
	opened, e := f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	require.Equal(t, AssessTransitionDefaulted, opened.Transition)
	_, e = result.Process(f.ctx, input)
	require.NoError(t, e)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM default_episodes WHERE customer_id=$1 AND status='active'`, customer))
	_, e = f.reminders(t, f.now.Add(time.Hour), outboxrp.New()).Dispatch(f.ctx)
	require.NoError(t, e)
	// Within-grace remaining debt may receive its own ordinary reminder. Default
	// must not be suppressed by that message, and must not reference the paid trigger.
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1 AND reminder_type='collections_default'`, customer))
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1 AND $2=ANY(installment_ids)`, customer, installment))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM customer_restrictions WHERE customer_id=$1 AND status='active'`, customer))
	// Once the remaining debt itself exceeds grace, a still-unsent episode notice
	// may truthfully reference that current debt, while the original trigger stays paid.
	later, e := f.reminders(t, f.now.AddDate(0, 0, 6).Add(time.Hour), outboxrp.New()).Dispatch(f.ctx)
	require.NoError(t, e)
	require.GreaterOrEqual(t, later.CreatedCount, 1)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1 AND reminder_type='collections_default'`, customer))
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1 AND reminder_type='collections_default' AND $2=ANY(installment_ids)`, customer, installment))

}

func TestPostgreSQLCollections_ManualReviewStillAcceptsAuthoritativeSuccess(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	result, input := f.settlement(t, customer, installment, f.now.Add(-time.Minute), 100)
	f.exec(t, `UPDATE payment_attempts SET state='manual_review_required',manual_review_required_at=$2,last_reconciliation_error='lookup timeout',next_reconciliation_at=NULL WHERE installment_id=$1`, installment, f.now)
	_, e := result.Process(f.ctx, input)
	require.NoError(t, e)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM payment_attempts WHERE installment_id=$1 AND state='succeeded' AND financial_outcome_resolved`, installment))
	require.Equal(t, 100, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
}

func TestPostgreSQLCollections_ReconciliationNotFoundKeepsFinancialFreeze(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	result, _ := f.settlement(t, customer, installment, f.now.Add(-time.Minute), 100)
	var attempt model.PaymentAttemptID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT id FROM payment_attempts WHERE installment_id=$1`, installment).Scan(&attempt))
	f.exec(t, `UPDATE payment_attempts SET state='reconciliation_required',reconciliation_reason='financial_core_status_still_unknown',reconciliation_requested_at=$2,reconciliation_attempt_count=1 WHERE id=$1`, attempt, f.now)
	uc, e := reconciliationuc.New(f.pool, result, inboxrp.New(), outboxrp.New(), paymentattemptrp.New(), contractrp.New(), installmentrp.New(), installmentchargerp.New(), creditaccountrp.New(), sha256fingerprint.New(), uuidgen.New(), "fc.reconciliation.acks", "bnpl.audit.events.v1", time.Second, time.Minute, f.clk, lognoop.New(), newFinancialCorePaymentReconciliationObserver())
	require.NoError(t, e)
	message := reconciliationuc.ProcessInput{EventID: uuid.NewString(), EventType: reconciliationevent.ReconciliationResultEventType, EventVersion: "1", SourceService: "financial-core", RawPayload: json.RawMessage(`{"absent":true}`), Data: reconciliationevent.ResultEventData{RequestEventID: reconciliationevent.RequestEventID(attempt, 1), BNPLPaymentAttemptID: attempt, ReconciliationGeneration: 1, Status: reconciliationevent.NotFoundResultStatus, AmountMinor: 100, Currency: "IRR", OccurredAt: f.now}}
	got, e := uc.Process(f.ctx, message)
	require.NoError(t, e)
	require.Equal(t, reconciliationuc.ProcessResultStillReconciliationRequired, got.Result)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM payment_attempts WHERE id=$1 AND state='reconciliation_required' AND NOT financial_outcome_resolved`, attempt))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM contracts WHERE customer_id=$1 AND status='active'`, customer))
}

// settleFixture creates explicit immutable payment evidence for policy/repository
// fixtures. Financial correctness scenarios above use the actual FC consumer.
func (f *collectionsFixture) settleFixture(t *testing.T, id uuid.UUID, paidAt time.Time) {
	t.Helper()
	tx, e := f.pool.Pool.Begin(f.ctx)
	require.NoError(t, e)
	defer tx.Rollback(f.ctx)
	q := &postgres.Tx{Tx: tx}
	i, e := installmentrp.New().Tx(q).LockByID(f.ctx, model.InstallmentID(id))
	require.NoError(t, e)
	charges, e := installmentchargerp.New().Tx(q).ListByInstallmentIDs(f.ctx, []model.InstallmentID{i.ID})
	require.NoError(t, e)
	items, e := model.BuildPaymentAttemptItems(i, charges)
	require.NoError(t, e)
	amount, ok := model.PayableAmountFromItems(items)
	require.True(t, ok)
	attempt := uuid.New()
	_, e = tx.Exec(f.ctx, `INSERT INTO payment_attempts(id,contract_id,installment_id,amount_minor,currency,state,channel,idempotency_key,request_fingerprint,financial_paid_at,applied_at,financial_outcome_resolved) VALUES($1,$2,$3,$4,$5,'succeeded','gateway',$6,$7,$8,$8,true)`, attempt, i.ContractID, i.ID, amount, i.Currency, uuid.NewString(), "sha256:"+strings.Repeat("0", 64), paidAt)
	require.NoError(t, e)
	var ids []model.InstallmentChargeID
	for _, x := range items {
		_, e = tx.Exec(f.ctx, `INSERT INTO payment_attempt_items(payment_attempt_id,item_type,source_id,amount_minor,effect) VALUES($1,$2,$3,$4,$5)`, attempt, x.ItemType, x.SourceID, x.AmountMinor, x.Effect)
		require.NoError(t, e)
		if x.ItemType == model.ChargePaymentAttemptItemType {
			ids = append(ids, model.InstallmentChargeID(x.SourceID))
		}
	}

	if len(ids) > 0 {
		_, e = installmentchargerp.New().Tx(q).MarkSnapshottedChargeIDsPaid(f.ctx, ids, paidAt, paidAt)
		require.NoError(t, e)
	}
	_, e = installmentrp.New().Tx(q).MarkPaid(f.ctx, i.ID, *i.ContractID, amount, paidAt, paidAt)
	require.NoError(t, e)
	require.NoError(t, tx.Commit(f.ctx))
}

func TestPostgreSQLRepaymentReminder_CancelingSuppressesOrdinary(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	f.exec(t, `UPDATE installments SET due_at=$2,grace_period_days=5,status='due' WHERE id=$1`, installment, f.now)
	f.exec(t, `UPDATE contracts SET status='canceling',cancellation_idempotency_key='test',cancellation_reason='customer_requested',cancellation_request_fingerprint=$2,cancellation_requested_at=$3,cancellation_financial_core_idempotency_key='test',cancellation_tenant_id=$4,cancellation_context_id=$5 WHERE customer_id=$1`, customer, "sha256:"+fmt.Sprintf("%064x", 1), f.now, uuid.New(), uuid.New())

	result, e := f.reminders(t, f.now, outboxrp.New()).Dispatch(f.ctx)
	require.NoError(t, e)
	require.Equal(t, 0, result.CreatedCount)
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1`, customer))
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM short_links`))
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM integration_outbox WHERE destination='bnpl.notifications.v1'`))
}

func queryBackendPID(ctx context.Context, tx repo.Tx) (int32, error) {
	rows, err := tx.Query(ctx, `SELECT pg_backend_pid()`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return 0, err
		}

		return 0, fmt.Errorf("pg_backend_pid returned no rows")
	}

	var pid int32
	if err := rows.Scan(&pid); err != nil {
		return 0, err
	}

	return pid, rows.Err()
}

func waitUntilBlockedBy(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
	blockerPID int32,
	timeout time.Duration,
) {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var blocked int
		err := pool.QueryRow(ctx, `
SELECT count(*)::int
FROM pg_stat_activity a
WHERE a.pid <> $1
  AND $1 = ANY (pg_blocking_pids(a.pid))
`, blockerPID).Scan(&blocked)
		require.NoError(t, err)

		if blocked > 0 {
			return
		}

		time.Sleep(20 * time.Millisecond)
	}

	t.Fatalf("timed out after %s waiting for a backend blocked by pid=%d", timeout, blockerPID)
}

func markContractCancelingOnTx(
	ctx context.Context,
	tx repo.Tx,
	contractID model.ContractID,
	at time.Time,
) error {
	_, err := tx.Exec(ctx, `
UPDATE contracts
SET status='canceling',
    cancellation_idempotency_key='race',
    cancellation_reason='customer_requested',
    cancellation_request_fingerprint=$2,
    cancellation_requested_at=$3,
    cancellation_financial_core_idempotency_key='race',
    cancellation_tenant_id=$4,
    cancellation_context_id=$5
WHERE id=$1`, contractID, "sha256:"+fmt.Sprintf("%064x", 2), at, uuid.New(), uuid.New())
	return err
}

func TestPostgreSQLRepaymentReminder_CancelRaceSuppressesOrdinary(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	f.exec(t, `UPDATE installments SET due_at=$2,grace_period_days=5,status='due' WHERE id=$1`, installment, f.now)

	var contractID model.ContractID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT contract_id FROM installments WHERE id=$1`, installment).Scan(&contractID))

	cancelHolding := make(chan int32, 1)
	releaseCancel := make(chan struct{})
	cancelErr := make(chan error, 1)
	type dispatchResult struct {
		created int
		err     error
	}
	dispatchDone := make(chan dispatchResult, 1)

	go func() {
		cancelErr <- f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
			return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				pid, pidErr := queryBackendPID(ctx, tx)
				if pidErr != nil {
					return pidErr
				}

				contractQ := contractrp.New().Tx(tx)
				row, lockErr := contractQ.LockByID(ctx, contractID)
				if lockErr != nil {
					return lockErr
				}

				if row.Status != model.ActiveContractStatus {
					return fmt.Errorf("expected active contract before cancel race, got %s", row.Status)
				}

				cancelHolding <- pid
				<-releaseCancel

				// Update through the same transaction that holds FOR UPDATE so
				// the concurrent reminder LockByID observes canceling on wake.
				return markContractCancelingOnTx(ctx, tx, contractID, f.now)
			})
		})
	}()

	cancelPID := <-cancelHolding

	go func() {
		result, e := f.reminders(t, f.now, outboxrp.New()).Dispatch(f.ctx)
		dispatchDone <- dispatchResult{created: result.CreatedCount, err: e}
	}()

	waitUntilBlockedBy(t, f.ctx, f.pool.Pool, cancelPID, 5*time.Second)

	close(releaseCancel)
	require.NoError(t, <-cancelErr)

	dispatch := <-dispatchDone
	require.NoError(t, dispatch.err)
	require.Equal(t, 0, dispatch.created)
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1`, customer))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM contracts WHERE id=$1 AND status='canceling'`, contractID))
}

func TestPostgreSQLRepaymentReminder_ReminderHoldsContractBeforeCancel(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	f.exec(t, `UPDATE installments SET due_at=$2,grace_period_days=5,status='due' WHERE id=$1`, installment, f.now)

	var (
		contractID         model.ContractID
		externalCustomerID model.ExternalCustomerID
	)
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `
SELECT i.contract_id, cp.external_customer_id
FROM installments i
JOIN customer_profiles cp ON cp.id = i.customer_id
WHERE i.id=$1`, installment).Scan(&contractID, &externalCustomerID))

	reminderHolding := make(chan int32, 1)
	releaseReminder := make(chan struct{})
	reminderErr := make(chan error, 1)
	cancelErr := make(chan error, 1)

	businessDate := time.Date(f.now.Year(), f.now.Month(), f.now.Day(), 0, 0, 0, 0, time.UTC)
	idempotencyKey := reminderv1.NotificationIdempotencyKey(
		model.InstallmentID(installment),
		model.DueTodayReminderType,
		businessDate,
	)

	// Reminder acquires Contract → Installment first (ordinary persist order),
	// writes ShortLink+Reminder+Outbox while still active, and only then
	// commits so cancellation — blocked on the same Contract — proceeds after.
	go func() {
		reminderErr <- f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
			return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				pid, pidErr := queryBackendPID(ctx, tx)
				if pidErr != nil {
					return pidErr
				}

				contractQ := contractrp.New().Tx(tx)
				row, lockErr := contractQ.LockByID(ctx, contractID)
				if lockErr != nil {
					return lockErr
				}

				if row.Status != model.ActiveContractStatus {
					return fmt.Errorf("expected active contract for reminder-first race, got %s", row.Status)
				}

				installmentQ := installmentrp.New().Tx(tx)
				lockedInstallment, lockInstErr := installmentQ.LockByID(ctx, model.InstallmentID(installment))
				if lockInstErr != nil {
					return lockInstErr
				}

				if lockedInstallment.CustomerID != customer {
					return fmt.Errorf("installment customer mismatch")
				}

				shortLinkID := model.ShortLinkID(uuid.New())
				code := strings.ReplaceAll(uuid.NewString(), "-", "")[:10]
				if _, createLinkErr := shortlinkrp.New().Tx(tx).Create(
					ctx,
					shortLinkID,
					code,
					"https://pay.example.com/installments",
					nil,
					f.now,
					f.now,
				); createLinkErr != nil {
					return createLinkErr
				}

				reminderID := model.RepaymentReminderID(uuid.New())
				if _, createReminderErr := repaymentreminderrp.New().Tx(tx).Create(ctx, repo.CreateRepaymentReminder{
					ID:                         reminderID,
					CustomerID:                 customer,
					ExternalCustomerID:         externalCustomerID,
					BusinessDate:               businessDate,
					ReminderType:               model.DueTodayReminderType,
					PolicyVersion:              reminderv1.PolicyVersion,
					TemplateID:                 reminderv1.TemplateDueToday,
					ShortLinkID:                shortLinkID,
					PaymentURL:                 "s.example.com/" + code,
					InstallmentIDs:             []model.InstallmentID{model.InstallmentID(installment)},
					NotificationIdempotencyKey: idempotencyKey,
					CreatedAt:                  f.now,
				}); createReminderErr != nil {
					return createReminderErr
				}

				if _, createOutboxErr := outboxrp.New().Tx(tx).Create(ctx, repo.CreateOutboxMessage{
					Destination: "bnpl.notifications.v1",
					MessageKey:  externalCustomerID.String(),
					EventType:   "notification.sms.request",
					Payload:     json.RawMessage(`{"test":true}`),
					CreatedAt:   f.now,
				}); createOutboxErr != nil {
					return createOutboxErr
				}

				reminderHolding <- pid
				<-releaseReminder
				return nil
			})
		})
	}()

	reminderPID := <-reminderHolding

	go func() {
		cancelErr <- f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
			return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				contractQ := contractrp.New().Tx(tx)
				_, lockErr := contractQ.LockByID(ctx, contractID)
				if lockErr != nil {
					return lockErr
				}

				return markContractCancelingOnTx(ctx, tx, contractID, f.now)
			})
		})
	}()

	waitUntilBlockedBy(t, f.ctx, f.pool.Pool, reminderPID, 5*time.Second)

	close(releaseReminder)
	require.NoError(t, <-reminderErr)
	require.NoError(t, <-cancelErr)

	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM contracts WHERE id=$1 AND status='canceling'`, contractID))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1`, customer),
		"ordinary reminder committed while Contract was active must remain")
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM short_links`))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM integration_outbox WHERE destination='bnpl.notifications.v1'`))

	again, againErr := f.reminders(t, f.now.Add(time.Minute), outboxrp.New()).Dispatch(f.ctx)
	require.NoError(t, againErr)
	require.Equal(t, 0, again.CreatedCount)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM repayment_reminders WHERE customer_id=$1`, customer))
}

func rewriteFixtureSchemaSQL(sql, schema string) string {
	out := strings.ReplaceAll(sql, "SET search_path TO bnpl;", "SET search_path TO "+schema+";")
	out = strings.ReplaceAll(out, "bnpl.", schema+".")
	out = strings.ReplaceAll(out, "SET search_path = bnpl, pg_temp", "SET search_path = "+schema+", pg_temp")
	out = strings.ReplaceAll(out, "pg_catalog, bnpl", "pg_catalog, "+schema)
	return out
}

// TestCollectionsSharesPersonLockWithOtherAccounts proves that a default
// assessment for account A cannot commit while account B is creating a
// contract under their shared legal-person credit-owner lock.
func TestCollectionsSharesPersonLockWithOtherAccounts(t *testing.T) {
	f := newCollectionsFixture(t)
	customerA, _ := f.seed(t)

	var ownerID uuid.UUID
	err := f.pool.Pool.QueryRow(
		f.ctx,
		"SELECT credit_owner_id FROM customer_profiles WHERE id=$1",
		customerA,
	).Scan(&ownerID)
	require.NoError(t, err)

	customerB := uuid.New()
	externalSubjectB := uuid.New()
	f.exec(
		t,
		`INSERT INTO customer_profiles (
			id, external_subject_id, external_customer_id,
			credit_owner_id, jurisdiction, status
		) VALUES ($1,$2,$3,$4,'IR','active')`,
		customerB,
		externalSubjectB,
		uuid.New(),
		ownerID,
	)

	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()

	go func() {
		done <- f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				err := f.uc.LockCreditOwnerForCheckout(
					ctx,
					tx,
					model.ExternalSubjectID(externalSubjectB),
				)
				if err != nil {
					return err
				}

				close(held)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
		})
	}()

	select {
	case <-held:
	case err := <-done:
		t.Fatalf("acquire B credit-owner lock: %v", err)
	case <-f.ctx.Done():
		t.Fatal("timed out acquiring B credit-owner lock")
	}

	// The collection transaction must block before reading/writing default
	// state, even though account A and B have DIFFERENT customer profile IDs.
	blockedCtx, cancel := context.WithTimeout(f.ctx, 200*time.Millisecond)
	_, err = f.uc.AssessCustomer(blockedCtx, customerA)
	cancel()
	require.Error(t, err, "collections assessment must wait for the same legal-person lock")

	close(release)
	require.NoError(t, <-done)

	// Once B's contract-side transaction ends, normal assessment recovers.
	_, err = f.uc.AssessCustomer(f.ctx, customerA)
	require.NoError(t, err)
}

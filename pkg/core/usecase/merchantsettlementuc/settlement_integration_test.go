//go:build development && integration

package merchantsettlementuc

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantcommissionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementadjustmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementinstallmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementplanrp"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/calendar/jalali"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// pgSettlementFixture runs the settlement use case against a disposable
// PostgreSQL schema built from the canonical baseline, so claim leases,
// SKIP LOCKED, and status guards are the real SQL rather than fakes.
type pgSettlementFixture struct {
	ctx      context.Context
	pool     *postgres.Pool
	clock    *testClock
	client   *fakeClient
	policies *fakePolicies

	customer    uuid.UUID
	account     uuid.UUID
	merchant    uuid.UUID
	outlet      model.MerchantOutletID
	terminal    model.MerchantTerminalID
	agreementID uuid.UUID

	activatedAt time.Time
}

func newPGSettlementFixture(t *testing.T, settlementJSON string) *pgSettlementFixture {
	t.Helper()

	return newPGSettlementFixtureWithPolicies(t, commissionThreePercent, settlementJSON)
}

func newPGSettlementFixtureWithPolicies(t *testing.T, commissionJSON string, settlementJSON string) *pgSettlementFixture {
	t.Helper()
	return newPGSettlementFixtureWithMerchantExternal(t, commissionJSON, settlementJSON, uuid.New())
}

func newPGSettlementFixtureWithMerchantExternal(t *testing.T, commissionJSON, settlementJSON string, merchantExternal uuid.UUID) *pgSettlementFixture {
	t.Helper()

	dsn := os.Getenv("COLLECTIONS_TEST_DATABASE_URL")
	require.NotEmpty(t, dsn, "dedicated disposable PostgreSQL is required; tests never skip")

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	t.Cleanup(cancel)

	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)

	schema := "settlement_it_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.ConnConfig.RuntimeParams["lock_timeout"] = "5000"
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "15000"
	cfg.MaxConns = 16

	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { pool.Close() })

	activatedAt := jalaliInstant(t, jalali.Date{Year: 1404, Month: 8, Day: 15}, 15, 30)
	f := &pgSettlementFixture{
		ctx:         ctx,
		pool:        pool,
		clock:       newTestClock(activatedAt),
		client:      newFakeClient(),
		policies:    newFakePolicies(t, commissionJSON, settlementJSON),
		customer:    uuid.New(),
		account:     uuid.New(),
		merchant:    uuid.New(),
		outlet:      model.MerchantOutletID(uuid.New()),
		terminal:    model.MerchantTerminalID(uuid.New()),
		agreementID: uuid.New(),
		activatedAt: activatedAt,
	}

	f.exec(t, "CREATE SCHEMA "+schema)

	ddl, err := os.ReadFile("../../../adapter/db/postgres/migrationsrp/000_schema.sql")
	require.NoError(t, err)

	baseline := strings.SplitN(
		string(ddl),
		"-- MANAGED DATABASE PERMISSIONS: canonical initial grants (pre-release)",
		2,
	)[0]
	f.exec(t, rewriteSettlementFixtureSchemaSQL(baseline, schema))
	f.exec(t, financingplanfixture.SeedSQL)
	f.exec(t, agreementfixture.SeedTemplateSQL)

	f.exec(t, `WITH created_credit_owner AS (
  INSERT INTO credit_owners(national_code) VALUES (lpad((floor(random()*10000000000)::bigint)::text,10,'0'))
  RETURNING id
) INSERT INTO customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
SELECT $1,$2,$3,id,'IR','active' FROM created_credit_owner`, f.customer, uuid.New(), uuid.New())
	f.exec(t, `INSERT INTO merchant_profiles(id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction) VALUES($1,$2,'settlement-it','active','low',12,'IR')`, f.merchant, merchantExternal)
	f.exec(t, `INSERT INTO merchant_outlets(id, merchant_profile_id, external_merchant_id, external_outlet_id, status, presences, jurisdiction)
SELECT $1,id, external_merchant_id,$2,'active','["PHYSICAL"]','IR' FROM merchant_profiles WHERE id=$3`, f.outlet, uuid.New(), f.merchant)
	f.exec(t, `INSERT INTO merchant_terminals(id, merchant_outlet_id, external_merchant_id, terminal_id, channel, status)
SELECT $1,id,external_merchant_id,1,'pos','active' FROM merchant_outlets WHERE id=$2`, f.terminal, f.outlet)
	f.exec(
		t,
		agreementfixture.InsertTypedMerchantAgreementSQL,
		f.merchant,
		f.agreementID,
		string(fixtureSignedTerms(t, f.policies, f.activatedAt)),
	)
	f.exec(t, `INSERT INTO credit_accounts(id,customer_id,currency,status,effective_from) VALUES($1,$2,'IRR','active',now())`, f.account, f.customer)

	return f
}

func rewriteSettlementFixtureSchemaSQL(sql, schema string) string {
	out := strings.ReplaceAll(sql, "SET search_path TO bnpl;", "SET search_path TO "+schema+";")
	out = strings.ReplaceAll(out, "bnpl.", schema+".")
	out = strings.ReplaceAll(out, "SET search_path = bnpl, pg_temp", "SET search_path = "+schema+", pg_temp")
	out = strings.ReplaceAll(out, "pg_catalog, bnpl", "pg_catalog, "+schema)

	return out
}

func (f *pgSettlementFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()

	_, err := f.pool.Pool.Exec(f.ctx, sql, args...)
	require.NoError(t, err)
}

// seedMerchantPOS creates a selling point owned by the exact fixture merchant.
func (f *pgSettlementFixture) seedMerchantPOS(t *testing.T, merchant uuid.UUID) (model.MerchantOutletID, model.MerchantTerminalID) {
	t.Helper()
	outlet := model.MerchantOutletID(uuid.New())
	terminal := model.MerchantTerminalID(uuid.New())
	f.exec(t, `INSERT INTO merchant_outlets(id, merchant_profile_id, external_merchant_id, external_outlet_id, status, presences, jurisdiction)
SELECT $1,id, external_merchant_id,$2,'active','["PHYSICAL"]','IR' FROM merchant_profiles WHERE id=$3`, outlet, uuid.New(), merchant)
	f.exec(t, `INSERT INTO merchant_terminals(id, merchant_outlet_id, external_merchant_id, terminal_id, channel, status)
SELECT $1,id,external_merchant_id,(SELECT COALESCE(MAX(terminal_id),0)+1 FROM merchant_terminals),'pos','active' FROM merchant_outlets WHERE id=$2`, terminal, outlet)
	return outlet, terminal
}

// contract inserts one active, Financial Core recognized pay_in_4 contract
// and its checkout allocation.
func (f *pgSettlementFixture) contract(t *testing.T) model.Contract {
	t.Helper()

	return f.contractWithGross(t, testGrossAmountMinor)
}

func (f *pgSettlementFixture) contractWithGross(t *testing.T, gross uint64) model.Contract {
	t.Helper()
	return f.contractWithCheckoutStatus(t, gross, model.CompletedCheckoutSessionStatus)
}

func (f *pgSettlementFixture) contractWithCheckoutStatus(t *testing.T, gross uint64, status model.CheckoutSessionStatus) model.Contract {
	t.Helper()
	return f.contractWithCheckoutChannel(t, gross, model.POSPurchaseChannel, status)
}

func (f *pgSettlementFixture) contractWithCheckoutChannel(t *testing.T, gross uint64, channel model.PurchaseChannel, status model.CheckoutSessionStatus) model.Contract {
	t.Helper()
	outlet := f.outlet
	terminal := &f.terminal
	var link *model.MerchantPaymentLinkID
	origin, method := "external_partner", "merchant_verified"
	if channel != model.POSPurchaseChannel {
		outlet = model.MerchantOutletID(uuid.New())
		externalOutlet := model.ExternalOutletID(uuid.New())
		f.exec(t, `INSERT INTO merchant_outlets(id, merchant_profile_id, external_merchant_id, external_outlet_id, status, presences, jurisdiction)
SELECT $1,id, external_merchant_id,$2,'active','["VIRTUAL"]','IR' FROM merchant_profiles WHERE id=$3`, outlet, externalOutlet, f.merchant)
		if channel == model.OnlinePurchaseChannel {
			id := model.MerchantTerminalID(uuid.New())
			terminal = &id
			f.exec(t, `INSERT INTO merchant_terminals(id, merchant_outlet_id, external_merchant_id, terminal_id, channel, status)
SELECT $1,id,external_merchant_id,2,'online','active' FROM merchant_outlets WHERE id=$2`, id, outlet)
		} else {
			id := model.MerchantPaymentLinkID(uuid.New())
			link, terminal = &id, nil
			origin, method = "internal", "automatic"
			token, err := merchantpaymentlink.GeneratePublicToken(rand.Reader)
			require.NoError(t, err)
			f.exec(t, `INSERT INTO merchant_payment_links(id,merchant_profile_id,merchant_outlet_id,external_merchant_id,external_outlet_id,public_token,root_link_id,version,status,valid_from)
SELECT $1,merchant_profile_id,id,external_merchant_id,external_outlet_id,$2,$1,1,'active',now() FROM merchant_outlets WHERE id=$3`, id, token, outlet)
		}
	}

	contractID, decisionID := uuid.New(), uuid.New()
	entitlement := model.ExternalMerchantEntitlementID(uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.fixture.entitlement:"+contractID.String())))

	f.exec(t, `INSERT INTO decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,decided_at,idempotency_key,idempotency_fingerprint) VALUES($1,'credit_limit','customer_profile',$2,'approved',ARRAY['CHECKOUT_APPROVED'],'checkout_contract_approval','settlement_it','IR','system',now(),$3,$4)`, decisionID, f.customer, uuid.NewString(), "sha256:"+strings.Repeat("0", 64))
	f.exec(
		t,
		`INSERT INTO contracts(
			id,decision_id,checkout_key,customer_id,credit_account_id,merchant_profile_id,merchant_outlet_id,
			purchase_channel,credit_kind,financing_plan_version_id,financing_plan_code,
			agreement_id,agreement_template_id,agreement_template_version,
			currency,requested_amount_minor,approved_financed_amount_minor,installment_count,
			payable_now_amount_minor,remaining_principal_amount_minor,status,expires_at,activated_at,
			financial_merchant_entitlement_id,financial_receivable_id
		) VALUES(
			$1,$2,$3,$4,$5,$6,$12,
			$13,'pay_in_installments','bb33d4a5-4f62-44b5-b206-427bab9fb5b7','pay_in_4_upfront',
			$9,$10,$11,
			'IRR',$7,$7,4,0,$7,'active',now(),$8,NULL,NULL
		)`,
		contractID,
		decisionID,
		uuid.NewString(),
		f.customer,
		f.account,
		f.merchant,
		gross,
		f.activatedAt,
		f.agreementID,
		agreementfixture.MerchantCooperationTemplateID,
		agreementfixture.TemplateVersion,
		outlet,
		channel,
	)
	f.exec(
		t,
		`INSERT INTO checkout_decision_allocations(
			decision_id,checkout_key,customer_id,merchant_profile_id,merchant_outlet_id,purchase_channel,purchase_source_id,
			requested_amount_minor,approved_financed_amount_minor,upfront_amount_minor,available_credit_minor,
			currency,installment_count,credit_kind,financing_plan_id,financing_plan_version_id,financing_plan_code,
			initial_payment_required,agreement_id,agreement_template_id,agreement_template_version,
			business_rule_id,business_rule_version,expires_at
		) SELECT
			decision_id,checkout_key,customer_id,merchant_profile_id,merchant_outlet_id,purchase_channel,$2,
			requested_amount_minor,approved_financed_amount_minor,0,requested_amount_minor,
			'IRR',4,'pay_in_installments','501f9ef2-e133-4a73-aba6-f1fe6d4eb793','bb33d4a5-4f62-44b5-b206-427bab9fb5b7','pay_in_4_upfront',
			TRUE,agreement_id,agreement_template_id,agreement_template_version,
			'checkout_full_financing_only','v1',now()+interval '1 hour'
		FROM contracts WHERE id=$1`,
		contractID,
		uuid.New(),
	)

	if status != "" {
		// Use realistic linked POS checkout completion/hold evidence. The
		// settlement tests are not checkout-origination tests.
		f.exec(t, `INSERT INTO checkout_sessions(merchant_profile_id,merchant_outlet_id,customer_id,purchase_channel,merchant_terminal_id,
    merchant_payment_link_id,idempotency_key,merchant_order_id,public_token,origin,return_destination,return_url,requested_amount_minor,currency,status,
    expires_at,decision_id,contract_id,verification_pending_at,verification_deadline_at,verification_policy_version,
    completion_method,merchant_verified_at,merchant_verified_terminal_id,cancellation_pending_at,completed_at,created_at,updated_at)
SELECT merchant_profile_id,merchant_outlet_id,customer_id,purchase_channel,$1,$7,$2,$3,'cs_'||md5(random()::text)||md5(random()::text),
    $8,'default','https://merchant.example/return',requested_amount_minor,currency,$4,$5::timestamptz+interval '1 day',decision_id,id,
    CASE WHEN $4 IN ('verify_pending','cancellation_pending') OR ($4='completed' AND $9='merchant_verified') THEN $5::timestamptz END,
    CASE WHEN $4 IN ('verify_pending','cancellation_pending') OR ($4='completed' AND $9='merchant_verified') THEN $5::timestamptz+interval '30 minutes' END,
    CASE WHEN $4 IN ('verify_pending','cancellation_pending') OR ($4='completed' AND $9='merchant_verified') THEN 'fixture-policy' END,
    CASE WHEN $4='completed' THEN $9 END,
    CASE WHEN $4='completed' AND $9='merchant_verified' THEN $5::timestamptz+interval '1 minute' END,
    CASE WHEN $4='completed' AND $9='merchant_verified' THEN $1::uuid END,
    CASE WHEN $4='cancellation_pending' THEN $5::timestamptz+interval '30 minutes' END,
    CASE WHEN $4='completed' THEN $5::timestamptz+interval '1 minute' END,$5,$5
FROM contracts WHERE id=$6`,
			terminal,
			uuid.NewString(),
			uuid.NewString(),
			status,
			f.activatedAt,
			contractID,
			link,
			origin,
			method,
		)
	}

	activatedAt := f.activatedAt

	return model.Contract{
		ID:                             model.ContractID(contractID),
		DecisionID:                     model.DecisionID(decisionID),
		MerchantProfileID:              model.MerchantProfileID(f.merchant),
		MerchantOutletID:               &outlet,
		Currency:                       model.IRRCurrency,
		RequestedAmountMinor:           gross,
		Status:                         model.ActiveContractStatus,
		FinancialMerchantEntitlementID: &entitlement,
		ActivatedAt:                    &activatedAt,
		AgreementID:                    model.AgreementID(f.agreementID),
		AgreementTemplateID:            settlementFixtureTemplateID,
		AgreementTemplateVersion:       agreementfixture.TemplateVersion,
		FinancingPlanCode:              "pay_in_4_upfront",
		FinancingPlanVersionID:         settlementFixturePlanVersionID,
		PurchaseChannel:                channel,
	}
}

func (f *pgSettlementFixture) useCase(t *testing.T, owner string, client extmerchantsettlement.Client) *UseCase {
	t.Helper()

	return f.useCaseWithRecovery(t, owner, client, extmerchantsettlement.UnavailableRecoveryStatus{})
}

func (f *pgSettlementFixture) useCaseWithRecovery(
	t *testing.T,
	owner string,
	client extmerchantsettlement.Client,
	recovery extmerchantsettlement.RecoveryStatusClient,
) *UseCase {
	t.Helper()

	uc, err := New(
		f.pool,
		merchantcommissionrp.New(),
		merchantsettlementplanrp.New(),
		merchantsettlementinstallmentrp.New(),
		merchantsettlementadjustmentrp.New(),
		contractrp.New(),
		merchantprofilerp.New(),
		checkoutdecisionallocationrp.New(),
		agreementrp.New(),
		f.policies,
		f.policies,
		f.policies,
		client,
		recovery,
		f.clock,
		lognoop.New(),
		defaultSettings(owner),
	)
	require.NoError(t, err)

	return uc
}

func (f *pgSettlementFixture) freeze(uc *UseCase, contract model.Contract) error {
	return f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return uc.FreezeOriginationTx(ctx, tx, contract)
		})
	})
}

// activate binds the authoritative activation to already frozen terms.
func (f *pgSettlementFixture) activate(t *testing.T, uc *UseCase, contract model.Contract) {
	t.Helper()

	quote := f.activationQuote(t, uc, contract)

	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return uc.RecordActivationTx(ctx, tx, quote, *contract.ActivatedAt)
		})
	}))
}

func (f *pgSettlementFixture) activationQuote(t *testing.T, uc *UseCase, contract model.Contract) ActivationQuote {
	t.Helper()

	var frozen bool
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx,
		`SELECT EXISTS (SELECT 1 FROM merchant_commission_quotes WHERE contract_id = $1)`,
		contract.ID,
	).Scan(&frozen))
	if !frozen {
		require.NoError(t, f.freeze(uc, contract))
	}

	f.exec(t, `UPDATE contracts
	    SET financial_merchant_entitlement_id = $2::uuid, financial_receivable_id = $2::uuid::text
	    WHERE id = $1 AND financial_merchant_entitlement_id IS NULL`,
		contract.ID,
		*contract.FinancialMerchantEntitlementID,
	)

	quote, err := uc.QuoteActivation(f.ctx, contract)
	require.NoError(t, err)

	return quote
}

func (f *pgSettlementFixture) plan(t *testing.T, contractID model.ContractID) model.MerchantSettlementPlan {
	t.Helper()

	var plan model.MerchantSettlementPlan
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		planQ := merchantsettlementplanrp.New().Conn(conn)

		var err error
		plan, err = planQ.GetByContractID(ctx, contractID)

		return err
	}))

	return plan
}

func (f *pgSettlementFixture) installments(
	t *testing.T,
	contractID model.ContractID,
) []model.MerchantSettlementInstallment {
	t.Helper()

	planID := f.plan(t, contractID).ID

	var rows []model.MerchantSettlementInstallment
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		installmentQ := merchantsettlementinstallmentrp.New().Conn(conn)

		var err error
		rows, err = installmentQ.ListByPlanID(ctx, planID)

		return err
	}))

	return rows
}

// slowClient widens the window in which two replicas could race on the same
// installment by holding every Execute call open briefly.
type slowClient struct {
	*fakeClient

	delay time.Duration
}

func (c slowClient) Execute(
	ctx context.Context,
	input extmerchantsettlement.ExecuteInput,
) (extmerchantsettlement.ExecuteResult, error) {
	time.Sleep(c.delay)

	return c.fakeClient.Execute(ctx, input)
}

func TestPostgreSQLSettlement_ConcurrentReplicasExecuteEachInstallmentOnce(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	client := slowClient{fakeClient: f.client, delay: 20 * time.Millisecond}

	replicas := []*UseCase{
		f.useCase(t, "replica-a", client),
		f.useCase(t, "replica-b", client),
		f.useCase(t, "replica-c", client),
	}
	for _, uc := range replicas {
		uc.settings.BatchSize = 3
	}

	contracts := make([]model.Contract, 0, 6)
	for range 6 {
		contract := f.contract(t)
		f.activate(t, replicas[0], contract)
		contracts = append(contracts, contract)
	}

	lastDue := f.installments(t, contracts[0].ID)[1].DueAt
	f.clock.Set(lastDue.Add(time.Hour))

	var (
		wg    sync.WaitGroup
		start = make(chan struct{})
		errs  = make(chan error, len(replicas)*6)
	)

	for _, uc := range replicas {
		wg.Add(1)

		go func(uc *UseCase) {
			defer wg.Done()
			<-start

			for range 6 {
				if _, err := uc.processLegacyFixtureDue(f.ctx); err != nil {
					errs <- err
				}
			}
		}(uc)
	}

	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}

	keys := f.client.executeKeys()
	require.Len(t, keys, 12, "every installment is executed exactly once across replicas")

	seen := map[string]bool{}
	for _, key := range keys {
		require.False(t, seen[key], "idempotency key %s executed twice", key)
		seen[key] = true
	}

	for _, contract := range contracts {
		for _, row := range f.installments(t, contract.ID) {
			require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)
			require.True(t, seen[row.IdempotencyKey])
		}
	}
}

func TestPostgreSQLSettlement_LeaseExpiryReclaimsWithSameKeyAndFencesStaleWorker(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	workerA := f.useCase(t, "worker-a", f.client)
	workerB := f.useCase(t, "worker-b", f.client)

	contract := f.contract(t)
	f.activate(t, workerA, contract)

	due := f.installments(t, contract.ID)[0].DueAt
	f.clock.Set(due.Add(time.Hour))

	claimedByA, err := workerA.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, claimedByA, 1)

	// The live lease blocks the second replica.
	result, err := workerB.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Zero(t, result.Claimed)
	require.Empty(t, f.client.executeKeys())

	// Worker A stalls past its lease; worker B re-claims the same row.
	f.clock.Set(due.Add(time.Hour + 6*time.Minute))

	result, err = workerB.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Claimed)
	require.Equal(t, 1, result.Sent)

	// The stale worker is fenced: it neither executes nor overwrites.
	var stale ProcessResult
	_, err = workerA.executeClaimed(f.ctx, claimedByA[0], &stale)
	require.NoError(t, err)
	require.NoError(t, workerA.markSent(f.ctx, claimedByA[0], "stale-instruction", "", &stale))
	require.Equal(t, 1, stale.Unresolved)

	keys := f.client.executeKeys()
	require.Equal(t, []string{claimedByA[0].IdempotencyKey}, keys)

	row := f.installments(t, contract.ID)[0]
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status)
	require.Equal(t, "fc-instruction:"+row.IdempotencyKey, *row.FinancialSettlementInstructionID)
}

func TestPostgreSQLSettlement_SameWorkerLeaseGenerationFencesReleaseAndDispatch(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "same-worker", f.client)
	contract := f.contract(t)
	f.activate(t, uc, contract)

	now := f.installments(t, contract.ID)[0].DueAt.Add(time.Hour)
	f.clock.Set(now)
	old, err := uc.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, old, 1)
	f.clock.Set(now.Add(6 * time.Minute))
	current, err := uc.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, current, 1)
	require.Equal(t, old[0].ClaimGeneration+1, current[0].ClaimGeneration)
	require.Equal(t, old[0].IdempotencyKey, current[0].IdempotencyKey)

	require.NoError(t, uc.releaseClaim(f.ctx, old[0]))
	_, ok, err := uc.prepareExecution(f.ctx, old[0])
	require.NoError(t, err)
	require.False(t, ok)
	row := f.installments(t, contract.ID)[0]
	require.Equal(t, current[0].ClaimGeneration, row.ClaimGeneration)
	require.Equal(t, model.ClaimedMerchantSettlementInstallmentStatus, row.Status)

	var result ProcessResult
	_, err = uc.executeClaimed(f.ctx, current[0], &result)
	require.NoError(t, err)
	require.Equal(t, 1, result.Sent)
	require.Equal(t, []string{row.IdempotencyKey}, f.client.executeKeys())
}

func TestPostgreSQLSettlement_ReconcileBatchRotatesIndependentlyOfBusinessTimestamp(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "fair-workers", f.client)
	uc.settings.BatchSize = 50
	contracts := make([]model.Contract, 0, 52)
	var due time.Time
	for range 52 {
		contract := f.contract(t)
		f.activate(t, uc, contract)
		contracts = append(contracts, contract)
		due = f.installments(t, contract.ID)[0].DueAt
	}

	f.clock.Set(due.Add(time.Hour))
	for _, count := range []int{50, 2} {
		result, err := uc.processLegacyFixtureDue(f.ctx)
		require.NoError(t, err)
		require.Equal(t, count, result.Claimed)
	}

	f.clock.Set(f.clock.Now().Add(10 * time.Minute))
	before := make(map[model.MerchantSettlementInstallmentID]time.Time, len(contracts))
	for _, contract := range contracts {
		row := f.installments(t, contract.ID)[0]
		before[row.ID] = row.UpdatedAt
	}

	for range 2 {
		_, err := uc.processLegacyFixtureDue(f.ctx)
		require.NoError(t, err)
	}

	for _, contract := range contracts {
		row := f.installments(t, contract.ID)[0]
		require.NotNil(t, row.LastReconciledAt)
		require.NotNil(t, row.NextReconcileAt)
		require.True(t, row.NextReconcileAt.After(f.clock.Now()))
		require.Equal(t, before[row.ID], row.UpdatedAt, "polling has an independent technical clock")
	}
}

func TestPostgreSQLSettlement_TimeoutIsNotTerminalAndReconcilesOriginalKey(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "worker-a", f.client)

	contract := f.contract(t)
	f.activate(t, uc, contract)

	due := f.installments(t, contract.ID)[0].DueAt
	f.clock.Set(due.Add(time.Hour))
	f.client.executeErrs = []error{cerr.ServiceUnavailable(context.DeadlineExceeded)}

	result, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Unresolved)
	require.Zero(t, result.Failed)

	row := f.installments(t, contract.ID)[0]
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, row.Status, "timeout retains the frozen instruction")
	require.Nil(t, row.ClaimUntil)
	require.NotNil(t, row.NextReconcileAt)
	require.Nil(t, row.SucceededAt)

	result, err = uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Zero(t, result.Claimed, "nothing is re-executed while the lease holds")

	f.clock.Set(due.Add(time.Hour + 6*time.Minute))

	f.client.succeed(t, row, f.clock.Now())
	result, err = uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Succeeded)
	require.Equal(t, []string{row.IdempotencyKey}, f.client.executeKeys())
}

func TestPostgreSQLSettlement_SucceededInstallmentCannotBeReexecutedOrRewritten(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "worker-a", f.client)

	contract := f.contract(t)
	f.activate(t, uc, contract)

	due := f.installments(t, contract.ID)[0].DueAt
	f.clock.Set(due.Add(time.Hour))

	_, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)

	f.client.succeed(t, f.installments(t, contract.ID)[0], f.clock.Now())
	f.clock.Set(f.clock.Now().Add(10 * time.Minute))

	result, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Succeeded)

	succeeded := f.installments(t, contract.ID)[0]
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, succeeded.Status)
	require.Equal(t, model.CompletedMerchantSettlementPlanStatus, f.plan(t, contract.ID).Status)

	// Any later run, even far beyond every lease, never re-executes it.
	f.clock.Set(due.AddDate(0, 3, 0))

	result, err = uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Zero(t, result.Claimed)
	require.Len(t, f.client.executeKeys(), 1)

	// Every write path that a manual retry could use is refused by SQL.
	now := f.clock.Now().UTC()
	instruction := "manual-retry"
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			installmentQ := merchantsettlementinstallmentrp.New().Tx(tx)

			_, updateErr := installmentQ.UpdateStatus(
				ctx,
				succeeded.ID,
				model.PendingMerchantSettlementInstallmentStatus,
				now,
			)
			require.Error(t, updateErr, "succeeded cannot be reset to pending")

			_, cancelErr := installmentQ.MarkCanceled(ctx, succeeded.ID, now)
			require.Error(t, cancelErr, "succeeded cannot be canceled")

			_, adjustErr := installmentQ.AdjustAmount(ctx, succeeded.ID, 1, now)
			require.Error(t, adjustErr, "succeeded amount cannot be rewritten")

			_, sentErr := installmentQ.MarkSent(ctx, repo.MarkMerchantSettlementInstallmentSentParams{
				ID:                               succeeded.ID,
				ClaimOwner:                       "worker-a",
				FinancialSettlementInstructionID: &instruction,
				UpdatedAt:                        now,
			})
			require.Error(t, sentErr, "succeeded cannot be moved back to sent")

			return nil
		})
	}))

	after := f.installments(t, contract.ID)[0]
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, after.Status)
	require.Equal(t, succeeded.AmountMinor, after.AmountMinor)
}

func TestPostgreSQLSettlement_ReconcileRecoversInFlightAndSentInstallments(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "worker-a", f.client)

	inFlight := f.contract(t)
	f.activate(t, uc, inFlight)

	accepted := f.contract(t)
	f.activate(t, uc, accepted)

	due := f.installments(t, inFlight.ID)[0].DueAt
	f.clock.Set(due.Add(time.Hour))

	// One Execute reports the key is already in flight (no instruction id),
	// the other is accepted normally.
	f.client.executeErrs = []error{extmerchantsettlement.ErrInFlight, nil}

	result, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 2, result.Claimed)

	for _, contract := range []model.Contract{inFlight, accepted} {
		require.Equal(
			t,
			model.SentMerchantSettlementInstallmentStatus,
			f.installments(t, contract.ID)[0].Status,
		)
	}

	// Without an authoritative result nothing is marked succeeded.
	result, err = uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Zero(t, result.Succeeded)

	for _, contract := range []model.Contract{inFlight, accepted} {
		f.client.succeed(t, f.installments(t, contract.ID)[0], f.clock.Now())
	}
	f.clock.Set(f.clock.Now().Add(10 * time.Minute))

	result, err = uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 2, result.Succeeded)

	for _, contract := range []model.Contract{inFlight, accepted} {
		row := f.installments(t, contract.ID)[0]
		require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, row.Status)
		require.NotNil(t, row.SucceededAt)
		require.Equal(t, model.CompletedMerchantSettlementPlanStatus, f.plan(t, contract.ID).Status)
	}

	require.Len(t, f.client.executeKeys(), 2)
}

func TestPostgreSQLSettlement_RefundDuringClaimFailsClosed(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	uc := f.useCase(t, "worker-a", f.client)

	contract := f.contract(t)
	f.activate(t, uc, contract)

	before := f.installments(t, contract.ID)
	f.clock.Set(before[0].DueAt.Add(time.Hour))

	claimed, err := uc.claimDue(f.ctx)
	require.NoError(t, err)
	require.Len(t, claimed, 1)

	_, err = uc.AdjustForRefund(f.ctx, AdjustForRefundInput{
		ContractID:                contract.ID,
		RemainingGrossAmountMinor: 40_000_000,
		AdjustmentKey:             "refund-during-claim",
	})
	require.ErrorIs(t, err, ErrSettlementInFlight)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

	after := f.installments(t, contract.ID)
	for i := range before {
		require.Equal(t, before[i].AmountMinor, after[i].AmountMinor)
	}

	require.Zero(t, f.plan(t, contract.ID).RecoverableAmountMinor)
	require.Empty(t, f.client.adjusts)
}

func TestPostgreSQLSettlement_RefundsAfterPartialPayoutAreCumulativeAndNeverRewriteHistory(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	uc := f.useCase(t, "worker-a", f.client)

	contract := f.contract(t)
	f.activate(t, uc, contract)

	// Partial refund before any payout redistributes the unpaid net.
	out, err := uc.AdjustForRefund(f.ctx, AdjustForRefundInput{
		ContractID:                contract.ID,
		RemainingGrossAmountMinor: 80_000_000,
		AdjustmentKey:             "refund-1",
	})
	require.NoError(t, err)
	require.Equal(t, uint64(77_600_000), out.RevisedNetAmountMinor)

	for _, row := range f.installments(t, contract.ID) {
		require.Equal(t, model.AdjustedMerchantSettlementInstallmentStatus, row.Status)
		require.Equal(t, uint64(38_800_000), row.AmountMinor)
	}

	// The first share is paid with its original key and adjusted amount.
	f.clock.Set(f.installments(t, contract.ID)[0].DueAt.Add(time.Hour))

	_, err = uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)

	first := f.installments(t, contract.ID)[0]
	f.client.succeed(t, first, f.clock.Now())
	f.clock.Set(f.clock.Now().Add(10 * time.Minute))

	result, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Succeeded)

	// A second, larger refund after partial payout cancels the unpaid share
	// and records the overpayment; the paid share is untouched.
	out, err = uc.AdjustForRefund(f.ctx, AdjustForRefundInput{
		ContractID:                contract.ID,
		RemainingGrossAmountMinor: 30_000_000,
		AdjustmentKey:             "refund-2",
	})
	require.NoError(t, err)
	require.Equal(t, uint64(900_000), out.RevisedCommissionAmountMinor)
	require.Equal(t, uint64(29_100_000), out.RevisedNetAmountMinor)
	require.Equal(t, uint64(38_800_000), out.PaidAmountMinor)
	require.Equal(t, uint64(9_700_000), out.RecoverableAmountMinor)
	require.False(t, out.RecoverySubmitted)
	require.Empty(t, f.client.adjusts)
	restarted := f.useCase(t, "worker-after-restart", f.client)
	require.NoError(t, restarted.ProcessRecoveries(f.ctx))
	require.Len(t, f.client.adjusts, 1)

	rows := f.installments(t, contract.ID)
	require.Equal(t, model.SucceededMerchantSettlementInstallmentStatus, rows[0].Status)
	require.Equal(t, uint64(38_800_000), rows[0].AmountMinor)
	require.Equal(t, model.CanceledMerchantSettlementInstallmentStatus, rows[1].Status)

	plan := f.plan(t, contract.ID)
	require.Equal(t, uint64(9_700_000), plan.RecoverableAmountMinor)
	require.Equal(t, model.CompletedMerchantSettlementPlanStatus, plan.Status)
}

func TestPostgreSQLSettlement_CancelThenLateSuccessIsRecoverable(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	uc := f.useCase(t, "worker-a", f.client)

	contract := f.contract(t)
	f.activate(t, uc, contract)

	f.clock.Set(f.installments(t, contract.ID)[0].DueAt.Add(time.Hour))

	result, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Sent)

	f.exec(t, `UPDATE contracts SET status='canceling',cancellation_idempotency_key=$2,cancellation_reason='customer_requested',cancellation_request_fingerprint=$3,cancellation_requested_at=now(),cancellation_financial_core_idempotency_key=$4,cancellation_tenant_id=$5,cancellation_context_id=$6 WHERE id=$1`, contract.ID, uuid.NewString(), strings.Repeat("a", 64), uuid.NewString(), uuid.New(), uuid.New())

	var outcome CancelOutcome
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var cancelErr error
			outcome, cancelErr = uc.CancelForContractTx(ctx, tx, contract.ID)

			return cancelErr
		})
	}))
	require.False(t, outcome.Blocked)

	rows := f.installments(t, contract.ID)
	require.Equal(t, model.SentMerchantSettlementInstallmentStatus, rows[0].Status, "in-flight payout is left alone")
	require.Equal(t, model.CanceledMerchantSettlementInstallmentStatus, rows[1].Status)
	require.Equal(t, model.CanceledMerchantSettlementPlanStatus, f.plan(t, contract.ID).Status)

	f.client.succeed(t, rows[0], f.clock.Now())
	f.clock.Set(f.clock.Now().Add(10 * time.Minute))

	result, err = uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Succeeded)

	plan := f.plan(t, contract.ID)
	require.Equal(t, model.CanceledMerchantSettlementPlanStatus, plan.Status)
	require.Equal(t, rows[0].AmountMinor, plan.RecoverableAmountMinor)
	require.Contains(t, string(plan.Metadata), "late_success_after_cancel")
}

func TestPostgreSQLSettlement_AuthoritativeFailureIsTerminalAndNeverReclaimed(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "worker-a", f.client)

	contract := f.contract(t)
	f.activate(t, uc, contract)

	due := f.installments(t, contract.ID)[0].DueAt
	f.clock.Set(due.Add(time.Hour))

	_, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)

	row := f.installments(t, contract.ID)[0]
	f.client.mu.Lock()
	net, err := model.AmountMinorInt64(row.AmountMinor)
	require.NoError(t, err)
	f.client.statuses[row.IdempotencyKey] = exactStatus(row, extmerchantsettlement.StatusFailed, f.clock.Now(), net)
	f.client.mu.Unlock()
	f.clock.Set(f.clock.Now().Add(time.Hour))

	result, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Failed)

	failed := f.installments(t, contract.ID)[0]
	require.Equal(t, model.FailedMerchantSettlementInstallmentStatus, failed.Status)
	require.Nil(t, failed.SucceededAt)

	f.clock.Set(due.AddDate(0, 1, 0))

	result, err = uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Zero(t, result.Claimed, "a failed payout needs an explicit, FC-coordinated retry")
	require.Len(t, f.client.executeKeys(), 1)
}

func TestPostgreSQLCommissionQuote_ConcurrentPinFirstWins(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	contract := f.contract(t)

	quote := func(rate int) model.MerchantCommissionQuote {
		amount, err := model.ApplyBPS(testGrossAmountMinor, model.RateBPS(rate))
		require.NoError(t, err)

		commissionRef := policy.Ref{ID: "merchant-commission", Version: fmt.Sprintf("v%d", rate)}
		settlementRef := policy.Ref{ID: "merchant-settlement", Version: "v1"}
		evidence, err := policymanagementuc.MarshalSelectionEvidence(
			settlementFixtureEvidence("merchant_commission", commissionRef),
			settlementFixtureEvidence("merchant_settlement", settlementRef),
		)
		require.NoError(t, err)

		return model.MerchantCommissionQuote{
			SelectionEvidence:        evidence,
			RelativeSchedule:         []model.AgreementSettlementTerm{{MonthOffset: 1, DayOfMonth: 5, ShareBPS: 10000}},
			ContractID:               contract.ID,
			MerchantProfileID:        contract.MerchantProfileID,
			PurchaseChannel:          model.POSPurchaseChannel,
			FinancingPlanCode:        "pay_in_4_upfront",
			GrossPurchaseAmountMinor: testGrossAmountMinor,
			CommissionRateBPS:        rate,
			CommissionAmountMinor:    amount,
			Currency:                 model.IRRCurrency,
			CommissionPolicyID:       "merchant-commission",
			CommissionPolicyVersion:  fmt.Sprintf("v%d", rate),
			SettlementPolicyID:       "merchant-settlement",
			SettlementPolicyVersion:  "v1",
			CreatedAt:                f.clock.Now().UTC(),
		}
	}

	firstPinned := make(chan struct{})
	releaseFirst := make(chan struct{})
	results := make(chan model.MerchantCommissionQuote, 2)
	errs := make(chan error, 2)

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()

		errs <- f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				commissionQ := merchantcommissionrp.New().Tx(tx)
				pinned, err := commissionQ.PinQuote(ctx, quote(300))
				if err != nil {
					return err
				}

				close(firstPinned)
				<-releaseFirst
				results <- pinned

				return nil
			})
		})
	}()

	go func() {
		defer wg.Done()
		<-firstPinned

		// The second pin blocks on the unique key until the first commits.
		time.AfterFunc(200*time.Millisecond, func() { close(releaseFirst) })

		errs <- f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				commissionQ := merchantcommissionrp.New().Tx(tx)
				pinned, err := commissionQ.PinQuote(ctx, quote(500))
				if err != nil {
					return err
				}

				results <- pinned

				return nil
			})
		})
	}()

	wg.Wait()
	close(errs)
	close(results)

	for err := range errs {
		require.NoError(t, err)
	}

	for pinned := range results {
		require.Equal(t, 300, pinned.CommissionRateBPS, "the first pin wins for every caller")
		require.Equal(t, uint64(3_000_000), pinned.CommissionAmountMinor)
	}

	var count int
	require.NoError(t, f.pool.Pool.QueryRow(
		f.ctx,
		`SELECT count(*) FROM merchant_commission_quotes WHERE contract_id = $1`,
		contract.ID,
	).Scan(&count))
	require.Equal(t, 1, count)
}

func TestPostgreSQLCommissionQuote_FreezeRollsBackWithOrigination(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "origination", f.client)
	contract := f.contract(t)

	rollback := errors.New("abort origination after freezing terms")
	err := f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			if freezeErr := uc.FreezeOriginationTx(ctx, tx, contract); freezeErr != nil {
				return freezeErr
			}

			return rollback
		})
	})
	require.ErrorIs(t, err, rollback)

	var count int
	require.NoError(t, f.pool.Pool.QueryRow(
		f.ctx,
		`SELECT count(*) FROM merchant_commission_quotes WHERE contract_id = $1`,
		contract.ID,
	).Scan(&count))
	require.Zero(t, count, "origination rollback must remove the frozen selection")
}

func TestPostgreSQLCommissionQuote_PolicyChangeBetweenRetriesKeepsPinnedActivation(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "worker-a", f.client)
	contract := f.contract(t)

	require.NoError(t, f.freeze(uc, contract))
	first, err := uc.QuoteActivation(f.ctx, contract)
	require.NoError(t, err)
	require.Equal(t, uint64(3_000_000), first.MerchantTransactionFeeAmountMinor())

	f.policies.publish(
		"v2",
		`{"default_rate_bps":500,"channel_rates":{},"currency":"IRR"}`,
		settlementTwoMonths,
	)

	f.activate(t, uc, contract)

	var commission model.MerchantCommission
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		commissionQ := merchantcommissionrp.New().Conn(conn)

		commission, err = commissionQ.GetByContractID(ctx, contract.ID)

		return err
	}))
	require.Equal(t, uint64(3_000_000), commission.CommissionAmountMinor)
	require.Equal(t, "v1", commission.PolicyVersion)
	require.Equal(t, "pay_in_4_upfront", commission.FinancingPlanCode)

	plan := f.plan(t, contract.ID)
	require.Equal(t, uint64(97_000_000), plan.NetSettlementAmountMinor)
	require.Equal(t, "v1", plan.PolicyVersion)
	require.Len(t, f.installments(t, contract.ID), 1)
}

func TestPostgreSQLCommissionQuote_SignedHistoricalTermsAndTechnicalFailure(t *testing.T) {
	f := newPGSettlementFixture(t, settlementAzarFifth)
	uc := f.useCase(t, "worker-a", f.client)
	contract := f.contract(t)

	// A store failure must not pin different financial terms even when the
	// originally signed rules are still available.
	policyStoreErr := errors.New("settlement policy store temporarily unavailable")
	f.policies.settlementFailure = cerr.ServiceUnavailable(policyStoreErr)

	err := f.freeze(uc, contract)
	require.ErrorIs(t, err, policyStoreErr)
	require.Empty(t, f.policies.historicalCommissionLoaded)

	var pinCount int
	require.NoError(t, f.pool.Pool.QueryRow(
		f.ctx,
		`SELECT count(*) FROM merchant_commission_quotes WHERE contract_id = $1`,
		contract.ID,
	).Scan(&pinCount))
	require.Zero(t, pinCount)

	// Old obligations continue even after the signed and previously governing
	// agreement expires and both current assignments are withdrawn.
	f.policies.settlementFailure = nil
	require.NoError(t, f.freeze(uc, contract))
	f.exec(t, `UPDATE agreements SET status = 'expired' WHERE id = $1`, contract.AgreementID)
	f.policies.withdrawn = true

	quote, err := uc.QuoteActivation(f.ctx, contract)
	require.NoError(t, err)
	require.Equal(t, uint64(3_000_000), quote.MerchantTransactionFeeAmountMinor())
	require.Equal(t, "v1", quote.CommissionPolicy.Version)
	require.Equal(t, "v1", quote.SettlementPolicy.Version)

	f.activate(t, uc, contract)
	require.Equal(t, uint64(97_000_000), f.plan(t, contract.ID).NetSettlementAmountMinor)
	require.Len(t, f.installments(t, contract.ID), 1)
}

func TestPostgreSQLSettlement_RefundCannotReallocateFailedShare(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	uc := f.useCase(t, "worker-a", f.client)
	contract := f.contract(t)
	f.activate(t, uc, contract)
	before := f.installments(t, contract.ID)
	require.Len(t, before, 2)
	f.clock.Set(before[0].DueAt.Add(time.Hour))
	_, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	row := f.installments(t, contract.ID)[0]
	net, err := model.AmountMinorInt64(row.AmountMinor)
	require.NoError(t, err)
	f.client.mu.Lock()
	f.client.statuses[row.IdempotencyKey] = exactStatus(row, extmerchantsettlement.StatusFailed, f.clock.Now(), net)
	f.client.mu.Unlock()
	f.clock.Set(f.clock.Now().Add(time.Hour))
	result, err := uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Failed)
	// The original 50% allocation is consumed even after FC failure. A
	// refund cannot increase the other, genuinely unallocated 50% share.
	out, err := uc.AdjustForRefund(f.ctx, AdjustForRefundInput{ContractID: contract.ID, RemainingGrossAmountMinor: 80_000_000, AdjustmentKey: "refund-after-failed-allocation"})
	require.NoError(t, err)
	require.Equal(t, uint64(77_600_000), out.RevisedNetAmountMinor)
	after := f.installments(t, contract.ID)
	require.Equal(t, model.FailedMerchantSettlementInstallmentStatus, after[0].Status)
	require.Equal(t, before[0].AmountMinor, after[0].AmountMinor)
	require.Equal(t, before[1].AmountMinor, after[1].AmountMinor)
	var residual uint64
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT manual_payable_amount_minor FROM merchant_settlement_adjustments WHERE command_key=$1", "refund-after-failed-allocation").Scan(&residual))
	require.Equal(t, uint64(29_100_000), residual)
	f.clock.Set(after[1].DueAt.Add(time.Hour))
	result, err = uc.processLegacyFixtureDue(f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Sent)
	require.Len(t, f.client.executes, 2)
	require.Equal(t, int64(before[1].AmountMinor), f.client.executes[1].NetAmountMinor)
}

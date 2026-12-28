//go:build integration && development

package collectionsuc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/invariants"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/inboxrp"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"

	fc "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/businesspartnerobligationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/outboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptpayerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/installmentrepaymentuc"
)

func TestPostgreSQLRepayment_AggregateSettlesAllComponents(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	for _, c := range []struct {
		kind   string
		amount int
		effect string
	}{
		{"bnpl_fee", 20, "debit"}, {"late_fee", 15, "debit"}, {"tax", 5, "debit"}, {"discount", 7, "credit"}, {"waiver", 3, "credit"},
	} {
		id := uuid.New()
		f.exec(t, `INSERT INTO installment_charges(id,installment_id,charge_type,charge_status,amount_minor,currency,payer_type,recipient_type,policy_id,policy_version,assessed_at,metadata) VALUES($1,$2,$3,'applied',$4,'IRR','customer','platform','test','v1',$5,'{}')`, id, installment, c.kind, c.amount, f.now)

	}
	result, input := f.settlement(t, customer, installment, f.now.Add(-time.Minute), 130)
	got, e := result.Process(f.ctx, input)
	require.NoError(t, e)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultPaymentApplied, got.Result)
	require.Equal(t, 5, f.scalar(t, `SELECT count(*) FROM installment_charges WHERE installment_id=$1 AND charge_status IN ('paid','waived')`, installment))
	require.Equal(t, 130, f.scalar(t, `SELECT paid_amount_minor FROM installments WHERE id=$1`, installment))
	require.Equal(t, 100, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
	input.EventID = uuid.NewString()
	_, e = result.Process(f.ctx, input)
	require.NoError(t, e)
	require.Equal(t, 100, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
	require.Equal(t, 5, f.scalar(t, `SELECT count(*) FROM payment_attempt_items i JOIN payment_attempts p ON p.id=i.payment_attempt_id WHERE p.installment_id=$1 AND i.item_type='charge'`, installment))
}

func TestPostgreSQLRepayment_RejectsSecondPaymentAfterPaid(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	f.settleFixture(t, installment, f.now.Add(-time.Hour))

	var contract model.ContractID
	var externalSubjectID model.ExternalSubjectID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT contract_id FROM installments WHERE id=$1`, installment).Scan(&contract))
	f.pinMerchantRecognition(t, contract, "12f08852-12b0-58d8-ac98-cc4de3678ac8")
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT external_subject_id FROM customer_profiles WHERE id=$1`, customer).Scan(&externalSubjectID))
	client := mock.NewCheckoutPaymentClient(t) // A paid installment must not reach FC.
	uc, e := installmentrepaymentuc.New(
		f.pool,
		customerprofilerp.New(),
		merchantprofilerp.New(),
		contractrp.New(),
		installmentrp.New(),
		installmentchargerp.New(),
		paymentattemptrp.New(),
		outboxrp.New(),
		businesspartnerobligationrp.New(),
		paymentattemptpayerrp.New(),
		client,
		f.clk,
		lognoop.New(),
		"bnpl.audit.events.v1",
		uuidgen.New(),
		"https://pay.example.com/return",
		newInstallmentRepaymentObserver(),
	)
	require.NoError(t, e)
	input := installmentrepaymentuc.CreatePaymentAttemptInput{TenantID: model.TenantID(uuid.New()), ContextID: model.ContextID(uuid.New()), ContractID: contract, InstallmentID: model.InstallmentID(installment), ExternalSubjectID: externalSubjectID, IdempotencyKey: uuid.NewString(), Channel: model.GatewayPaymentChannel}
	ctx := trace.WithTraceID(trace.WithCorrelationID(f.ctx, uuid.NewString()), uuid.NewString())
	_, e = uc.CreatePaymentAttempt(ctx, input)
	require.Error(t, e)
	var appErr *cerr.Error
	require.ErrorAs(t, e, &appErr)
	require.True(t, cerr.IsCode(e, cerr.CodeConflict))
	require.Equal(t, cerr.MessageKey("error.installment_status_does_not_allow_payment"), appErr.MessageKey)
	require.Empty(t, client.Calls, "a paid installment must not invoke the FC client")
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM payment_attempts WHERE installment_id=$1`, installment))
}

// pinMerchantRecognition attaches synthetic Financial Core evidence only
// after a coherent frozen quote has been committed by the test fixture.
func (f *collectionsFixture) pinMerchantRecognition(t *testing.T, contract model.ContractID, entitlement string) {
	t.Helper()

	f.exec(t, `
        INSERT INTO merchant_commission_quotes (
            contract_id, merchant_profile_id, purchase_channel, financing_plan_code,
            gross_purchase_amount_minor, commission_rate_bps, commission_amount_minor, used_default_rate,
            currency, commission_policy_id, commission_policy_version, settlement_policy_id, settlement_policy_version,
            relative_schedule, selection_evidence
        )
        SELECT id, merchant_profile_id, purchase_channel, financing_plan_code,
            requested_amount_minor, 0, 0, false, currency, 'fixture-commission', 'v1', 'fixture-settlement', 'v1',
            '[{"month_offset":1,"day_of_month":10,"share_bps":10000}]',
            jsonb_build_array(
                jsonb_build_object('family','merchant_commission','selection_timestamp',created_at,'denied',false,'selected',
                    jsonb_build_array(jsonb_build_object('assignment_id','collections-fixture-commission',
                        'policy_id','fixture-commission','policy_configuration_version','v1'))),
                jsonb_build_object('family','merchant_settlement','selection_timestamp',created_at,'denied',false,'selected',
                    jsonb_build_array(jsonb_build_object('assignment_id','collections-fixture-settlement',
                        'policy_id','fixture-settlement','policy_configuration_version','v1')))
            )
        FROM contracts WHERE id=$1`, contract)
	f.exec(
		t,
		`UPDATE contracts SET financial_merchant_entitlement_id=$2 WHERE id=$1`,
		contract,
		entitlement,
	)
}

// Only the external monetary port is faked; assert the generic FC contract
// receives the aggregate, with no BNPL fee-specific operation.
type aggregateCheckoutClient struct {
	fc.Client
	t      *testing.T
	now    time.Time
	amount int64
}

func (c aggregateCheckoutClient) PrepareCollectionObligation(ctx context.Context, in fc.PrepareCollectionObligationInput) (fc.PrepareCollectionObligationResult, error) {
	want := c.amount
	if want == 0 {
		want = 20
	}
	require.EqualValues(c.t, want, in.AmountMinor)
	require.Equal(c.t, "IRR", in.Currency)
	return fc.PrepareCollectionObligationResult{
		CollectionObligationID: "collection-aggregate",
		OutstandingAmountMinor: want,
		Currency:               "IRR",
		PaymentRecipientType:   fc.PartyPlatform,
		PaymentRecipientID:     "",
	}, nil
}
func (c aggregateCheckoutClient) CreateCheckoutPayment(ctx context.Context, in fc.CreateCheckoutPaymentInput) (fc.CreateCheckoutPaymentResult, error) {
	want := c.amount
	if want == 0 {
		want = 20
	}
	require.EqualValues(c.t, want, in.AmountMinor)
	require.Equal(c.t, "collection-aggregate", in.CollectionObligationID)
	return fc.CreateCheckoutPaymentResult{InvoiceID: "invoice-1", PaymentIntentID: "intent-1", PaymentAttemptID: "provider-attempt-1", PaymentSessionID: "session-1", Status: fc.RequiresActionPaymentStatus, AmountMinor: want, Currency: "IRR", PaymentLink: "https://pay.example.com/20", ExpiresAt: c.now.Add(15 * time.Minute)}, nil
}

func TestPostgreSQLRepayment_FullCommandSettlementCompletionAndRecovery(t *testing.T) {
	for _, restricted := range []bool{false, true} {
		t.Run(fmt.Sprintf("restricted_runtime_%t", restricted), func(t *testing.T) { testFullCommandSettlement(t, restricted) })
	}
}
func testFullCommandSettlement(t *testing.T, restricted bool) {
	t.Helper()
	f := newCollectionsFixture(t)
	customer, first := f.seed(t)
	f.settleFixture(t, first, f.now.Add(-24*time.Hour))
	var target uuid.UUID
	var contract model.ContractID
	var externalSubjectID model.ExternalSubjectID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT id,contract_id FROM installments WHERE customer_id=$1 AND id<>$2`, customer, first).Scan(&target, &contract))
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT external_subject_id FROM customer_profiles WHERE id=$1`, customer).Scan(&externalSubjectID))
	f.exec(t, `UPDATE installments SET due_at=$2,grace_period_days=0 WHERE id=$1`, target, f.now.Add(-48*time.Hour))
	f.exec(t, `UPDATE contracts SET requested_amount_minor=200,approved_financed_amount_minor=200,remaining_principal_amount_minor=100 WHERE id=$1`, contract)
	f.pinMerchantRecognition(t, contract, "4f9ff7b3-19b1-5c53-a010-65d7eafbca2b")
	f.exec(t, `UPDATE credit_accounts SET limit_amount_minor=1000,exposure_amount_minor=100 WHERE customer_id=$1`, customer)
	f.exec(t, `INSERT INTO installment_charges(installment_id,charge_type,charge_status,amount_minor,currency,payer_type,recipient_type,policy_id,policy_version,assessed_at,metadata) VALUES($1,'late_fee','applied',20,'IRR','customer','platform','test','v1',$2,'{}'),($1,'discount','applied',10,'IRR','customer','platform','test','v1',$2,'{}')`, target, f.now)
	individualDeny := f.denyAllocationForInstallment(t, target)
	foreignCustomer, _ := f.seed(t)
	var foreignSubject model.ExternalSubjectID
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT external_subject_id FROM customer_profiles WHERE id=$1`, foreignCustomer).Scan(&foreignSubject))
	if restricted {
		useRestrictedRuntime(t, f)
	}

	individualDeny(t)
	command, e := installmentrepaymentuc.New(
		f.pool,
		customerprofilerp.New(),
		merchantprofilerp.New(),
		contractrp.New(),
		installmentrp.New(),
		installmentchargerp.New(),
		paymentattemptrp.New(),
		outboxrp.New(),
		businesspartnerobligationrp.New(),
		paymentattemptpayerrp.New(),
		aggregateCheckoutClient{t: t, now: f.now, amount: 110},
		f.clk,
		lognoop.New(),
		"bnpl.audit.events.v1",
		uuidgen.New(),
		"https://pay.example.com/return",
		newInstallmentRepaymentObserver(),
	)
	require.NoError(t, e)
	ctx := trace.WithTraceID(trace.WithCorrelationID(f.ctx, uuid.NewString()), uuid.NewString())
	request := installmentrepaymentuc.CreatePaymentAttemptInput{TenantID: model.TenantID(uuid.New()), ContextID: model.ContextID(uuid.New()), ContractID: contract, InstallmentID: model.InstallmentID(target), ExternalSubjectID: externalSubjectID, IdempotencyKey: uuid.NewString(), Channel: model.GatewayPaymentChannel}
	unownedRequest := request
	unownedRequest.ExternalSubjectID = foreignSubject
	_, e = command.CreatePaymentAttempt(ctx, unownedRequest)
	require.True(t, cerr.IsCode(e, cerr.CodeForbidden), "unrelated customer cannot start repayment: %v", e)
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM payment_attempts WHERE installment_id=$1`, target))

	attempt, e := command.CreatePaymentAttempt(ctx, request)
	require.NoError(t, e)
	require.EqualValues(t, 110, attempt.PaymentAttempt.AmountMinor)
	replay, e := command.CreatePaymentAttempt(ctx, request)
	require.NoError(t, e)
	require.Equal(t, attempt.PaymentAttempt.ID, replay.PaymentAttempt.ID)
	_, e = command.CreatePaymentAttempt(ctx, unownedRequest)
	require.True(t, cerr.IsCode(e, cerr.CodeForbidden), "unrelated customer cannot replay repayment: %v", e)
	_, e = f.uc.AssessCustomer(f.ctx, customer)
	require.NoError(t, e)
	intent := *attempt.PaymentAttempt.FinancialPaymentIntentID
	client := authoritativePaymentClient{status: fc.GetPaymentStatusResult{PaymentIntentID: intent, Status: fc.SucceededPaymentStatus, AmountMinor: 110, Currency: "IRR", CompletedAt: f.now.Add(-time.Minute)}}
	result, e := financialcorepaymentresultuc.New(f.pool, &contractuc.UseCase{}, &checkoutsessionuc.UseCase{}, client, inboxrp.New(), outboxrp.New(), paymentattemptrp.New(), contractrp.New(), installmentrp.New(), installmentchargerp.New(), creditaccountrp.New(), uuidgen.New(), sha256fingerprint.New(), "fc.payment.applications", "bnpl.audit.events.v1", f.clk, 0, metricsnoop.New(), mustPaymentResultObserver(t))
	require.NoError(t, e)
	result.WithCollectionsCoordination(customerprofilerp.New(), func(ctx context.Context, id model.CustomerID) error { _, e := f.uc.AssessCustomer(ctx, id); return e })
	event := financialcorepaymentresultuc.ProcessInput{EventID: uuid.NewString(), EventType: "financial_core.payment_result.v1", EventVersion: "1", SourceService: "financial-core", RawPayload: json.RawMessage(`{"settled":true}`), PaymentPurpose: model.InstallmentRepaymentFinancialCorePaymentPurpose, ContractID: contract, InstallmentID: model.InstallmentID(target), PaymentIntentID: intent, PaymentStatus: model.SucceededFinancialPaymentResultStatus, EventOccurredAt: f.now}
	var wg sync.WaitGroup
	failures := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := result.Process(f.ctx, event); failures <- e }()
	}
	wg.Wait()
	close(failures)
	for e := range failures {
		require.NoError(t, e)
	}
	require.Zero(t, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM credit_transactions WHERE reference_id=$1 AND type='exposure_decreased'`, target))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM contracts WHERE id=$1 AND status='completed' AND remaining_principal_amount_minor=0`, contract))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM default_episodes WHERE customer_id=$1 AND status='recovered'`, customer))
	require.Equal(t, 2, f.scalar(t, `SELECT count(*) FROM installment_charges WHERE installment_id=$1 AND charge_status IN ('paid','waived')`, target))
	individualDeny(t)
	replay, e = command.CreatePaymentAttempt(ctx, request)
	require.NoError(t, e)
	require.Equal(t, attempt.PaymentAttempt.ID, replay.PaymentAttempt.ID)
	request.IdempotencyKey = uuid.NewString()
	_, e = command.CreatePaymentAttempt(ctx, request)
	require.Error(t, e)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM payment_attempts WHERE installment_id=$1`, target))
}

func TestPostgreSQLRepayment_RollbackAfterFinancialApplicationThenRetry(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	f.exec(t, `INSERT INTO installment_charges(installment_id,charge_type,charge_status,amount_minor,currency,payer_type,recipient_type,policy_id,policy_version,assessed_at,metadata) VALUES($1,'late_fee','applied',20,'IRR','customer','platform','test','v1',$2,'{}')`, installment, f.now)
	normal, input := f.settlement(t, customer, installment, f.now.Add(-time.Minute), 120)
	client := authoritativePaymentClient{status: fc.GetPaymentStatusResult{PaymentIntentID: input.PaymentIntentID, Status: fc.SucceededPaymentStatus, AmountMinor: 120, Currency: "IRR", CompletedAt: f.now.Add(-time.Minute)}}
	broken, e := financialcorepaymentresultuc.New(f.pool, &contractuc.UseCase{}, &checkoutsessionuc.UseCase{}, client, inboxrp.New(), rejectingOutbox{outboxrp.New()}, paymentattemptrp.New(), contractrp.New(), installmentrp.New(), installmentchargerp.New(), creditaccountrp.New(), uuidgen.New(), sha256fingerprint.New(), "fc.payment.applications", "bnpl.audit.events.v1", f.clk, 0, metricsnoop.New(), mustPaymentResultObserver(t))
	require.NoError(t, e)
	broken.WithCollectionsCoordination(customerprofilerp.New(), nil)
	_, e = broken.Process(f.ctx, input)
	require.Error(t, e)
	require.Zero(t, f.scalar(t, `SELECT count(*) FROM installments WHERE id=$1 AND status='paid'`, installment))
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM installment_charges WHERE installment_id=$1 AND charge_status='applied'`, installment))
	require.Equal(t, 200, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
	_, e = normal.Process(f.ctx, input)
	require.NoError(t, e)
	require.Equal(t, 1, f.scalar(t, `SELECT count(*) FROM installments WHERE id=$1 AND status='paid'`, installment))
	require.Equal(t, 100, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
}

func TestPostgreSQLRepayment_ChargeMutationOverlapsActualResult(t *testing.T) {
	f := newCollectionsFixture(t)
	customer, installment := f.seed(t)
	result, input := f.settlement(t, customer, installment, f.now.Add(-time.Minute), 100)
	gate, e := f.pool.Pool.Begin(f.ctx)
	require.NoError(t, e)
	defer gate.Rollback(f.ctx)
	_, e = gate.Exec(f.ctx, `SELECT id FROM customer_profiles WHERE id=$1 FOR UPDATE`, customer)
	require.NoError(t, e)
	done := make(chan error, 1)
	go func() { _, e := result.Process(f.ctx, input); done <- e }()
	require.Eventually(t, func() bool {
		var count int
		e := f.pool.Pool.QueryRow(f.ctx, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type='Lock' AND query LIKE '%customer_profiles%'`).Scan(&count)
		return e == nil && count > 0
	}, time.Second, 5*time.Millisecond)
	_, e = f.pool.Pool.Exec(f.ctx, `INSERT INTO installment_charges(installment_id,charge_type,charge_status,amount_minor,currency,payer_type,recipient_type,policy_id,policy_version,assessed_at,metadata) VALUES($1,'late_fee','applied',1,'IRR','customer','platform','test','v1',now(),'{}')`, installment)
	require.Error(t, e)
	require.NoError(t, gate.Commit(f.ctx))
	require.NoError(t, <-done)
	require.Equal(t, 100, f.scalar(t, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, customer))
}

// denyAllocationForInstallment changes only the exact borrower's exact product
// after origination. The returned assertion uses the real allocation store to
// verify that the latest individual revision remains Deny before and after money moves.
func (f *collectionsFixture) denyAllocationForInstallment(t *testing.T, installment uuid.UUID) func(*testing.T) {
	t.Helper()

	var owner model.CreditOwnerID
	var nationalCode string
	var kind model.CreditKind
	var currency model.Currency
	require.NoError(t, f.pool.QueryRow(f.ctx, `
SELECT o.id, o.national_code, c.credit_kind, c.currency
FROM installments i
JOIN contracts c ON c.id = i.contract_id
JOIN customer_profiles p ON p.id = c.customer_id
JOIN credit_owners o ON o.id = p.credit_owner_id
WHERE i.id = $1`, installment).Scan(&owner, &nationalCode, &kind, &currency))

	store := creditallocationrp.New()
	scope := model.IndividualCreditAllocationScope
	var deny model.CreditAllocationRule
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := store.Tx(tx)
			if err := q.LockConfiguration(ctx, true); err != nil {
				return err
			}

			const actor = "collections-deny-fixture"

			entry, err := q.InsertEligibility(ctx, model.CreditEligibilityEntry{
				NationalCode: nationalCode, CreatedAt: f.now, CreatedBy: actor,
			})
			if err != nil {
				return err
			}

			if err := q.BindEligibility(ctx, entry.ID, owner); err != nil {
				return err
			}

			rule := model.CreditAllocationRule{
				Scope: scope, EligibilityID: &entry.ID, CreditKind: kind, Currency: currency,
				Strategy: model.FixedLimitCreditAllocationStrategy, FixedAmountMinor: 1000, Version: 1,
				CreatedAt: f.now.Add(-time.Hour), CreatedBy: actor,
			}
			if _, err := q.PutRule(ctx, rule); err != nil {
				return err
			}

			rule.Strategy, rule.FixedAmountMinor, rule.Version, rule.CreatedAt = model.DenyCreditAllocationStrategy, 0, 2, f.now
			deny, err = q.PutRule(ctx, rule)

			return err
		})
	}))

	return func(t *testing.T) {
		t.Helper()

		require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				q := store.Tx(tx)
				bound, err := q.GetEligibilityByNationalCode(ctx, nationalCode)
				if err != nil {
					return err
				}

				require.Equal(t, &owner, bound.CreditOwnerID)
				got, err := q.GetRule(
					ctx,
					scope,
					nil,
					&bound.ID,
					kind,
					currency,
				)
				if err != nil {
					return err
				}

				require.Equal(t, deny.ID, got.ID)
				require.Equal(t, int64(2), got.Version)
				require.Equal(t, model.DenyCreditAllocationStrategy, got.Strategy)

				return nil
			})
		}))
	}
}

// useRestrictedRuntime installs the reviewed allowlist only in this test's own
// schema, then reconnects as the actual bnpl login. Fixture preparation remains
// administrative; every command/result/Collections transaction uses this login.
func useRestrictedRuntime(t *testing.T, f *collectionsFixture) {
	t.Helper()
	dsn := os.Getenv("COLLECTIONS_RUNTIME_TEST_URL")
	require.NotEmpty(t, dsn, "provide the dedicated test cluster's bnpl credentials")
	var schema string
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT current_schema()").Scan(&schema))
	quote := pgx.Identifier{schema}.Sanitize()
	// Revocation history is now part of the canonical initial schema.
	_, e := f.pool.Exec(f.ctx, "GRANT USAGE ON SCHEMA "+quote+" TO bnpl")
	require.NoError(t, e)
	for _, p := range invariants.PrivilegeRegistry() {
		obj := pgx.Identifier{schema, p.Table}.Sanitize()
		ops := make([]string, len(p.Operations))
		for i, op := range p.Operations {
			ops[i] = string(op)
		}
		_, e = f.pool.Exec(f.ctx, "GRANT "+strings.Join(ops, ",")+" ON "+obj+" TO bnpl")
		require.NoError(t, e)
		if len(p.UpdateColumns) > 0 {
			columns := make([]string, len(p.UpdateColumns))
			for i, col := range p.UpdateColumns {
				columns[i] = pgx.Identifier{col}.Sanitize()
			}
			_, e = f.pool.Exec(f.ctx, "GRANT UPDATE("+strings.Join(columns, ",")+") ON "+obj+" TO bnpl")
			require.NoError(t, e)
		}
	}
	cfg, e := pgxpool.ParseConfig(dsn)
	require.NoError(t, e)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	runtime, e := postgres.NewPool(f.ctx, cfg)
	require.NoError(t, e)
	original := f.pool.Pool
	t.Cleanup(original.Close)
	f.pool.Pool = runtime.Pool
	var user string
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT session_user").Scan(&user))
	require.Equal(t, "bnpl", user)
}

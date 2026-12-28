//go:build development && integration

package contractuc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/businesspartnermembershiprp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/collectionscaserp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditownerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerrestrictionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/defaultepisoderp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/managedpolicyrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/outboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	"github.com/parstis/bnpl-backend/pkg/core/calendar/jalali"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	checkoutv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
	checkoutv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v3"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	collectionsv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v1"
	collectionsv2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v2"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/collectionsuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/contractfixture"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

type finalCommitmentFixture struct {
	*activationFixture
	account  uuid.UUID
	merchant model.MerchantProfileID
	subject  model.ExternalSubjectID
}

func newFinalCommitmentFixture(t *testing.T) *finalCommitmentFixture {
	t.Helper()

	f := newActivationFixture(t, true)
	result := &finalCommitmentFixture{activationFixture: f}
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `
SELECT c.credit_account_id,c.merchant_profile_id,p.external_subject_id
FROM contracts c JOIN customer_profiles p ON p.id=c.customer_id WHERE c.id=$1`, f.contract).
		Scan(&result.account, &result.merchant, &result.subject))

	// The pre-existing active contract is a future, unsettled obligation whose
	// recognized principal is already reflected in exposure. A 220-unit limit
	// leaves the same 120-unit availability used in the original fixture.
	f.exec(t, "UPDATE installments SET due_at=$2 WHERE id=$1", f.installment, time.Now().UTC().AddDate(0, 3, 0))
	f.exec(t, "UPDATE credit_accounts SET limit_amount_minor=220,exposure_amount_minor=100 WHERE id=$1", result.account)

	return result
}

func (f *finalCommitmentFixture) checkout(t *testing.T, clk adapterclock.Fixed) (*UseCase, *mock.CheckoutPaymentClient) {
	t.Helper()

	// Same production constructors and repositories as bootstrap/usecase.go.
	// Only unrelated merchant admission/settlement are isolated below; the
	// owner fence, membership checks, collections policy and repository
	// transactions are all production implementations.
	registry, err := managedpolicyfixture.Registry()
	require.NoError(t, err)
	runtime, err := policymanagementuc.NewRuntime(
		managedpolicyrp.New(),
		registry,
		clk,
		checkoutdecisionallocationrp.New(),
		financingplanrp.New(),
	)
	require.NoError(t, err)
	policies, err := collections.NewRegistry(
		collectionsv3.New(clk.BusinessLocation()),
		collectionsv1.New(),
		collectionsv2.New(clk.BusinessLocation()),
	)
	require.NoError(t, err)
	collectionsUC, err := collectionsuc.New(
		f.pool,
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
		"audit-events",
		100,
		policies,
		creditaccountrp.NewSharedCredit(),
		runtime,
	)
	require.NoError(t, err)
	guarantees, err := agreementuc.NewGuaranteeValidator(
		f.pool,
		agreementrp.New(),
		creditaccountrp.NewGuaranteeRepo(),
		clk,
	)
	require.NoError(t, err)
	owners := creditownerrp.New()
	capacity, err := agreementuc.NewOwnerCapacityChecker(owners, businesspartnermembershiprp.New(), guarantees)
	require.NoError(t, err)
	gate, err := purchasegate.New(owners)
	require.NoError(t, err)
	guard, err := purchasegate.NewGuard(
		gate,
		collectionsUC,
		owners,
		customerprofilerp.New(),
		capacity,
	)
	require.NoError(t, err)

	fc := mock.NewCheckoutPaymentClient(t)
	return &UseCase{
		pool: f.pool, customerProfile: customerprofilerp.New(),
		decision: decisionrp.New(), checkoutDecisionAllocation: checkoutdecisionallocationrp.New(),
		contract: contractrp.New(), creditAccount: creditaccountrp.New(),
		checkoutPolicies: mustTestCheckoutRegistry(t), managedRuntime: runtime,
		installment: installmentrp.New(), installmentCharge: installmentchargerp.New(),
		paymentAttempt: paymentattemptrp.New(), checkoutPaymentClient: fc, outbox: outboxrp.New(),
		clock: clk, observer: newTestObserver(t), auditDestination: "audit-events",
		paymentReturnURL: "https://bnpl.example/checkout-return",
		idGenerator:      testIDGenerator{value: uuid.NewString()}, jurisdictions: mustTestOriginationJurisdictions(t),
		newCreditUsageGuard: guard,
		merchantAdmission: contractfixture.Admission{
			Outlet: func(context.Context, repo.Conn, model.CheckoutDecisionAllocation) (model.MerchantOutlet, error) {
				return model.MerchantOutlet{}, nil
			},
			Fresh: func(context.Context, model.MerchantOutlet, model.PurchaseChannel) (extmerchant.AdmissionEvidence, error) {
				return extmerchant.AdmissionEvidence{}, nil
			},
			Check: func(context.Context, repo.Tx, model.CheckoutDecisionAllocation, extmerchant.AdmissionEvidence) (model.MerchantProfile, error) {
				return model.MerchantProfile{ID: f.merchant, Jurisdiction: model.IRJurisdiction}, nil
			},
		},
		merchantSettlement: contractfixture.Settlement{},
	}, fc
}

func (f *finalCommitmentFixture) offer(t *testing.T, kind model.CreditKind, now time.Time) CreateContractInput {
	t.Helper()

	return f.offerFor(t, f.customer, f.subject, kind, now)
}

func (f *finalCommitmentFixture) offerFor(
	t *testing.T,
	customer uuid.UUID,
	subject model.ExternalSubjectID,
	kind model.CreditKind,
	now time.Time,
) CreateContractInput {
	t.Helper()

	ref := checkoutv1.New().Ref()
	planID, versionID := financingplanfixture.PayIn4UpfrontPlanID, financingplanfixture.PayIn4UpfrontVersionID
	plan, requiresPayment, count := "pay_in_4_upfront", true, 4
	if kind == model.PayNextMonthCreditKind {
		ref = checkoutv3.New().Ref()
		planID, versionID = financingplanfixture.PayNextMonthPlanID, financingplanfixture.PayNextMonthVersionID
		plan, requiresPayment, count = "pay_next_month", false, 1
	}

	decisionID := model.DecisionID(uuid.New())
	key := uuid.NewString()
	f.exec(t, `
INSERT INTO decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,
 decided_at,expires_at,idempotency_key,idempotency_fingerprint)
VALUES($1,'contract_approval','checkout_key',$2,'approved',ARRAY['CHECKOUT_APPROVED'],$3,$4,'IR','system',$5,$6,$7,$8)`,
		decisionID, model.CheckoutKeyTargetID(key), ref.ID, ref.Version, now, now.Add(time.Hour), key, "sha256:"+strings.Repeat("1", 64))
	f.exec(t, `
INSERT INTO checkout_decision_allocations(decision_id,checkout_key,customer_id,merchant_profile_id,purchase_channel,purchase_source_id,
 requested_amount_minor,approved_financed_amount_minor,upfront_amount_minor,available_credit_minor,currency,installment_count,credit_kind,
 financing_plan_id,financing_plan_version_id,financing_plan_code,initial_payment_required,agreement_id,agreement_template_id,
 agreement_template_version,business_rule_id,business_rule_version,expires_at)
SELECT $2,$3,$12,merchant_profile_id,'online',$4,100,100,0,120,'IRR',$5,$6,$7,$8,$9,$10,agreement_id,
 agreement_template_id,agreement_template_version,'checkout_full_financing_only','v1',$11 FROM contracts WHERE id=$1`,
		f.contract, decisionID, key, uuid.New(), count, kind, planID, versionID, plan, requiresPayment, now.Add(time.Hour), customer)

	for sequence := 1; sequence <= count; sequence++ {
		f.exec(t, `
INSERT INTO installments(id,decision_id,customer_id,merchant_profile_id,installment_order,currency,principal_amount_minor,
 total_amount_minor,due_at,grace_period_days,collections_policy_id,collections_policy_version,collections_default_after_days,status)
VALUES($1,$2,$3,$4,$5,'IRR',$6,$6,$7,2,'collections_default','v3',90,'offered')`,
			uuid.New(), decisionID, customer, f.merchant, sequence, 100/count, now.AddDate(0, sequence, 0))
	}

	return CreateContractInput{DecisionID: decisionID, ExternalSubjectID: subject}
}

func (f *finalCommitmentFixture) countNewContracts(t *testing.T, id model.DecisionID) int {
	t.Helper()

	var count int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT count(*) FROM contracts WHERE decision_id=$1", id).Scan(&count))

	return count
}

func (f *finalCommitmentFixture) newMonthlyAccount(t *testing.T, now time.Time) uuid.UUID {
	t.Helper()

	account := uuid.New()
	f.exec(t, `INSERT INTO credit_accounts(id,customer_id,currency,credit_kind,status,effective_from,limit_amount_minor)
VALUES($1,$2,'IRR','pay_next_month','active',$3,120)`, account, f.customer, now.Add(-time.Hour))

	return account
}

func TestPostgreSQLFinalCheckoutCommitmentRechecksFullPurchaseAfterBalanceChange(t *testing.T) {
	f := newFinalCommitmentFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	uc, fc := f.checkout(t, adapterclock.NewFixed(now, time.UTC))
	input := f.offer(t, model.PayInInstallmentsCreditKind, now)
	ctx := trace.WithCorrelationID(trace.WithTraceID(f.ctx, "trace-final-credit"), "corr-final-credit")
	f.exec(t, "UPDATE credit_accounts SET limit_amount_minor=220 WHERE id=$1", f.account)
	var available int
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT limit_amount_minor-exposure_amount_minor FROM credit_accounts WHERE id=$1", f.account).Scan(&available))
	require.Equal(t, 120, available, "the frozen 100-unit offer fits when revalidated")
	before := f.commitmentState(t)

	for _, tc := range []struct {
		limit uint64
		pass  bool
	}{{180, false}, {220, true}} {
		writer, err := f.pool.Begin(ctx)
		require.NoError(t, err)
		t.Cleanup(func() {
			if err := writer.Rollback(context.WithoutCancel(ctx)); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
				t.Errorf("roll back credit writer: %v", err)
			}
		})
		_, err = writer.Exec(ctx, "UPDATE credit_accounts SET limit_amount_minor=$2 WHERE id=$1", f.account, tc.limit)
		require.NoError(t, err)
		var pid int
		require.NoError(t, writer.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid))

		type response struct {
			output CreateContractOutput
			err    error
		}
		done := make(chan response, 1)
		go func() {
			output, err := uc.PrepareCheckoutContract(ctx, input)
			done <- response{output: output, err: err}
		}()

		require.Eventually(t, func() bool {
			var waiting bool
			err := f.pool.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
WHERE $1=ANY(pg_blocking_pids(pid)) AND query LIKE '%credit_accounts%FOR UPDATE%')`, pid).Scan(&waiting)
			return err == nil && waiting
		}, 1500*time.Millisecond, 10*time.Millisecond, "the Contract transaction must wait at the real PostgreSQL account lock")
		require.NoError(t, writer.Commit(ctx))

		result := <-done
		if !tc.pass {
			var appErr *cerr.Error
			require.ErrorAs(t, result.err, &appErr)
			require.Equal(t, cerr.MessageKey("error.insufficient_credit_for_contract"), appErr.MessageKey)
			require.Equal(t, uint64(100), appErr.MessageParams["required_amount_minor"])
			require.Zero(t, f.countNewContracts(t, input.DecisionID))
			require.Equal(t, before, f.commitmentState(t))
			f.requireOwnerUnlocked(t)
			continue
		}

		require.NoError(t, result.err)
		require.Equal(t, uint64(25), result.output.Contract.PayableNowAmountMinor)
		require.Equal(t, uint64(100), result.output.Contract.RemainingPrincipalAmountMinor)
		require.Equal(t, 1, f.countNewContracts(t, input.DecisionID))
		prepared := f.commitmentState(t)
		require.Equal(t, before.Contracts+1, prepared.Contracts)
		require.Equal(t, before.Attempts+1, prepared.Attempts)
		require.Equal(t, before.Exposure, prepared.Exposure)
		require.Equal(t, before.Claims, prepared.Claims)
		f.exec(t, "UPDATE credit_accounts SET limit_amount_minor=180 WHERE id=$1", f.account)
		replayed, err := uc.PrepareCheckoutContract(ctx, input)
		require.NoError(t, err)
		require.Equal(t, CreateContractResultAlreadyExists, replayed.Result)
		require.Equal(t, result.output.Contract.ID, replayed.Contract.ID)
		require.Equal(t, result.output.PaymentAttempt.ID, replayed.PaymentAttempt.ID)
		require.Equal(t, prepared, f.commitmentState(t), "a replay must not duplicate financial or outbox effects")
	}

	f.newMonthlyAccount(t, now)
	monthly := f.offer(t, model.PayNextMonthCreditKind, now)
	_, err := uc.PrepareCheckoutContract(ctx, monthly)
	require.Error(t, err, "the pending installment purchase excludes a concurrent monthly commitment for the same owner")
	require.Zero(t, f.countNewContracts(t, monthly.DecisionID))
	fc.AssertNumberOfCalls(t, "PrepareCollectionObligation", 0)
	fc.AssertNumberOfCalls(t, "CreateCheckoutPayment", 0)
	fc.AssertNumberOfCalls(t, "RecordMerchantEntitlement", 0)
}

func TestPostgreSQLFinalCheckoutCommitmentRechecksMonthlyCycle(t *testing.T) {
	f := newFinalCommitmentFixture(t)
	rollover, err := jalali.StartOfFollowingTehranMonth(time.Now().UTC())
	require.NoError(t, err)
	before := rollover.Add(-time.Minute)
	after := rollover.Add(time.Minute)
	account := f.newMonthlyAccount(t, before)
	f.exec(t, "UPDATE credit_accounts SET exposure_amount_minor=10 WHERE id=$1", account)
	input := f.offer(t, model.PayNextMonthCreditKind, before)
	old, oldDecision := uuid.New(), uuid.New()
	f.exec(t, `
INSERT INTO decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,
 decided_at,idempotency_key,idempotency_fingerprint)
VALUES($1,'credit_limit','customer_profile',$2,'approved',ARRAY['CHECKOUT_APPROVED'],'checkout_contract_approval','v3','IR','system',$3,$4,$5)`,
		oldDecision, f.customer, before.AddDate(0, 0, -3), uuid.NewString(), "sha256:"+strings.Repeat("2", 64))
	f.exec(t, `
INSERT INTO contracts(id,decision_id,checkout_key,customer_id,credit_account_id,merchant_profile_id,purchase_channel,credit_kind,
 financing_plan_version_id,financing_plan_code,agreement_id,agreement_template_id,agreement_template_version,currency,
 requested_amount_minor,approved_financed_amount_minor,installment_count,payable_now_amount_minor,remaining_principal_amount_minor,
 status,expires_at,activated_at)
SELECT $2,$3,$4,customer_id,$5,merchant_profile_id,'online','pay_next_month',$6,'pay_next_month',
 agreement_id,agreement_template_id,agreement_template_version,'IRR',10,10,1,0,10,'active',$7,$8 FROM contracts WHERE id=$1`,
		f.contract, old, oldDecision, uuid.NewString(), account, financingplanfixture.PayNextMonthVersionID, before, before.AddDate(0, 0, -3))
	f.exec(t, `
INSERT INTO installments(id,decision_id,contract_id,customer_id,merchant_profile_id,installment_order,currency,principal_amount_minor,
 total_amount_minor,due_at,grace_period_days,collections_policy_id,collections_policy_version,collections_default_after_days,status)
VALUES($1,$2,$3,$4,$5,1,'IRR',10,10,$6,2,'collections_default','v3',90,'scheduled')`,
		uuid.New(), oldDecision, old, f.customer, f.merchant, rollover.AddDate(0, 0, 4))

	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		accountQ := creditaccountrp.New().Conn(conn)
		blocked, err := purchasegate.PreviousMonthlyCycleUnpaid(ctx, accountQ, model.CustomerID(f.customer), model.IRRCurrency, before)
		require.NoError(t, err)
		require.False(t, blocked, "the actual monthly query permits the last-minute Offer revalidation")
		return nil
	}))
	uc, fc := f.checkout(t, adapterclock.NewFixed(after, time.UTC))
	_, err = uc.PrepareCheckoutContract(f.ctx, input)
	var appErr *cerr.Error
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, cerr.MessageKey("error.monthly_previous_cycle_unpaid"), appErr.MessageKey)
	require.Zero(t, f.countNewContracts(t, input.DecisionID))
	fc.AssertNumberOfCalls(t, "RecordMerchantEntitlement", 0)
}

func TestPostgreSQLFinalCheckoutCommitmentSerializesBothProductsForOneOwner(t *testing.T) {
	testFinalCommitmentOwnerRace(t, model.PayNextMonthCreditKind)
}

func TestPostgreSQLFinalCheckoutCommitmentSerializesSameProductForOneOwner(t *testing.T) {
	testFinalCommitmentOwnerRace(t, model.PayInInstallmentsCreditKind)
}

func testFinalCommitmentOwnerRace(t *testing.T, contenderKind model.CreditKind) {
	t.Helper()

	f := newFinalCommitmentFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	uc, fc := f.checkout(t, adapterclock.NewFixed(now, time.UTC))
	installments := f.offer(t, model.PayInInstallmentsCreditKind, now)
	var contender CreateContractInput
	if contenderKind == model.PayNextMonthCreditKind {
		f.newMonthlyAccount(t, now)
		contender = f.offer(t, contenderKind, now)
	} else {
		// Different authenticated customers of one legal person share the
		// very same product capacity through the production enrollment repo.
		other, subject := uuid.New(), model.ExternalSubjectID(uuid.New())
		var owner model.CreditOwnerID
		require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT credit_owner_id FROM customer_profiles WHERE id=$1", f.customer).Scan(&owner))
		f.exec(t, `INSERT INTO customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
VALUES($1,$2,$3,$4,'IR','active')`, other, subject, uuid.New(), owner)
		require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				sharedQ := creditaccountrp.NewSharedCredit().Tx(tx)
				_, err := sharedQ.EnrollCustomer(ctx, model.CustomerID(other), model.CreditAccountID(f.account), owner, now)
				return err
			})
		}))
		contender = f.offerFor(t, other, subject, contenderKind, now)
	}
	ctx := trace.WithCorrelationID(trace.WithTraceID(f.ctx, "trace-one-owner"), "corr-one-owner")

	writer, err := f.pool.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		if err := writer.Rollback(context.WithoutCancel(ctx)); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Errorf("roll back owner writer: %v", err)
		}
	})
	var owner model.CreditOwnerID
	require.NoError(t, writer.QueryRow(ctx, `SELECT o.id FROM credit_owners o
JOIN customer_profiles p ON p.credit_owner_id=o.id WHERE p.id=$1 FOR UPDATE OF o`, f.customer).Scan(&owner))
	var pid int
	require.NoError(t, writer.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid))
	done := make(chan error, 2)
	for _, input := range []CreateContractInput{installments, contender} {
		go func() {
			_, err := uc.PrepareCheckoutContract(ctx, input)
			done <- err
		}()
	}

	require.Eventually(t, func() bool {
		var waiting int
		err := f.pool.Pool.QueryRow(ctx, `WITH RECURSIVE blocked(pid) AS (
  SELECT $1::integer
  UNION
  SELECT a.pid FROM pg_stat_activity a JOIN blocked b ON b.pid=ANY(pg_blocking_pids(a.pid))
)
SELECT count(*) FROM blocked b JOIN pg_stat_activity a USING(pid)
WHERE b.pid<>$1 AND a.query LIKE '%credit_owners%FOR UPDATE%'`, pid).Scan(&waiting)
		return err == nil && waiting == 2
	}, 1500*time.Millisecond, 10*time.Millisecond, "checkout must wait at the PostgreSQL owner fence")
	require.NoError(t, writer.Commit(ctx))

	first, second := <-done, <-done
	if first == nil {
		first, second = second, first
	}

	require.NoError(t, second)
	var appErr *cerr.Error
	require.ErrorAs(t, first, &appErr)
	if contenderKind == model.PayNextMonthCreditKind {
		require.Equal(t, cerr.MessageKey("error.credit_purchase_in_progress"), appErr.MessageKey)
	} else {
		require.Equal(t, cerr.MessageKey("error.payment_already_in_progress_for_credit_account"), appErr.MessageKey)
	}
	require.Equal(t, 1, f.countNewContracts(t, installments.DecisionID)+f.countNewContracts(t, contender.DecisionID))
	var pending, attempts, exposure int
	var winnerKind model.CreditKind
	require.NoError(t, f.pool.Pool.QueryRow(ctx, `
SELECT (SELECT count(*) FROM contracts WHERE status='payment_pending'),
       (SELECT count(*) FROM payment_attempts),
       (SELECT coalesce(sum(exposure_amount_minor),0) FROM credit_accounts),
       (SELECT credit_kind FROM contracts WHERE status='payment_pending')`).Scan(&pending, &attempts, &exposure, &winnerKind))
	require.Equal(t, 1, pending)
	if winnerKind == model.PayInInstallmentsCreditKind {
		require.Equal(t, 1, attempts)
	} else {
		require.Equal(t, model.PayNextMonthCreditKind, winnerKind)
		require.Zero(t, attempts)
	}
	require.Equal(t, 100, exposure, "preparation must not recognize principal")

	fc.AssertNumberOfCalls(t, "PrepareCollectionObligation", 0)
	fc.AssertNumberOfCalls(t, "CreateCheckoutPayment", 0)
	fc.AssertNumberOfCalls(t, "RecordMerchantEntitlement", 0)
}

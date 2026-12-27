//go:build development && integration

package invariants

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
)

const insertPayoutQuoteSQL = `
INSERT INTO merchant_commission_quotes (
    contract_id, merchant_profile_id, purchase_channel, financing_plan_code,
    gross_purchase_amount_minor, commission_rate_bps, commission_amount_minor, used_default_rate,
    currency, commission_policy_id, commission_policy_version, settlement_policy_id, settlement_policy_version,
    selection_evidence, relative_schedule
)
SELECT id, merchant_profile_id, purchase_channel, financing_plan_code,
    requested_amount_minor, 300, $2, false, currency, 'runtime-commission', 'v1', 'runtime-settlement', 'v1',
    '[{"family":"merchant_commission","selection_timestamp":"2026-01-01T00:00:00Z","denied":false,"selected":[{"assignment_id":"fixture-commission","policy_id":"runtime-commission","policy_configuration_version":"v1"}]},{"family":"merchant_settlement","selection_timestamp":"2026-01-01T00:00:00Z","denied":false,"selected":[{"assignment_id":"fixture-settlement","policy_id":"runtime-settlement","policy_configuration_version":"v1"}]}]',
    '[{"month_offset":1,"day_of_month":10,"share_bps":10000}]'
FROM contracts WHERE id=$1
`

const insertPayoutCommissionSQL = `
INSERT INTO merchant_commissions (
    id, contract_id, merchant_profile_id, purchase_channel, financing_plan_code,
    gross_purchase_amount_minor, commission_rate_bps, commission_amount_minor,
    currency, policy_id, policy_version, agreement_id, status, activation_recognized_at
)
SELECT $2, id, merchant_profile_id, purchase_channel, financing_plan_code,
    requested_amount_minor, 300, 3, currency, 'runtime-commission', 'v1', $3, 'assessed', activated_at
FROM contracts WHERE id=$1
`

const insertPayoutPlanSQL = `
INSERT INTO merchant_settlement_plans (
    id, contract_id, merchant_commission_id, merchant_profile_id,
    gross_purchase_amount_minor, commission_amount_minor, net_settlement_amount_minor,
    currency, policy_id, policy_version, agreement_id, status, activation_recognized_at
)
SELECT $3, id, $2, merchant_profile_id, requested_amount_minor, 3, 97, currency,
    'runtime-settlement', 'v1', agreement_id, 'pending', activated_at
FROM contracts WHERE id=$1
`

const insertPayoutInstallmentSQL = `
INSERT INTO merchant_settlement_installments (id, plan_id, sequence, share_bps, amount_minor, due_at, status, idempotency_key)
VALUES ($1, $2, 1, 10000, $3, now(), 'pending', $1::uuid::text)
`

const insertPayoutRefundSQL = `
INSERT INTO merchant_settlement_adjustments (
    plan_id, contract_id, command_key, fingerprint, reason_code, external_merchant_id,
    merchant_entitlement_id, currency, original_gross_amount_minor, prior_gross_amount_minor,
    revised_gross_amount_minor, commission_rate_bps, revised_commission_amount_minor,
    revised_net_amount_minor, paid_amount_minor, recoverable_amount_minor, recovery_delta_amount_minor,
    manual_payable_amount_minor, financial_idempotency_key, state, next_attempt_at, created_at, updated_at
)
VALUES ($1, $2, $3, decode(repeat('00', 32), 'hex'), 'fixture-refund', $4, '5f3c3efa-a26d-5baf-83b2-6165269a2dcc', 'IRR',
    100, $5, 50, 300, 2, 48, $6, 49, 49, 0, $3, 'pending', now(), now(), now())
`

type runtimePayoutSource struct {
	contract, merchant, externalMerchant, agreement uuid.UUID
}

func seedRuntimePayoutContract(t *testing.T, f *securityFixture) runtimePayoutSource {
	t.Helper()

	source := runtimePayoutSource{
		contract: uuid.New(), merchant: uuid.New(), externalMerchant: uuid.New(), agreement: uuid.New(),
	}
	customer, account, decision := uuid.New(), uuid.New(), uuid.New()

	adminExec := func(sql string, arguments ...any) {
		t.Helper()

		_, err := f.admin.Exec(f.ctx, sql, arguments...)
		require.NoError(t, err)
	}

	adminExec(`SET search_path TO bnpl`)
	adminExec(
		`WITH owner AS (
            INSERT INTO credit_owners(national_code)
            VALUES(lpad((floor(random()*10000000000)::bigint)::text,10,'0')) RETURNING id
         ) INSERT INTO customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
         SELECT $1,$2,$3,id,'IR','active' FROM owner`,
		customer,
		uuid.New(),
		uuid.New(),
	)
	adminExec(
		`INSERT INTO merchant_profiles(id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction)
          VALUES($1,$2,'runtime-payout','active','low',12,'IR')`,
		source.merchant, source.externalMerchant,
	)
	adminExec(agreementfixture.InsertMerchantAgreementSQL, source.merchant, source.agreement)
	adminExec(
		`INSERT INTO decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,decided_at,idempotency_key,idempotency_fingerprint)
          VALUES($1,'credit_limit','customer_profile',$2,'approved',ARRAY['CHECKOUT_APPROVED'],'checkout_contract_approval','runtime-payout','IR','system',now(),$3,$4)`,
		decision,
		customer,
		uuid.NewString(),
		"sha256:"+strings.Repeat("0", 64),
	)
	adminExec(
		`INSERT INTO credit_accounts(id,customer_id,currency,status,effective_from)
          VALUES($1,$2,'IRR','active',now())`,
		account, customer,
	)
	adminExec(
		`INSERT INTO contracts(
            id,decision_id,checkout_key,customer_id,credit_account_id,merchant_profile_id,
            purchase_channel,credit_kind,financing_plan_version_id,financing_plan_code,
            agreement_id,agreement_template_id,agreement_template_version,currency,
            requested_amount_minor,approved_financed_amount_minor,installment_count,payable_now_amount_minor,remaining_principal_amount_minor,
            status,expires_at,activated_at
         ) VALUES(
            $1,$2,$3,$4,$5,$6,'online','pay_in_installments','07cbd6bd-3c49-4b1f-bb3e-d421860e900e','pay_in_3',
            $7,$8,$9,'IRR',100,100,2,0,100,'active',now(),now()
         )`,
		source.contract,
		decision,
		uuid.NewString(),
		customer,
		account,
		source.merchant,
		source.agreement,
		agreementfixture.MerchantCooperationTemplateID,
		agreementfixture.TemplateVersion,
	)

	return source
}

func TestRuntimePhase4FinancialIntegrity(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))

	_, err := f.admin.Exec(f.ctx, "SET search_path TO bnpl")
	require.NoError(t, err)

	_, err = f.admin.Exec(f.ctx, financingplanfixture.SeedSQL)
	require.NoError(t, err)

	_, err = f.admin.Exec(f.ctx, agreementfixture.SeedTemplateSQL)
	require.NoError(t, err)

	source := seedRuntimePayoutContract(t, f)
	other := seedRuntimePayoutContract(t, f)
	commission, plan, installment := uuid.New(), uuid.New(), uuid.New()

	mustExec := func(query string, params ...any) {
		t.Helper()

		_, execErr := f.runtime.Exec(f.ctx, query, params...)
		require.NoError(t, execErr)
	}
	check := func(code, constraint, query string, params ...any) {
		t.Helper()

		_, execErr := f.runtime.Exec(f.ctx, query, params...)
		requirePayoutViolation(t, execErr, code, constraint)
	}

	check(
		"23514",
		"guard_merchant_commission_quote",
		insertPayoutQuoteSQL,
		source.contract,
		4,
	)
	check(
		"23514",
		"guard_contract_merchant_financial_binding",
		`UPDATE contracts SET financial_merchant_entitlement_id='5f3c3efa-a26d-5baf-83b2-6165269a2dcc' WHERE id=$1`,
		source.contract,
	)
	mustExec(insertPayoutQuoteSQL, source.contract, 3)
	check("22P02", "", `UPDATE contracts SET financial_merchant_entitlement_id='invalid' WHERE id=$1`, source.contract)
	check("22P02", "", `UPDATE contracts SET financial_merchant_entitlement_id='' WHERE id=$1`, source.contract)
	check("23514", "guard_contract_merchant_financial_binding", `UPDATE contracts SET financial_merchant_entitlement_id='00000000-0000-0000-0000-000000000000' WHERE id=$1`, source.contract)
	mustExec(`UPDATE contracts SET financial_merchant_entitlement_id='5F3C3EFA-A26D-5BAF-83B2-6165269A2DCC' WHERE id=$1`, source.contract)
	var storedEntitlement model.ExternalMerchantEntitlementID
	err = f.runtime.QueryRow(f.ctx, `SELECT financial_merchant_entitlement_id FROM contracts WHERE id=$1`, source.contract).Scan(&storedEntitlement)
	require.NoError(t, err)
	require.Equal(t, "5f3c3efa-a26d-5baf-83b2-6165269a2dcc", storedEntitlement.String())
	check(
		"23514",
		"guard_contract_merchant_financial_binding",
		`UPDATE contracts SET activated_at=activated_at+interval '1 second' WHERE id=$1`,
		source.contract,
	)
	check("42501", "", `UPDATE merchant_commission_quotes SET commission_amount_minor=4 WHERE contract_id=$1`, source.contract)
	check(
		"23514",
		"guard_merchant_commission_snapshot",
		insertPayoutCommissionSQL,
		source.contract,
		commission,
		other.agreement,
	)
	mustExec(insertPayoutCommissionSQL, source.contract, commission, source.agreement)
	check(
		"23514",
		"guard_merchant_settlement_plan_snapshot",
		insertPayoutPlanSQL,
		other.contract,
		commission,
		plan,
	)

	tx, err := f.runtime.BeginTx(f.ctx, pgx.TxOptions{})
	require.NoError(t, err)
	defer func(activeTx pgx.Tx) {
		rollbackErr := activeTx.Rollback(f.ctx)
		if rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			t.Errorf("rollback phase 4 runtime verification: %v", rollbackErr)
		}
	}(tx)

	_, err = tx.Exec(f.ctx, insertPayoutPlanSQL, source.contract, commission, plan)
	require.NoError(t, err)

	_, err = tx.Exec(f.ctx, insertPayoutInstallmentSQL, installment, plan, 98)
	require.NoError(t, err)

	requirePayoutViolation(t, tx.Commit(f.ctx), "23514", "verify_merchant_settlement_initial_totals")

	tx, err = f.runtime.BeginTx(f.ctx, pgx.TxOptions{})
	require.NoError(t, err)
	defer func(activeTx pgx.Tx) {
		rollbackErr := activeTx.Rollback(f.ctx)
		if rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			t.Errorf("rollback phase 4 runtime verification: %v", rollbackErr)
		}
	}(tx)

	_, err = tx.Exec(f.ctx, insertPayoutPlanSQL, source.contract, commission, plan)
	require.NoError(t, err)

	_, err = tx.Exec(f.ctx, insertPayoutInstallmentSQL, installment, plan, 97)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(f.ctx))

	check(
		"23514",
		"verify_merchant_settlement_installment_totals",
		`UPDATE merchant_settlement_plans SET status='completed' WHERE id=$1`,
		plan,
	)
	check(
		"23514",
		"verify_merchant_settlement_installment_totals",
		`UPDATE merchant_settlement_plans SET recoverable_amount_minor=1 WHERE id=$1`,
		plan,
	)
	check(
		"23514",
		"guard_merchant_settlement_installment",
		`UPDATE merchant_settlement_installments SET amount_minor=98, status='adjusted' WHERE id=$1`,
		installment,
	)

	check(
		"23514",
		"guard_merchant_settlement_installment",
		`UPDATE merchant_settlement_installments SET status='claimed', claim_owner='fixture', claim_until=now()+interval '1 minute' WHERE id=$1`,
		installment,
	)
	check(
		"23514",
		"guard_merchant_settlement_installment",
		`UPDATE merchant_settlement_installments SET pre_dispatch_attempt_count=1 WHERE id=$1`,
		installment,
	)
	check(
		"23514",
		"guard_merchant_settlement_installment",
		`UPDATE merchant_settlement_installments SET next_dispatch_at=now()+interval '30 seconds' WHERE id=$1`,
		installment,
	)
	mustExec(`UPDATE merchant_settlement_installments SET status='claimed', claim_owner='fixture', claim_until=now()+interval '1 minute', claim_generation=1, updated_at=now() WHERE id=$1`, installment)
	for _, mutation := range []string{
		"pre_dispatch_attempt_count=1",
		"status='pending', claim_owner=NULL, claim_until=NULL, pre_dispatch_attempt_count=1",
		"status='pending', claim_owner=NULL, claim_until=NULL, pre_dispatch_attempt_count=2, next_dispatch_at=now()+interval '30 seconds'",
		"status='pending', claim_owner=NULL, claim_until=NULL, pre_dispatch_attempt_count=1, next_dispatch_at=now()+interval '2 hours'",
	} {
		check("23514", "guard_merchant_settlement_installment", "UPDATE merchant_settlement_installments SET "+mutation+" WHERE id=$1", installment)
	}

	mustExec(
		`UPDATE merchant_settlement_installments
          SET status='sent', claim_owner=NULL, claim_until=NULL, next_reconcile_at=now(),
              dispatch_merchant_id=$2::uuid::text, dispatch_entitlement_id='5f3c3efa-a26d-5baf-83b2-6165269a2dcc', updated_at=now()
          WHERE id=$1`,
		installment, source.externalMerchant,
	)
	check(
		"23514",
		"verify_merchant_settlement_installment_totals",
		`UPDATE merchant_settlement_plans SET status='completed' WHERE id=$1`,
		plan,
	)
	mustExec(
		`UPDATE merchant_settlement_installments
          SET status='succeeded', financial_settlement_instruction_id='fixture-instruction', succeeded_at=now(),
              next_reconcile_at=NULL, updated_at=now() WHERE id=$1`,
		installment,
	)

	for _, test := range []struct {
		name, mutation string
	}{
		{"amount", "amount_minor=96"},
		{"lifecycle", "status='pending', succeeded_at=NULL"},
		{"instruction identity", "financial_settlement_instruction_id='second-instruction'"},
		{"authoritative instant", "succeeded_at=succeeded_at+interval '1 second'"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, execErr := f.runtime.Exec(f.ctx, "UPDATE merchant_settlement_installments SET "+test.mutation+" WHERE id=$1", installment)
			requirePayoutViolation(t, execErr, "23514", "guard_merchant_settlement_installment")
		})
	}

	check("42501", "", `UPDATE merchant_settlement_installments SET due_at=now() WHERE id=$1`, installment)
	check("42501", "", `UPDATE merchant_settlement_installments SET metadata='{}' WHERE id=$1`, installment)

	refundTx, err := f.runtime.BeginTx(f.ctx, pgx.TxOptions{})
	require.NoError(t, err)
	defer func() {
		rollbackErr := refundTx.Rollback(f.ctx)
		if rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			t.Errorf("rollback phase 4 refund verification: %v", rollbackErr)
		}
	}()

	_, err = refundTx.Exec(
		f.ctx,
		insertPayoutRefundSQL,
		plan,
		source.contract,
		"refund-one",
		source.externalMerchant,
		100,
		97,
	)
	require.NoError(t, err)

	_, err = refundTx.Exec(f.ctx, `UPDATE merchant_settlement_plans SET recoverable_amount_minor=49 WHERE id=$1`, plan)
	require.NoError(t, err)
	require.NoError(t, refundTx.Commit(f.ctx))

	check(
		"23514",
		"verify_merchant_settlement_installment_totals",
		`UPDATE merchant_settlement_plans SET recoverable_amount_minor=48 WHERE id=$1`,
		plan,
	)
	check(
		"23514",
		"guard_merchant_settlement_adjustment",
		insertPayoutRefundSQL,
		plan,
		source.contract,
		"refund-two",
		source.externalMerchant,
		100,
		97,
	)
	check("42501", "", `UPDATE merchant_settlement_adjustments SET fingerprint=decode(repeat('ab', 32), 'hex') WHERE plan_id=$1`, plan)
	check("42501", "", `DELETE FROM merchant_settlement_adjustments WHERE plan_id=$1`, plan)
	check("23514", "", `UPDATE merchant_settlement_adjustments SET state='succeeded' WHERE plan_id=$1`, plan)

	var unchanged int64
	err = f.runtime.QueryRow(f.ctx, `SELECT amount_minor FROM merchant_settlement_installments WHERE id=$1`, installment).Scan(&unchanged)
	require.NoError(t, err)
	require.EqualValues(t, 97, unchanged)
}

func requirePayoutViolation(t *testing.T, err error, code string, constraint string) {
	t.Helper()

	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, code, pgErr.Code)

	if constraint != "" {
		require.Equal(t, constraint, pgErr.ConstraintName)
	}
}

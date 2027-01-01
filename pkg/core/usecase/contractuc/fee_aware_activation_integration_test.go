//go:build development && integration

package contractuc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantcommissionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementadjustmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementinstallmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	checkoutv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	settlementpolicy "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// feeAwareActivationCheckoutPolicy keeps the two-installment fixture terms but
// takes its activation economics from the production v1 contract plan, which
// excludes the first-installment customer fee from merchant-entitlement cash,
// credit exposure, and the Financial Core receivable.
type feeAwareActivationCheckoutPolicy struct {
	atomicActivationCheckoutPolicy
}

func (feeAwareActivationCheckoutPolicy) BuildContractPlan(input checkout.ContractPlanInput) (checkout.ContractPlan, error) {
	return checkoutv1.New().BuildContractPlan(input)
}

type recordingCheckoutPaymentClient struct {
	extcheckoutpayment.Client

	mu           sync.Mutex
	calls        []extcheckoutpayment.RecordMerchantEntitlementInput
	recognizedAt time.Time
}

func (c *recordingCheckoutPaymentClient) RecordMerchantEntitlement(
	_ context.Context,
	input extcheckoutpayment.RecordMerchantEntitlementInput,
) (extcheckoutpayment.RecordMerchantEntitlementResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.calls = append(c.calls, input)

	return extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.MustParse("6c8aead7-269e-5764-8e0b-6574ef9a2147")), RecognizedAt: c.recognizedAt}, nil
}

type fixedMerchantPolicies struct {
	commission merchantcommission.Policy
	settlement settlementpolicy.Policy
}

var (
	feeAwareCommissionRef = policy.Ref{ID: "merchant-commission", Version: "it-1"}
	feeAwareSettlementRef = policy.Ref{ID: "merchant-settlement", Version: "it-1"}
)

func (p fixedMerchantPolicies) CurrentMerchantCommissionWithEvidence(
	context.Context,
	repo.Tx,
	policymanagementuc.MerchantCommissionQuery,
) (merchantcommission.Evaluator, policy.Ref, policymanagementuc.EvidenceInput, error) {
	return p.commission, feeAwareCommissionRef, feeAwareSelectionEvidence("merchant_commission", feeAwareCommissionRef), nil
}

func (p fixedMerchantPolicies) CurrentMerchantSettlementWithEvidence(
	context.Context,
	repo.Tx,
	policymanagementuc.MerchantSettlementQuery,
) (settlementpolicy.Evaluator, policy.Ref, policymanagementuc.EvidenceInput, error) {
	return p.settlement, feeAwareSettlementRef, feeAwareSelectionEvidence("merchant_settlement", feeAwareSettlementRef), nil
}

func feeAwareSelectionEvidence(family string, ref policy.Ref) policymanagementuc.EvidenceInput {
	return policymanagementuc.EvidenceInput{
		Family: family,
		Selection: dynamicpolicy.Selection{
			EvaluatedAt:     time.Date(2025, time.November, 6, 12, 0, 0, 0, time.UTC),
			ScopePrecedence: []string{"global"},
			Selected: []dynamicpolicy.Candidate{{
				AssignmentID:     family + "-fixture-assignment",
				PolicyID:         ref.ID,
				Version:          ref.Version,
				Family:           family,
				Scope:            "global",
				SubjectID:        "*",
				SchemaVersion:    1,
				EvaluatorVersion: "v1",
			}},
		},
	}
}

func (p fixedMerchantPolicies) HistoricalMerchantCommission(
	_ context.Context,
	_ repo.Queryer,
	ref policy.Ref,
) (merchantcommission.Evaluator, error) {
	if ref != feeAwareCommissionRef {
		return nil, errors.New("unexpected historical commission policy reference")
	}

	return p.commission, nil
}

func (p fixedMerchantPolicies) HistoricalMerchantSettlement(
	_ context.Context,
	_ repo.Queryer,
	ref policy.Ref,
) (settlementpolicy.Evaluator, error) {
	if ref != feeAwareSettlementRef {
		return nil, errors.New("unexpected historical settlement policy reference")
	}

	return p.settlement, nil
}

func feeAwareSignedTerms(t *testing.T, at time.Time, settlement settlementpolicy.Evaluator) activationFixtureTerms {
	t.Helper()

	const planCode = "fee_aware_pay_in_two"

	planID := model.FinancingPlanID(uuid.New())
	versionID := model.FinancingPlanVersionID(uuid.New())
	repayment := model.FinancingSchedule{Installments: []model.FinancingScheduleEntry{
		{Sequence: 1, DueKind: model.AtPurchaseFinancingDue},
		{Sequence: 2, DueKind: model.MonthsAfterPurchaseFinancingDue, Months: 1},
	}}

	settlementSchedule, err := settlement.Evaluate(at)
	require.NoError(t, err)

	terms := model.MerchantAgreementTerms{
		Schema:   model.AgreementSnapshotVersion,
		Currency: model.IRRCurrency,
		Rows: []model.MerchantAgreementCommercialRow{{
			PlanID:                 planID,
			PlanVersionID:          versionID,
			PlanVersion:            1,
			PlanCode:               planCode,
			InstallmentCount:       2,
			InitialPaymentRequired: true,
			Schedule:               repayment,
			Channel:                model.POSPurchaseChannel,
			CommissionAtIssueBPS:   1_000,
			CommissionMinBPS:       1_000,
			CommissionMaxBPS:       1_000,
			CommissionPolicy:       model.AgreementPolicyRef(feeAwareCommissionRef),
			SettlementPolicy:       model.AgreementPolicyRef(feeAwareSettlementRef),
			SettlementSchedule:     policymanagementuc.SettlementAgreementTerms(settlementSchedule),
		}},
	}
	require.NoError(t, terms.Validate())

	merchantTerms, err := json.Marshal(terms)
	require.NoError(t, err)

	repaymentTerms, err := json.Marshal(repayment)
	require.NoError(t, err)

	return activationFixtureTerms{
		merchantTerms:  string(merchantTerms),
		channel:        model.POSPurchaseChannel,
		planID:         planID,
		versionID:      versionID,
		planCode:       planCode,
		repaymentTerms: string(repaymentTerms),
	}
}

func TestPostgreSQLFirstInstallment_NonZeroFeeActivationKeepsFeeOutOfExposureEntitlementAndCommission(t *testing.T) {
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)

	// 10% commission on gross 210 = 21; one settlement installment of net 189.
	commission, err := merchantcommission.NewConfigured(
		feeAwareCommissionRef,
		json.RawMessage(`{"default_rate_bps":1000,"channel_rates":{},"currency":"IRR"}`),
	)
	require.NoError(t, err)

	settlement, err := settlementpolicy.NewConfigured(
		feeAwareSettlementRef,
		json.RawMessage(`{"installments":[{"month_offset":1,"day_of_month":5,"share_bps":10000}],"business_day_adjustment":"none"}`),
	)
	require.NoError(t, err)

	commercial := feeAwareSignedTerms(t, now, settlement)
	f := newActivationFixtureWithTerms(t, true, &commercial)

	// The settlement section needs genuine commercial checkout completion,
	// independently of the already-recognized financial activation.
	outlet := uuid.New()
	f.exec(t, `INSERT INTO merchant_outlets(id, merchant_profile_id, external_merchant_id, external_outlet_id, status, presences, jurisdiction)
SELECT $1,p.id,p.external_merchant_id,$2,'active','["PHYSICAL"]','IR' FROM merchant_profiles p JOIN contracts c ON c.merchant_profile_id=p.id WHERE c.id=$3`, outlet, uuid.New(), f.contract)
	f.exec(t, `UPDATE contracts SET merchant_outlet_id=$2 WHERE id=$1`, f.contract, outlet)
	f.exec(t, `UPDATE installments SET merchant_outlet_id=$2 WHERE contract_id=$1`, f.contract, outlet)

	// Gross 210 = upfront 10 + financed 200. Installment #1 carries principal
	// 100, upfront 10, and a non-zero customer fee 20 (total 130), with a 15
	// discount, so the customer pays 115 now.
	f.exec(t, `UPDATE contracts SET status='payment_pending',activated_at=NULL,requested_amount_minor=210,approved_financed_amount_minor=200,remaining_principal_amount_minor=200,upfront_amount_minor=10,payable_now_amount_minor=115,expires_at=$2,financial_payment_intent_id='intent-first',financial_payment_session_id='session-first',created_at=$3 WHERE id=$1`, f.contract, now.Add(time.Hour), now.Add(-time.Hour))
	f.exec(t, `UPDATE installments SET status='offered',installment_order=1,principal_amount_minor=100,upfront_amount_minor=10,base_fee_amount_minor=20,total_amount_minor=130,due_at=$2 WHERE id=$1`, f.installment, now)
	f.exec(t, `INSERT INTO installments(id,decision_id,contract_id,customer_id,merchant_profile_id,installment_order,currency,principal_amount_minor,total_amount_minor,due_at,grace_period_days,collections_policy_id,collections_policy_version,collections_default_after_days,status) SELECT $2,decision_id,contract_id,customer_id,merchant_profile_id,2,'IRR',100,100,$3,2,'collections_default','v3',90,'offered' FROM installments WHERE id=$1`, f.installment, uuid.New(), now.AddDate(0, 1, 0))
	f.exec(
		t,
		`INSERT INTO checkout_decision_allocations(decision_id,checkout_key,customer_id,merchant_profile_id,merchant_outlet_id,purchase_channel,purchase_source_id,requested_amount_minor,approved_financed_amount_minor,upfront_amount_minor,available_credit_minor,currency,installment_count,credit_kind,financing_plan_id,financing_plan_version_id,financing_plan_code,initial_payment_required,agreement_id,agreement_template_id,agreement_template_version,business_rule_id,business_rule_version,expires_at) SELECT decision_id,checkout_key,customer_id,merchant_profile_id,merchant_outlet_id,purchase_channel,$2,210,200,10,1000,'IRR',2,'pay_in_installments',$4,financing_plan_version_id,financing_plan_code,TRUE,agreement_id,agreement_template_id,agreement_template_version,'checkout_full_financing_only','v1',$3 FROM contracts WHERE id=$1`,
		f.contract,
		uuid.New(),
		now.Add(time.Hour),
		commercial.planID,
	)

	fee, discount := uuid.New(), uuid.New()
	for _, c := range []struct {
		id     uuid.UUID
		kind   string
		amount int
	}{{fee, "bnpl_fee", 20}, {discount, "discount", 15}} {
		f.exec(t, `INSERT INTO installment_charges(id,installment_id,charge_type,charge_status,amount_minor,currency,payer_type,recipient_type,policy_id,policy_version,assessed_at,metadata) VALUES($1,$2,$3,'offered',$4,'IRR','customer','platform','test','v1',$5,'{}')`, c.id, f.installment, c.kind, c.amount, now)
	}

	attempt := uuid.New()
	tx, err := f.pool.Pool.Begin(f.ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		if rollbackErr := tx.Rollback(f.ctx); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			t.Errorf("rollback fee-aware fixture: %v", rollbackErr)
		}
	})

	_, err = tx.Exec(f.ctx, `INSERT INTO payment_attempts(id,contract_id,installment_id,amount_minor,currency,purpose,state,channel,idempotency_key,request_fingerprint,financial_payment_intent_id,financial_payment_session_id,submitted_at,success_return_url,failure_return_url,cancel_return_url) VALUES($1,$2,$3,115,'IRR','checkout_first_installment','submitted','gateway',$4,$5,'intent-first','session-first',$6,'https://pay.example/ok','https://pay.example/fail','https://pay.example/cancel')`, attempt, f.contract, f.installment, uuid.NewString(), "sha256:"+strings.Repeat("0", 64), now)
	require.NoError(t, err)

	for _, item := range []struct {
		kind   string
		id     uuid.UUID
		amount int
		effect string
	}{{"principal", f.installment, 100, "debit"}, {"upfront", f.installment, 10, "debit"}, {"charge", fee, 20, "debit"}, {"charge", discount, 15, "credit"}} {
		_, err = tx.Exec(f.ctx, `INSERT INTO payment_attempt_items(payment_attempt_id,item_type,source_id,amount_minor,effect) VALUES($1,$2,$3,$4,$5)`, attempt, item.kind, item.id, item.amount, item.effect)
		require.NoError(t, err)
	}

	require.NoError(t, tx.Commit(f.ctx))

	checkoutPolicies, err := checkout.NewRegistry(feeAwareActivationCheckoutPolicy{})
	require.NoError(t, err)

	fixedClock := adapterclock.NewFixed(now, time.UTC)
	clk := &fixedClock
	settlementClient := &cancellationSettlementProvider{}
	policies := fixedMerchantPolicies{commission: commission, settlement: settlement}
	settlementFor := func(feeEnabled bool) *merchantsettlementuc.UseCase {
		settlementUC, err := merchantsettlementuc.New(
			f.pool,
			merchantcommissionrp.New(),
			merchantsettlementplanrp.New(),
			merchantsettlementinstallmentrp.New(),
			merchantsettlementadjustmentrp.New(),
			contractrp.New(),
			merchantprofilerp.New(),
			checkoutdecisionallocationrp.New(),
			agreementrp.New(),
			policies,
			policies,
			policies,
			settlementClient,
			extmerchantsettlement.UnavailableRecoveryStatus{},
			clk,
			lognoop.New(),
			merchantsettlementuc.Settings{
				FinancialCoreFeeEnabled: feeEnabled,
				BatchSize:               10,
				ClaimLease:              time.Minute,
				ClaimOwner:              "fee-aware-it",
			},
		)
		require.NoError(t, err)

		return settlementUC
	}
	settlementUC := settlementFor(true)
	disabledSettlementUC := settlementFor(false)

	fc := &recordingCheckoutPaymentClient{recognizedAt: now}
	uc := &UseCase{
		pool:                       f.pool,
		customerProfile:            customerprofilerp.New(),
		decision:                   decisionrp.New(),
		contract:                   contractrp.New(),
		checkoutDecisionAllocation: checkoutdecisionallocationrp.New(),
		checkoutPolicies:           checkoutPolicies,
		managedRuntime:             testManagedPolicies(t, clk),
		installment:                installmentrp.New(),
		installmentCharge:          installmentchargerp.New(),
		creditAccount:              creditaccountrp.New(),
		paymentAttempt:             paymentattemptrp.New(),
		merchantProfile:            merchantprofilerp.New(),
		checkoutPaymentClient:      fc,
		financialExecutions:        financialcommandexecutionrp.New(),
		clock:                      clk,
		merchantSettlement:         settlementUC,
	}

	freeze := func(settlementUC *merchantsettlementuc.UseCase) error {
		return f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				contractQ := uc.contract.Tx(tx)
				row, loadErr := contractQ.GetByID(ctx, model.ContractID(f.contract))
				if loadErr != nil {
					return loadErr
				}

				return settlementUC.FreezeOriginationTx(ctx, tx, row)
			})
		})
	}

	require.ErrorIs(t, freeze(disabledSettlementUC), merchantsettlementuc.ErrFinancialCoreFeeNotEnabled)
	var quotesAfterRejection int
	require.NoError(t, f.pool.Pool.QueryRow(
		f.ctx, "SELECT count(*) FROM merchant_commission_quotes WHERE contract_id=$1", f.contract,
	).Scan(&quotesAfterRejection))
	require.Zero(t, quotesAfterRejection, "a rejected capability check must not commit a fresh quote")
	require.NoError(t, freeze(settlementUC))

	// A rollout change after authorization must not discard already-received cash.
	uc.merchantSettlement = disabledSettlementUC

	out, err := uc.ActivateFromFinancialCorePaymentResult(f.ctx, ActivateFromFinancialCorePaymentResultInput{
		ContractID:       model.ContractID(f.contract),
		InvoiceID:        "invoice-first",
		PaymentIntentID:  "intent-first",
		PaymentSessionID: "session-first",
		PaidAmountMinor:  115,
		Currency:         model.IRRCurrency,
		PaidAt:           now,
		EventID:          uuid.NewString(),
		EventOccurredAt:  now,
		PaymentStatus:    model.SucceededFinancialPaymentResultStatus,
	})
	require.NoError(t, err)
	require.Equal(t, ActivateResultActivated, out.Result)

	// The authoritative result commits independently. Recognition cannot
	// continue while capability is off, and the pinned fee remains intact.
	var state model.PaymentAttemptState
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT state FROM payment_attempts WHERE id=$1", attempt).Scan(&state))
	require.Equal(t, model.SucceededPaymentAttemptState, state)
	require.ErrorIs(t, uc.EnsureMerchantEntitlement(f.ctx, model.ContractID(f.contract)), merchantsettlementuc.ErrFinancialCoreFeeNotEnabled)
	require.Empty(t, fc.calls)
	uc.merchantSettlement = settlementUC
	require.NoError(t, uc.EnsureMerchantEntitlement(f.ctx, model.ContractID(f.contract)))

	// Exposure is the remaining principal only: the fee never inflates credit.
	var exposure int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT exposure_amount_minor FROM credit_accounts WHERE customer_id=$1`, f.customer).Scan(&exposure))
	require.Equal(t, 100, exposure)

	// Payment attempt items reconcile to the amount actually collected.
	var signedItems, attemptAmount int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT COALESCE(SUM(CASE effect WHEN 'debit' THEN amount_minor ELSE -amount_minor END),0)::bigint FROM payment_attempt_items WHERE payment_attempt_id=$1`, attempt).Scan(&signedItems))
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT amount_minor FROM payment_attempts WHERE id=$1`, attempt).Scan(&attemptAmount))
	require.Equal(t, attemptAmount, signedItems)
	require.Equal(t, 115, signedItems)

	// Merchant entitlement: collected cash is upfront + first principal (fee
	// excluded), payable stays gross, and the commission is the fee on gross.
	require.Len(t, fc.calls, 1)
	entitlement := fc.calls[0]
	require.Equal(t, int64(110), entitlement.CollectedCashAmountMinor)
	require.Equal(t, int64(100), entitlement.ReceivableAmountMinor)
	require.Equal(t, int64(210), entitlement.MerchantPayableAmountMinor)
	require.Equal(t, int64(21), entitlement.MerchantTransactionFeeAmountMinor)
	require.Equal(t, "intent-first", entitlement.CollectedCashPaymentIntentID)

	var (
		gross, commissionAmount, net, settlementAmount int
		quoteCount                                     int
	)
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT gross_purchase_amount_minor, commission_amount_minor FROM merchant_commissions WHERE contract_id=$1`, f.contract).Scan(&gross, &commissionAmount))
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT net_settlement_amount_minor FROM merchant_settlement_plans WHERE contract_id=$1`, f.contract).Scan(&net))
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT SUM(i.amount_minor)::bigint FROM merchant_settlement_installments i JOIN merchant_settlement_plans p ON p.id=i.plan_id WHERE p.contract_id=$1`, f.contract).Scan(&settlementAmount))
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT count(*) FROM merchant_commission_quotes WHERE contract_id=$1`, f.contract).Scan(&quoteCount))
	require.Equal(t, 210, gross)
	require.Equal(t, 21, commissionAmount)
	require.Equal(t, 189, net)
	require.Equal(t, 189, settlementAmount)
	require.Equal(t, 1, quoteCount)

	// Replays neither call Financial Core again nor duplicate the schedule.
	require.NoError(t, uc.EnsureMerchantEntitlement(f.ctx, model.ContractID(f.contract)))
	require.Len(t, fc.calls, 1)

	var plans int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT count(*) FROM merchant_settlement_plans WHERE contract_id=$1`, f.contract).Scan(&plans))
	require.Equal(t, 1, plans)

	t.Run("completed settlement survives cancellation saga restart and late refund", func(t *testing.T) {
		verifyCancellationOfCompletedSettlement(t, f, uc, settlementUC, settlementClient, clk)
	})
}

func (c *recordingCheckoutPaymentClient) ReadSettlementDestination(_ context.Context, merchant model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
	return model.SettlementDestinationReference{ID: model.ExternalSettlementDestinationID(uuid.NewSHA1(uuid.NameSpaceOID, []byte("fee-aware-fixture:"+merchant.String()))), Version: 1, ObservedAt: c.recognizedAt}, nil
}

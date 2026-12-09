//go:build e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	checkoutv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
	"github.com/parstis/bnpl-backend/test/support/merchanttermsfixture"
)

const (
	confirmSagaTestAmountMinor = uint64(10_000_000)
	confirmSagaReturnDest      = "e2e-return"
)

type confirmSagaSeed struct {
	ExternalMerchantID model.ExternalMerchantID
	ExternalOutletID   model.ExternalOutletID
	ExternalCustomerID model.ExternalCustomerID
	CustomerID         model.CustomerID
	Session            model.CheckoutSession
}

func seedMerchantFundingCheckout(
	t *testing.T,
	h *confirmSagaHarness,
	externalCustomerID model.ExternalCustomerID,
) confirmSagaSeed {
	t.Helper()

	customerID := insertCustomerProfile(t, externalCustomerID, model.ActiveCustomerStatus)
	insertCreditAccount(t, customerID, 90_000_000)
	insertCheckoutPolicyV2Assignment(t, externalCustomerID)

	merchantID := model.ExternalMerchantID(uuid.New())
	outletID := model.ExternalOutletID(uuid.New())
	_, outletProfileID := insertMerchantOutletStack(
		t,
		merchantID,
		outletID,
		confirmSagaReturnDest,
	)

	out, err := h.CheckoutSession.CreatePartner(h.ctx, checkoutsessionuc.CreatePartnerInput{
		CheckoutSessionRequest: checkoutsessionuc.CheckoutSessionRequest{
			ExternalMerchantID:   merchantID,
			ExternalOutletID:     outletID,
			MerchantOrderID:      "order-" + uuid.NewString(),
			IdempotencyKey:       "idem-" + uuid.NewString(),
			CustomerReference:    "cust-ref",
			ReturnDestination:    confirmSagaReturnDest,
			MerchantState:        "state",
			RequestedAmountMinor: confirmSagaTestAmountMinor,
			Currency:             model.IRRCurrency,
		},
		CustomerPhone:      "+989121111111",
		PurchaseChannel:    model.OnlinePurchaseChannel,
		MerchantTerminalID: insertOnlineCheckoutTerminal(t, merchantID, outletProfileID),
	})
	require.NoError(t, err)
	require.Nil(t, out.Session.DecisionID, "merchant Create only binds the customer")
	selected, err := h.CheckoutSession.SelectSelection(h.ctx, checkoutsessionuc.SelectSelectionInput{
		Token:                        out.Session.PublicToken,
		CreditKind:                   model.PayInInstallmentsCreditKind,
		ExpectedEvaluationGeneration: out.Session.EvaluationGeneration,
	})
	require.NoError(t, err)
	require.Equal(t, checkoutsessionuc.ApprovedOfferOutcome, selected.Offer.Outcome)

	session := h.querySession(out.Session.ID)
	require.NotNil(t, session.DecisionID)

	decision := queryDecisionByID(t, *session.DecisionID)
	require.Equal(t, "checkout_contract_approval", decision.PolicyID)
	require.Equal(t, "v2", decision.PolicyVersion, "policy assignment must select merchant-funding checkout policy")

	return confirmSagaSeed{
		ExternalMerchantID: merchantID,
		ExternalOutletID:   outletID,
		ExternalCustomerID: externalCustomerID,
		CustomerID:         customerID,
		Session:            session,
	}
}

func insertCreditAccount(t *testing.T, customerID model.CustomerID, limitMinor uint64) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := testDB.Exec(ctx, `
		INSERT INTO bnpl.credit_accounts (
			customer_id, limit_amount_minor, exposure_amount_minor, currency,
			status, effective_from, created_at, updated_at
		) VALUES ($1, $2, 0, 'IRR', 'active', timestamptz '2020-01-01T00:00:00Z', now(), now())
	`, customerID, limitMinor)
	require.NoError(t, err)
}

func seedInitialPaymentCheckout(
	t *testing.T,
	h *confirmSagaHarness,
	externalCustomerID model.ExternalCustomerID,
) confirmSagaSeed {
	t.Helper()

	customerID := insertCustomerProfile(t, externalCustomerID, model.ActiveCustomerStatus)
	// A v1 first installment is payable at checkout, but full financing
	// still requires enough credit for the entire purchase.
	insertCreditAccount(t, customerID, 90_000_000)

	merchantID := model.ExternalMerchantID(uuid.New())
	outletID := model.ExternalOutletID(uuid.New())
	merchantProfileID, outletProfileID := insertMerchantOutletStack(
		t,
		merchantID,
		outletID,
		confirmSagaReturnDest,
	)

	h.clock.Time = seedInitialPaymentMerchantTerms(t, h.ctx, merchantProfileID)
	policyID := seedInitialPaymentManagedPolicy(t, h, merchantProfileID)

	out, err := h.CheckoutSession.CreatePartner(h.ctx, checkoutsessionuc.CreatePartnerInput{
		CheckoutSessionRequest: checkoutsessionuc.CheckoutSessionRequest{
			ExternalMerchantID:   merchantID,
			ExternalOutletID:     outletID,
			MerchantOrderID:      "order-" + uuid.NewString(),
			IdempotencyKey:       "idem-" + uuid.NewString(),
			CustomerReference:    "cust-ref",
			ReturnDestination:    confirmSagaReturnDest,
			MerchantState:        "state",
			RequestedAmountMinor: confirmSagaTestAmountMinor,
			Currency:             model.IRRCurrency,
		},
		CustomerPhone:      "+989121111111",
		PurchaseChannel:    model.OnlinePurchaseChannel,
		MerchantTerminalID: insertOnlineCheckoutTerminal(t, merchantID, outletProfileID),
	})
	require.NoError(t, err)
	require.Nil(t, out.Session.DecisionID, "merchant Create only binds the customer")
	selected, err := h.CheckoutSession.SelectSelection(h.ctx, checkoutsessionuc.SelectSelectionInput{
		Token:                        out.Session.PublicToken,
		CreditKind:                   model.PayInInstallmentsCreditKind,
		ExpectedEvaluationGeneration: out.Session.EvaluationGeneration,
	})
	require.NoError(t, err)
	require.Equal(t, checkoutsessionuc.ApprovedOfferOutcome, selected.Offer.Outcome)
	require.Zero(t, selected.Offer.RequiredDownPaymentAmountMinor, "full financing forbids a cash top-up")
	require.Positive(t, selected.Offer.PayableNowAmountMinor, "v1 policy requires the first installment at checkout")

	session := h.querySession(out.Session.ID)
	require.NotNil(t, session.DecisionID)

	decision := queryDecisionByID(t, *session.DecisionID)
	require.Equal(t, policyID, decision.PolicyID)
	require.Equal(t, "1", decision.PolicyVersion)
	require.Equal(t, "pay_in_4_upfront", selected.Offer.FinancingPlan.Code)
	require.True(t, selected.Offer.FinancingPlan.InitialPaymentRequired)

	return confirmSagaSeed{
		ExternalMerchantID: merchantID,
		ExternalOutletID:   outletID,
		ExternalCustomerID: externalCustomerID,
		CustomerID:         customerID,
		Session:            session,
	}
}

// seedInitialPaymentManagedPolicy publishes an explicit synthetic managed
// version scoped to this merchant. The text-ID legacy registry is deliberately
// not used for revalidating a newly created frozen full-financing Decision.
func seedInitialPaymentManagedPolicy(
	t *testing.T,
	h *confirmSagaHarness,
	merchant model.MerchantProfileID,
) string {
	t.Helper()

	terms := checkoutv1.New().Terms()
	raw, err := json.Marshal(configuredcheckout.Configuration{
		CreditKind:                  model.PayInInstallmentsCreditKind,
		FinancingPlanCodes:          []string{"pay_in_4_upfront"},
		DecisionTTLSeconds:          uint(terms.DecisionTTL / time.Second),
		InitialPaymentWindowSeconds: uint(terms.FirstInstallmentPaymentWindow / time.Second),
		MaxFinancedAmountMinor:      terms.MaxFinancedAmountMinor,
		GracePeriodDays:             terms.Repayment.GracePeriodDays,
		ReminderLeadDays:            terms.Repayment.Reminder.LeadDays,
	})
	require.NoError(t, err)

	policyID := uuid.NewString()
	require.NoError(t, h.managedStore.Add(managedpolicyfixture.Candidate{
		Family:        configuredcheckout.FamilyCode,
		PolicyID:      policyID,
		Version:       "1",
		Scope:         "merchant_profile",
		SubjectID:     merchant.String(),
		Configuration: raw,
	}))

	return policyID
}

// seedInitialPaymentMerchantTerms authorizes the catalog plan used by the
// managed v1 fixture. It returns the signing transaction's clock so the
// canary uses one fixed effective instant throughout, never future consent.
func seedInitialPaymentMerchantTerms(
	t *testing.T,
	ctx context.Context,
	merchant model.MerchantProfileID,
) time.Time {
	t.Helper()

	tx, err := testDB.Begin(ctx)
	require.NoError(t, err)
	defer func() {
		if err := tx.Rollback(context.WithoutCancel(ctx)); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Errorf("rollback E2E fixture transaction: %v", err)
		}
	}()

	_, err = tx.Exec(ctx, `SET LOCAL search_path TO bnpl, pg_temp`)
	require.NoError(t, err)

	_, err = tx.Exec(ctx, agreementfixture.SeedTemplateSQL)
	require.NoError(t, err)

	var plan model.FinancingPlan
	var version model.FinancingPlanVersion
	var at time.Time
	err = tx.QueryRow(ctx, `
		SELECT p.id, p.code, v.id, v.version, v.installment_count,
		       v.initial_payment_required, v.schedule, CURRENT_TIMESTAMP
		FROM financing_plans p
		JOIN financing_plan_versions v ON v.plan_id = p.id AND v.version = p.current_version
		WHERE p.code = 'pay_in_4_upfront' AND v.published_at IS NOT NULL
	`).Scan(
		&plan.ID,
		&plan.Code,
		&version.ID,
		&version.Version,
		&version.InstallmentCount,
		&version.InitialPaymentRequired,
		&version.ScheduleJSON,
		&at,
	)
	require.NoError(t, err)
	version.PlanID = plan.ID
	require.True(t, version.InitialPaymentRequired)

	_, err = tx.Exec(
		ctx,
		`INSERT INTO merchant_financing_eligibilities
		    (merchant_profile_id, financing_plan_id, financing_plan_version_id, status, decided_at)
		  VALUES ($1, $2, $3, 'approved', CURRENT_TIMESTAMP)`,
		merchant,
		plan.ID,
		version.ID,
	)
	require.NoError(t, err)

	_, err = tx.Exec(ctx, `INSERT INTO merchant_purchase_channel_eligibilities
		(merchant_profile_id, channel, status, decided_at)
		VALUES ($1, 'online', 'approved', CURRENT_TIMESTAMP)`, merchant)
	require.NoError(t, err)

	terms := merchanttermsfixture.TermsJSON(
		model.IRRCurrency,
		merchanttermsfixture.Row(plan, version, model.OnlinePurchaseChannel),
	)
	_, err = tx.Exec(ctx, agreementfixture.InsertTypedMerchantAgreementSQL, merchant, uuid.New(), terms)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))

	return at.UTC().Add(time.Second)
}

func insertCheckoutPolicyV2Assignment(t *testing.T, externalCustomerID model.ExternalCustomerID) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// valid_from must precede the confirm-saga harness fixed clock (2026-10-18),
	// not PostgreSQL wall-clock now(), or GetActive misses the row.
	_, err := testDB.Exec(ctx, `
		INSERT INTO bnpl.policy_assignments (
			id, subject_type, subject_id, policy_family, policy_id, policy_version,
			reason, source, valid_from, created_by, created_at, updated_at
		) VALUES (
			$1, 'customer', $2, 'checkout', 'checkout_contract_approval', 'v2',
			'e2e_trusted', 'manual', timestamptz '2020-01-01T00:00:00Z', 'e2e',
			timestamptz '2020-01-01T00:00:00Z', timestamptz '2020-01-01T00:00:00Z'
		)
	`, uuid.New(), externalCustomerID.String())
	require.NoError(t, err)
}

func insertMerchantOutletStack(
	t *testing.T,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	returnDestination string,
) (model.MerchantProfileID, model.MerchantOutletID) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var merchantProfileIDStr string
	require.NoError(t, testDB.QueryRow(ctx, `
		INSERT INTO bnpl.merchant_profiles (
			external_merchant_id, display_name, status, risk_tier, max_tenure_months, jurisdiction,
			funding_models, settlement_models, currencies, max_amount_minor, currency
		) VALUES (
			$1, 'e2e-merchant', 'active', 'low', 12, 'IR',
			'["platform_funded"]', '["direct"]', '["IRR"]', 2000000000, 'IRR'
		) RETURNING id
	`, merchantID).Scan(&merchantProfileIDStr))
	merchantProfileID := model.MerchantProfileID(uuid.MustParse(merchantProfileIDStr))

	var outletProfileIDStr string
	require.NoError(t, testDB.QueryRow(ctx, `
		INSERT INTO bnpl.merchant_outlets (
			merchant_profile_id, external_merchant_id, external_outlet_id, status, presences,
			jurisdiction
		) VALUES (
			$1, $2, $3, 'active', '["VIRTUAL"]', 'IR'
		) RETURNING id
	`, merchantProfileID, merchantID, outletID).Scan(&outletProfileIDStr))
	outletProfileID := model.MerchantOutletID(uuid.MustParse(outletProfileIDStr))

	_, err := testDB.Exec(ctx, `
		INSERT INTO bnpl.merchant_return_destinations (
			merchant_outlet_id, external_merchant_id, destination_name, return_url, enabled, created_at, updated_at
		) VALUES ($1, $2, $3, 'https://merchant.example/return', true, now(), now())
	`, outletProfileID, merchantID, returnDestination)
	require.NoError(t, err)

	return merchantProfileID, outletProfileID
}

func insertOnlineCheckoutTerminal(
	t *testing.T,
	merchant model.ExternalMerchantID,
	outlet model.MerchantOutletID,
) model.MerchantTerminalID {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var id model.MerchantTerminalID
	err := testDB.QueryRow(ctx, `
		INSERT INTO bnpl.merchant_terminals (external_merchant_id, merchant_outlet_id, terminal_id, channel, status)
		VALUES ($1, $2, 100001, 'online', 'active') RETURNING id
	`, merchant, outlet).Scan(&id)
	require.NoError(t, err)

	return id
}

func confirmInputForSeed(seed confirmSagaSeed) checkoutsessionuc.ConfirmInput {
	return checkoutsessionuc.ConfirmInput{
		CheckoutSessionID:    seed.Session.ID,
		ExternalCustomerID:   seed.ExternalCustomerID,
		TenantID:             model.TenantID(uuid.New()),
		ContextID:            model.ContextID(uuid.New()),
		EvaluationGeneration: seed.Session.EvaluationGeneration,
	}
}

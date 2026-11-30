//go:build e2e

package e2e_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

const (
	confirmSagaTestAmountMinor = uint64(10_000_000)
	confirmSagaReturnDest      = "e2e-return"
)

type confirmSagaSeed struct {
	ExternalMerchantID    model.ExternalMerchantID
	ExternalOutletID model.ExternalOutletID
	ExternalCustomerID    model.ExternalCustomerID
	CustomerID            model.CustomerID
	Session               model.CheckoutSession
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
	merchantProfileID, outletProfileID := insertMerchantOutletStack(
		t,
		merchantID,
		outletID,
		confirmSagaReturnDest,
	)

	_ = merchantProfileID
	_ = outletProfileID

	out, err := h.CheckoutSession.CreatePartner(h.ctx, checkoutsessionuc.CreatePartnerInput{
		CheckoutSessionRequest: checkoutsessionuc.CheckoutSessionRequest{
			ExternalMerchantID:    merchantID,
			ExternalOutletID: outletID,
			MerchantOrderID:       "order-" + uuid.NewString(),
			IdempotencyKey:        "idem-" + uuid.NewString(),
			CustomerReference:     "cust-ref",
			ReturnDestination:     confirmSagaReturnDest,
			MerchantState:         "state",
			RequestedAmountMinor:  confirmSagaTestAmountMinor,
			Currency:              model.IRRCurrency,
		},
		CustomerPhone: "+989121111111",
	})
	require.NoError(t, err)
	require.NotNil(t, out.Offer)
	require.Equal(t, checkoutsessionuc.ApprovedOfferOutcome, out.Offer.Outcome)

	session := h.querySession(out.Session.ID)
	require.NotNil(t, session.DecisionID)

	decision := queryDecisionByID(t, *session.DecisionID)
	require.Equal(t, "checkout_contract_approval", decision.PolicyID)
	require.Equal(t, "v2", decision.PolicyVersion, "policy assignment must select merchant-funding checkout policy")

	return confirmSagaSeed{
		ExternalMerchantID:    merchantID,
		ExternalOutletID: outletID,
		ExternalCustomerID:    externalCustomerID,
		CustomerID:            customerID,
		Session:               session,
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
		) VALUES ($1, $2, 0, 'IRR', 'active', now(), now(), now())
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
	// Partial credit forces v1 upfront cash so RequiredDownPaymentAmountMinor > 0
	// and CheckoutFirstInstallment payment is exercised.
	insertCreditAccount(t, customerID, confirmSagaTestAmountMinor/2)
	insertCheckoutPolicyV1Assignment(t, externalCustomerID)

	merchantID := model.ExternalMerchantID(uuid.New())
	outletID := model.ExternalOutletID(uuid.New())
	merchantProfileID, outletProfileID := insertMerchantOutletStack(
		t,
		merchantID,
		outletID,
		confirmSagaReturnDest,
	)

	_ = merchantProfileID
	_ = outletProfileID

	out, err := h.CheckoutSession.CreatePartner(h.ctx, checkoutsessionuc.CreatePartnerInput{
		CheckoutSessionRequest: checkoutsessionuc.CheckoutSessionRequest{
			ExternalMerchantID:    merchantID,
			ExternalOutletID: outletID,
			MerchantOrderID:       "order-" + uuid.NewString(),
			IdempotencyKey:        "idem-" + uuid.NewString(),
			CustomerReference:     "cust-ref",
			ReturnDestination:     confirmSagaReturnDest,
			MerchantState:         "state",
			RequestedAmountMinor:  confirmSagaTestAmountMinor,
			Currency:              model.IRRCurrency,
		},
		CustomerPhone: "+989121111111",
	})
	require.NoError(t, err)
	require.NotNil(t, out.Offer)
	require.Equal(t, checkoutsessionuc.ApprovedOfferOutcome, out.Offer.Outcome)
	require.Greater(t, out.Offer.RequiredDownPaymentAmountMinor, uint64(0), "v1 policy requires upfront initial payment")

	session := h.querySession(out.Session.ID)
	require.NotNil(t, session.DecisionID)

	decision := queryDecisionByID(t, *session.DecisionID)
	require.Equal(t, "checkout_contract_approval", decision.PolicyID)
	require.Equal(t, "v1", decision.PolicyVersion)

	return confirmSagaSeed{
		ExternalMerchantID:    merchantID,
		ExternalOutletID: outletID,
		ExternalCustomerID:    externalCustomerID,
		CustomerID:            customerID,
		Session:               session,
	}
}

func insertCheckoutPolicyV1Assignment(t *testing.T, externalCustomerID model.ExternalCustomerID) {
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
			$1, 'customer', $2, 'checkout', 'checkout_contract_approval', 'v1',
			'e2e_trusted', 'manual', timestamptz '2020-01-01T00:00:00Z', 'e2e',
			timestamptz '2020-01-01T00:00:00Z', timestamptz '2020-01-01T00:00:00Z'
		)
	`, uuid.New(), externalCustomerID.String())
	require.NoError(t, err)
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
			jurisdiction, offer_preparation_mode
		) VALUES (
			$1, $2, $3, 'active', '["VIRTUAL"]', 'IR', 'on_create'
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

func confirmInputForSeed(seed confirmSagaSeed) checkoutsessionuc.ConfirmInput {
	return checkoutsessionuc.ConfirmInput{
		CheckoutSessionID:    seed.Session.ID,
		ExternalCustomerID:   seed.ExternalCustomerID,
		TenantID:             model.TenantID(uuid.New()),
		ContextID:            model.ContextID(uuid.New()),
		EvaluationGeneration: seed.Session.EvaluationGeneration,
	}
}

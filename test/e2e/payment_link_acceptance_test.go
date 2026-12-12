//go:build e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	cachenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/cache/noop"
	tracenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/trace/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutsessionrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/paymentlinkrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	resti18n "github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n/builtin"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	checkoutv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
	checkoutv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v3"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantuc"
)

type activePaymentLinkPresence struct {
	ref extmerchant.PresenceRef
}

func (p activePaymentLinkPresence) GetPresence(
	_ context.Context,
	merchant model.ExternalMerchantID,
	presence model.ExternalMerchantPresenceID,
) (extmerchant.PresenceRef, error) {
	if merchant != p.ref.MerchantID || presence != p.ref.PresenceID {
		return extmerchant.PresenceRef{}, extmerchant.ErrReferenceNotFound
	}

	return p.ref, nil
}

type paymentLinkAcceptanceRequest struct {
	method string
	path   string
	body   string
	auth   map[string]string
	status int
}

type paymentLinkAcceptanceData struct {
	Token                string                               `json:"checkout_session_token"`
	Status               model.CheckoutSessionStatus          `json:"status"`
	Channel              model.PurchaseChannel                `json:"purchase_channel"`
	EvaluationGeneration int                                  `json:"evaluation_generation"`
	PaymentRequired      bool                                 `json:"payment_required"`
	RedirectURL          string                               `json:"redirect_url"`
	Offer                *checkoutsessionrs.HostedOfferSchema `json:"offer"`
}

func callPaymentLinkAcceptance(t *testing.T, engine *gin.Engine, input paymentLinkAcceptanceRequest) paymentLinkAcceptanceData {
	t.Helper()

	req := httptest.NewRequest(input.method, input.path, strings.NewReader(input.body))
	req.Header.Set("Content-Type", "application/json")
	for name, value := range input.auth {
		req.Header.Set(name, value)
	}

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	require.Equal(t, input.status, rec.Code, rec.Body.String())
	if rec.Code >= http.StatusBadRequest {
		return paymentLinkAcceptanceData{}
	}

	var out struct {
		Data paymentLinkAcceptanceData `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out.Data
}

func TestE2E_PaymentLink_AuthenticatedContinuationCompletesAutomatically(t *testing.T) {
	t.Run("installments", func(t *testing.T) {
		testPaymentLinkContinuation(t, initialPaymentPlanCode, checkoutv1.New().Terms(), true)
	})
	t.Run("monthly", func(t *testing.T) {
		testPaymentLinkContinuation(t, "pay_next_month", checkoutv3.New().Terms(), false)
	})
}

func testPaymentLinkContinuation(t *testing.T, planCode string, terms checkout.Terms, upfront bool) {
	t.Helper()

	resetDatabase(t)

	merchant := model.ExternalMerchantID(uuid.New())
	outlet := model.ExternalOutletID(uuid.New())
	presence := activePaymentLinkPresence{ref: extmerchant.PresenceRef{
		MerchantID:       merchant,
		OutletID:         outlet,
		PresenceID:       model.ExternalMerchantPresenceID(uuid.New()),
		Kind:             model.OutletPresenceVirtual,
		Status:           extmerchant.OperationalStatusActive,
		AggregateVersion: 1,
		DisplayName:      "Synthetic online storefront",
	}}
	customer := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{externalCustomerID: customer, presenceClient: presence})
	customerID := insertCustomerProfile(t, customer, model.ActiveCustomerStatus)
	merchantProfile, _ := insertMerchantOutletStack(t, merchant, outlet, confirmSagaReturnDest)
	h.clock.Time = seedCheckoutMerchantTermsForChannel(
		t,
		h.ctx,
		merchantProfile,
		planCode,
		model.PaymentLinkPurchaseChannel,
	)
	seedManagedCheckoutPolicy(t, h, merchantProfile, planCode, terms)
	var creditAccount model.CreditAccountID
	credit := testDB.QueryRow(h.ctx, `
		INSERT INTO bnpl.credit_accounts (customer_id, credit_kind, currency, status, effective_from, limit_amount_minor)
		VALUES ($1, $2, 'IRR', 'active', $3, 90000000)
		RETURNING id
	`, customerID, terms.CreditKind, h.clock.Now().Add(-time.Hour))
	require.NoError(t, credit.Scan(&creditAccount))

	root, err := repositoryRoot()
	require.NoError(t, err)
	cfg, err := config.Load(filepath.Join(root, "configs/runtime.yaml"))
	require.NoError(t, err)
	// Local synthetic route exercise, not a deployment rate-limit check.
	require.False(t, cfg.Usecases.MerchantPaymentLink.ResolveRateLimit.Enabled)
	links, err := cfg.NewMerchantPaymentLinkUseCase(
		h.pool,
		h.repos.MerchantProfile,
		h.repos.MerchantOutlet,
		h.repos.MerchantPresence,
		h.repos.MerchantPaymentLink,
		presence,
		h.clock,
		cachenoop.New(),
	)
	require.NoError(t, err)
	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	issued, err := links.Create(h.ctx, merchantpaymentlinkuc.CreateInput{
		ExternalMerchantID: merchant,
		ExternalOutletID:   outlet,
		ExternalPresenceID: presence.ref.PresenceID,
		OutletScope:        scope,
		IdempotencyKey:     fixtureNationalCode(customer) + "-link",
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, issued.Version)

	language, err := builtin.New(resti18n.LocaleENUS)
	require.NoError(t, err)
	engine := gin.New()
	engine.Use(
		middleware.TraceID(tracenoop.New()),
		middleware.Language(language, resti18n.LocaleENUS),
		func(c *gin.Context) {
			c.Next()
			if c.Writer.Status() >= http.StatusInternalServerError {
				t.Logf("synthetic Payment Link HTTP %s: %v", c.Request.Method, c.Errors)
			}
		},
	)
	api := engine.Group("/api/v1")
	paymentlinkrs.RegisterPublic(api, links, paymentlinkrs.RegisterOptions{})
	paymentlinkrs.RegisterCustomer(api.Group("", middleware.AuthContext().Attach()), links, h.CheckoutSession, paymentlinkrs.RegisterOptions{})
	base := "/api/v1/payment/links/"
	callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: base + issued.PublicToken, status: http.StatusOK,
	})

	auth := authHeaders(
		model.SubjectID(externalSubjectIDForCustomer(t, customerID).UUID()),
		permission.CheckoutSessionsReadSelf.Code,
		permission.CheckoutSessionsStartSelf.Code,
	)
	auth[header.AuthMobileNumber] = "+989121111111"
	auth["Idempotency-Key"] = "synthetic-payment-link-checkout"
	created := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: base + issued.PublicToken + "/checkout/sessions",
		auth: auth, status: http.StatusCreated,
		body: fmt.Sprintf(`{"requested_amount_minor":%d,"currency":"IRR"}`, confirmSagaTestAmountMinor),
	})
	require.NotEmpty(t, created.Token)
	require.Equal(t, model.PaymentLinkPurchaseChannel, created.Channel)
	path := base + "checkout/sessions/" + created.Token
	callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, status: http.StatusUnauthorized})

	other := insertCustomerProfile(t, newExternalCustomer(t), model.ActiveCustomerStatus)
	foreign := withHeader(auth, header.AuthSubjectID, externalSubjectIDForCustomer(t, other).String())
	callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: path, auth: foreign, status: http.StatusForbidden,
	})

	current := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: path, auth: auth, status: http.StatusOK,
	})
	require.Equal(t, created.Token, current.Token)
	require.Equal(t, model.PaymentLinkPurchaseChannel, current.Channel)

	selected := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPut, path: path + "/selection", auth: auth, status: http.StatusOK,
		body: fmt.Sprintf(`{"credit_kind":%q,"expected_evaluation_generation":%d}`, terms.CreditKind, current.EvaluationGeneration),
	})
	require.NotNil(t, selected.Offer)
	require.Equal(t, checkoutsessionuc.ApprovedOfferOutcome, selected.Offer.Outcome)
	require.Equal(t, terms.CreditKind, selected.Offer.CreditKind)
	require.NotNil(t, selected.Offer.FinancingPlan)
	require.Equal(t, planCode, selected.Offer.FinancingPlan.Code)
	require.Equal(t, upfront, selected.Offer.FinancingPlan.InitialPaymentRequired)
	require.NotNil(t, selected.Offer.PayableNowAmountMinor)
	if upfront {
		require.Positive(t, *selected.Offer.PayableNowAmountMinor)
	} else {
		require.Zero(t, *selected.Offer.PayableNowAmountMinor)
	}

	grace := 10 * time.Minute
	next, err := links.Rotate(h.ctx, merchantpaymentlinkuc.RotateInput{
		ExternalMerchantID: merchant, OutletScope: scope, LinkID: issued.LinkID,
		GracePeriod: &grace, IdempotencyKey: "synthetic-link-rotate",
	})
	require.NoError(t, err)
	require.EqualValues(t, 2, next.Version)

	confirmed := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: path + "/confirm", auth: auth, status: http.StatusOK,
		body: fmt.Sprintf(`{"evaluation_generation":%d}`, selected.EvaluationGeneration),
	})
	require.Equal(t, upfront, confirmed.PaymentRequired)
	if upfront {
		require.NotEmpty(t, confirmed.RedirectURL)
	} else {
		require.Empty(t, confirmed.RedirectURL)
		require.Zero(t, h.fc.committedPaymentCount())
	}

	var sessionID model.CheckoutSessionID
	var source model.MerchantPaymentLinkID
	var version int64
	var terminalAbsent bool
	require.NoError(t, testDB.QueryRow(h.ctx, `
		SELECT s.id, s.merchant_payment_link_id, l.version, s.merchant_terminal_id IS NULL
		FROM bnpl.checkout_sessions s JOIN bnpl.merchant_payment_links l ON l.id=s.merchant_payment_link_id
		WHERE s.public_token=$1
	`, created.Token).Scan(&sessionID, &source, &version, &terminalAbsent))
	require.Equal(t, issued.LinkID, source)
	require.EqualValues(t, 1, version)
	require.True(t, terminalAbsent)

	session := h.querySession(sessionID)
	contract := h.queryContractBySession(session)
	require.Equal(t, creditAccount, contract.CreditAccountID)
	if upfront {
		attempt := h.queryCheckoutPaymentAttempt(contract.ID)
		result := h.processPaymentResult(h.buildCheckoutPaymentProcessInput(attempt, contract, "payment-link-fc-success"))
		require.Equal(t, financialcorepaymentresultuc.ProcessResultPaymentApplied, result.Result)
	}

	finished := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: path, auth: auth, status: http.StatusOK,
	})
	require.Equal(t, model.CompletedCheckoutSessionStatus, finished.Status)
	completed := h.querySession(sessionID)
	require.NotNil(t, completed.CompletionMethod)
	require.Equal(t, model.AutomaticCheckoutCompletionMethod, *completed.CompletionMethod)
	require.Equal(t, model.ActiveContractStatus, h.queryContractBySession(completed).Status)
	require.Equal(t, 1, h.fc.committedEntitlementCount())

	sales := merchantuc.New(h.pool, h.repos.MerchantProfile, nil, h.repos.Contract)
	listed, err := sales.ListSales(h.ctx, merchantuc.ListSalesInput{
		ExternalMerchantID: merchant,
		OutletScope:        scope,
		PurchaseChannel:    model.PaymentLinkPurchaseChannel,
		Mode:               merchantuc.PaginationModePage,
		Offset:             pagination.OffsetRequest{Limit: 10},
	})
	require.NoError(t, err)
	require.Len(t, listed.Sales, 1)
	require.Equal(t, contract.ID, listed.Sales[0].ID)
	require.EqualValues(t, confirmSagaTestAmountMinor, listed.Sales[0].RequestedAmountMinor)
	require.Equal(t, model.AutomaticCheckoutCompletionMethod, listed.Sales[0].CompletionMethod)
}

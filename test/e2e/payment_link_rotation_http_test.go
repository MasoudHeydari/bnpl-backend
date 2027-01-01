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
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantpaymentlinkrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/paymentlinkrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	resti18n "github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n/builtin"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	checkoutv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v3"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

func TestE2E_PaymentLink_RotationHTTPGraceAndExpiry(t *testing.T) {
	resetDatabase(t)

	merchant := model.ExternalMerchantID(uuid.New())
	outlet := model.ExternalOutletID(uuid.New())
	customer := newExternalCustomer(t)
	var subject model.ExternalSubjectID
	resolve := testSubjectResolver(func(_ context.Context, in extcustomer.ResolveBySubjectInput) (extcustomer.ResolveBySubjectOutput, error) {
		require.Equal(t, subject, in.SubjectID)

		return extcustomer.ResolveBySubjectOutput{
			ExternalCustomerID: customer,
			Status:             extcustomer.ActiveStatus,
			NationalCode:       new(fixtureNationalCode(customer)),
		}, nil
	})
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{
		externalCustomerID:      customer,
		customerSubjectResolver: resolve,
	})
	customerID := insertCustomerProfile(t, customer, model.ActiveCustomerStatus)
	subject = externalSubjectIDForCustomer(t, customerID)
	merchantProfile, _ := insertMerchantOutletStack(t, merchant, outlet, confirmSagaReturnDest)
	_, err := testDB.Exec(h.ctx, "UPDATE bnpl.merchant_profiles SET aggregate_version=1, commercial_status='ACTIVE' WHERE id=$1", merchantProfile)
	require.NoError(t, err)
	_, err = testDB.Exec(h.ctx, "UPDATE bnpl.merchant_outlets SET aggregate_version=1, commercial_status='ACTIVE' WHERE external_outlet_id=$1", outlet)
	require.NoError(t, err)
	h.clock.Time = seedCheckoutMerchantTermsForChannel(
		t,
		h.ctx,
		merchantProfile,
		"pay_next_month",
		model.PaymentLinkPurchaseChannel,
	)
	seedManagedCheckoutPolicy(t, h, merchantProfile, "pay_next_month", checkoutv3.New().Terms())
	_, err = testDB.Exec(h.ctx, `
		INSERT INTO bnpl.credit_accounts (customer_id, credit_kind, currency, status, effective_from, limit_amount_minor)
		VALUES ($1, $2, 'IRR', 'active', $3, 90000000)
	`, customerID, checkoutv3.New().Terms().CreditKind, h.clock.Now().Add(-time.Hour))
	require.NoError(t, err)

	root, err := repositoryRoot()
	require.NoError(t, err)
	cfg, err := config.Load(filepath.Join(root, "configs/runtime.yaml"))
	require.NoError(t, err)
	links, err := cfg.NewMerchantPaymentLinkUseCase(
		h.pool,
		h.repos.MerchantProfile,
		h.repos.MerchantOutlet,
		h.repos.MerchantReferenceVersions,
		h.repos.MerchantPaymentLink,
		allowNewCheckoutReference{},
		h.clock,
		cachenoop.New(),
	)
	require.NoError(t, err)
	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	issued, err := links.Create(h.ctx, merchantpaymentlinkuc.CreateInput{
		ExternalMerchantID: merchant,
		ExternalOutletID:   outlet,
		OutletScope:        scope,
		IdempotencyKey:     fixtureNationalCode(customer) + "-rotate-http",
	})
	require.NoError(t, err)

	language, err := builtin.New(resti18n.LocaleENUS)
	require.NoError(t, err)
	engine := gin.New()
	engine.Use(
		middleware.TraceID(tracenoop.New()),
		middleware.Language(language, resti18n.LocaleENUS),
	)
	api := engine.Group("/api/v1")
	paymentlinkrs.RegisterPublic(api, links, paymentlinkrs.RegisterOptions{})
	authed := api.Group("", middleware.AuthContext().Attach())
	paymentlinkrs.RegisterCustomer(authed, links, h.CheckoutSession, paymentlinkrs.RegisterOptions{})
	merchantpaymentlinkrs.RegisterMerchant(authed, links, merchantpaymentlinkrs.RegisterOptions{})

	customerAuth := authHeaders(
		model.SubjectID(subject.UUID()),
		permission.CheckoutSessionsReadSelf.Code,
		permission.CheckoutSessionsStartSelf.Code,
	)
	customerAuth["Idempotency-Key"] = "rotation-http-checkout"
	created := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost,
		path:   "/api/v1/payment-links/" + issued.PublicToken + "/checkout-sessions",
		auth:   customerAuth,
		status: http.StatusCreated,
		body:   fmt.Sprintf(`{"requested_amount_minor":%d,"currency":"IRR"}`, confirmSagaTestAmountMinor),
	})
	require.NotEmpty(t, created.Token)

	merchantAuth := merchantPaymentLinkHTTPAuth(merchant)
	rotated := callMerchantPaymentLinkRotate(t, engine, merchantAuth, issued.LinkID, "rotation-http-grace", `{"grace_period_seconds":1800}`, http.StatusCreated)
	require.NotEmpty(t, rotated.PublicToken)
	require.NotEqual(t, issued.PublicToken, rotated.PublicToken)
	require.NotNil(t, rotated.Retiring)
	require.Equal(t, issued.LinkID, rotated.Retiring.LinkID)
	require.Equal(t, h.clock.Now().UTC().Add(30*time.Minute), rotated.Retiring.ValidUntil.UTC())
	require.False(t, rotated.Replayed)

	// The exact historical link still owns the buyer's checkout; neither a
	// different buyer nor the replacement link may cancel it. A session-only
	// cancellation is authenticated and repeatable on the old nested route.
	customerAuth["Idempotency-Key"] = "rotation-http-cancel-checkout"
	toCancel := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: "/api/v1/payment-links/" + issued.PublicToken + "/checkout-sessions", auth: customerAuth,
		status: http.StatusCreated, body: fmt.Sprintf(`{"requested_amount_minor":%d,"currency":"IRR"}`, confirmSagaTestAmountMinor),
	})
	callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: "/api/v1/payment-links/" + rotated.PublicToken + "/checkout-sessions/" + toCancel.Token + "/cancel", auth: customerAuth,
		status: http.StatusForbidden,
	})
	owned := "/api/v1/payment-links/checkout-sessions/" + toCancel.Token + "/cancel"
	callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: owned, status: http.StatusUnauthorized})
	otherBuyer := authHeaders(model.SubjectID(uuid.New()), permission.CheckoutSessionsStartSelf.Code)
	callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: owned, auth: otherBuyer, status: http.StatusForbidden})
	canceled := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{method: http.MethodPost, path: owned, auth: customerAuth, status: http.StatusOK})
	require.Equal(t, model.CanceledCheckoutSessionStatus, canceled.Status)
	canceled = callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: "/api/v1/payment-links/" + issued.PublicToken + "/checkout-sessions/" + toCancel.Token + "/cancel", auth: customerAuth, status: http.StatusOK,
	})
	require.Equal(t, model.CanceledCheckoutSessionStatus, canceled.Status)

	replayed := callMerchantPaymentLinkRotate(t, engine, merchantAuth, issued.LinkID, "rotation-http-grace", `{"grace_period_seconds":1800}`, http.StatusOK)
	require.True(t, replayed.Replayed)
	require.Equal(t, rotated.PublicToken, replayed.PublicToken)

	callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: "/api/v1/payment-links/" + issued.PublicToken, status: http.StatusOK,
	})

	h.advanceClock(30*time.Minute - time.Second)
	callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: "/api/v1/payment-links/" + issued.PublicToken, status: http.StatusOK,
	})

	h.advanceClock(time.Second)
	callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: "/api/v1/payment-links/" + issued.PublicToken, status: http.StatusNotFound,
	})
	expiredCreate := customerAuth
	expiredCreate["Idempotency-Key"] = "rotation-http-checkout-after-expiry"
	callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost,
		path:   "/api/v1/payment-links/" + issued.PublicToken + "/checkout-sessions",
		auth:   expiredCreate,
		status: http.StatusNotFound,
		body:   fmt.Sprintf(`{"requested_amount_minor":%d,"currency":"IRR"}`, confirmSagaTestAmountMinor),
	})

	path := "/api/v1/payment-links/" + issued.PublicToken + "/checkout-sessions/" + created.Token
	continued := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: path, auth: customerAuth, status: http.StatusOK,
	})
	require.Equal(t, created.Token, continued.Token)
	require.False(t, continued.Status == model.CompletedCheckoutSessionStatus)

	callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost,
		path:   path + "/confirm",
		auth:   customerAuth,
		status: http.StatusForbidden,
		body:   fmt.Sprintf(`{"expected_evaluation_generation":%d}`, continued.EvaluationGeneration),
	})
}

func TestE2E_PaymentLink_ConfirmedCheckoutSurvivesTokenExpiry(t *testing.T) {
	resetDatabase(t)

	merchant := model.ExternalMerchantID(uuid.New())
	outlet := model.ExternalOutletID(uuid.New())
	customer := newExternalCustomer(t)
	var subject model.ExternalSubjectID
	resolve := testSubjectResolver(func(_ context.Context, in extcustomer.ResolveBySubjectInput) (extcustomer.ResolveBySubjectOutput, error) {
		require.Equal(t, subject, in.SubjectID)

		return extcustomer.ResolveBySubjectOutput{
			ExternalCustomerID: customer,
			Status:             extcustomer.ActiveStatus,
			NationalCode:       new(fixtureNationalCode(customer)),
		}, nil
	})
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{
		externalCustomerID:      customer,
		customerSubjectResolver: resolve,
	})
	customerID := insertCustomerProfile(t, customer, model.ActiveCustomerStatus)
	subject = externalSubjectIDForCustomer(t, customerID)
	merchantProfile, _ := insertMerchantOutletStack(t, merchant, outlet, confirmSagaReturnDest)
	_, err := testDB.Exec(h.ctx, "UPDATE bnpl.merchant_profiles SET aggregate_version=1, commercial_status='ACTIVE' WHERE id=$1", merchantProfile)
	require.NoError(t, err)
	_, err = testDB.Exec(h.ctx, "UPDATE bnpl.merchant_outlets SET aggregate_version=1, commercial_status='ACTIVE' WHERE external_outlet_id=$1", outlet)
	require.NoError(t, err)
	h.clock.Time = seedCheckoutMerchantTermsForChannel(
		t,
		h.ctx,
		merchantProfile,
		"pay_next_month",
		model.PaymentLinkPurchaseChannel,
	)
	seedManagedCheckoutPolicy(t, h, merchantProfile, "pay_next_month", checkoutv3.New().Terms())
	_, err = testDB.Exec(h.ctx, `
		INSERT INTO bnpl.credit_accounts (customer_id, credit_kind, currency, status, effective_from, limit_amount_minor)
		VALUES ($1, $2, 'IRR', 'active', $3, 90000000)
	`, customerID, checkoutv3.New().Terms().CreditKind, h.clock.Now().Add(-time.Hour))
	require.NoError(t, err)

	root, err := repositoryRoot()
	require.NoError(t, err)
	cfg, err := config.Load(filepath.Join(root, "configs/runtime.yaml"))
	require.NoError(t, err)
	links, err := cfg.NewMerchantPaymentLinkUseCase(
		h.pool,
		h.repos.MerchantProfile,
		h.repos.MerchantOutlet,
		h.repos.MerchantReferenceVersions,
		h.repos.MerchantPaymentLink,
		allowNewCheckoutReference{},
		h.clock,
		cachenoop.New(),
	)
	require.NoError(t, err)
	issued, err := links.Create(h.ctx, merchantpaymentlinkuc.CreateInput{
		ExternalMerchantID: merchant,
		ExternalOutletID:   outlet,
		OutletScope:        model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		IdempotencyKey:     fixtureNationalCode(customer) + "-recover-http",
	})
	require.NoError(t, err)

	language, err := builtin.New(resti18n.LocaleENUS)
	require.NoError(t, err)
	engine := gin.New()
	engine.Use(
		middleware.TraceID(tracenoop.New()),
		middleware.Language(language, resti18n.LocaleENUS),
	)
	api := engine.Group("/api/v1")
	paymentlinkrs.RegisterPublic(api, links, paymentlinkrs.RegisterOptions{})
	authed := api.Group("", middleware.AuthContext().Attach())
	paymentlinkrs.RegisterCustomer(authed, links, h.CheckoutSession, paymentlinkrs.RegisterOptions{})
	merchantpaymentlinkrs.RegisterMerchant(authed, links, merchantpaymentlinkrs.RegisterOptions{})

	customerAuth := authHeaders(
		model.SubjectID(subject.UUID()),
		permission.CheckoutSessionsReadSelf.Code,
		permission.CheckoutSessionsStartSelf.Code,
	)
	customerAuth["Idempotency-Key"] = "rotation-http-recover-checkout"
	created := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost,
		path:   "/api/v1/payment-links/" + issued.PublicToken + "/checkout-sessions",
		auth:   customerAuth,
		status: http.StatusCreated,
		body:   fmt.Sprintf(`{"requested_amount_minor":%d,"currency":"IRR"}`, confirmSagaTestAmountMinor),
	})
	path := "/api/v1/payment-links/" + issued.PublicToken + "/checkout-sessions/" + created.Token
	current := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: path, auth: customerAuth, status: http.StatusOK,
	})
	selected := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPut, path: path + "/selection", auth: customerAuth, status: http.StatusOK,
		body: fmt.Sprintf(`{"credit_kind":%q,"expected_evaluation_generation":%d}`, checkoutv3.New().Terms().CreditKind, current.EvaluationGeneration),
	})
	require.NotNil(t, selected.Offer)

	merchantAuth := merchantPaymentLinkHTTPAuth(merchant)
	rotated := callMerchantPaymentLinkRotate(t, engine, merchantAuth, issued.LinkID, "rotation-http-recover", `{"grace_period_seconds":600}`, http.StatusCreated)
	require.NotNil(t, rotated.Retiring)

	confirmed := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: path + "/confirm", auth: customerAuth, status: http.StatusOK,
		body: fmt.Sprintf(`{"expected_evaluation_generation":%d}`, selected.EvaluationGeneration),
	})
	require.Equal(t, model.CompletedCheckoutSessionStatus, confirmed.Status)

	h.advanceClock(10*time.Minute + time.Second)
	callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: "/api/v1/payment-links/" + issued.PublicToken, status: http.StatusNotFound,
	})
	recovered := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodGet, path: path, auth: customerAuth, status: http.StatusOK,
	})
	require.Equal(t, model.CompletedCheckoutSessionStatus, recovered.Status)
	replay := callPaymentLinkAcceptance(t, engine, paymentLinkAcceptanceRequest{
		method: http.MethodPost, path: path + "/confirm", auth: customerAuth, status: http.StatusOK,
		body: fmt.Sprintf(`{"expected_evaluation_generation":%d}`, selected.EvaluationGeneration),
	})
	require.Equal(t, model.CompletedCheckoutSessionStatus, replay.Status)
	require.Equal(t, 1, h.fc.committedEntitlementCount())
}

type merchantPaymentLinkRotateData struct {
	PublicToken string `json:"payment_link_token"`
	Replayed    bool   `json:"replayed"`
	Retiring    *struct {
		LinkID     model.MerchantPaymentLinkID `json:"id"`
		Version    int64                       `json:"version"`
		ValidUntil time.Time                   `json:"valid_until"`
	} `json:"retiring_payment_link"`
}

func merchantPaymentLinkHTTPAuth(merchant model.ExternalMerchantID) map[string]string {
	headers := authHeaders(model.SubjectID(uuid.New()), permission.MerchantPaymentLinksManageMerchant.Code)
	headers[header.AuthMerchantID] = merchant.String()
	headers[header.AuthOutletScope] = string(model.AllMerchantOutlets)
	headers[header.AuthOutletIDs] = "[]"

	return headers
}

func callMerchantPaymentLinkRotate(
	t *testing.T,
	engine *gin.Engine,
	auth map[string]string,
	linkID model.MerchantPaymentLinkID,
	key string,
	body string,
	status int,
) merchantPaymentLinkRotateData {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/merchant/payment-links/"+linkID.String()+"/rotate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for name, value := range auth {
		req.Header.Set(name, value)
	}
	req.Header.Set(header.IdempotencyKey, key)

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	require.Equal(t, status, rec.Code, rec.Body.String())

	var out struct {
		Data merchantPaymentLinkRotateData `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))

	return out.Data
}

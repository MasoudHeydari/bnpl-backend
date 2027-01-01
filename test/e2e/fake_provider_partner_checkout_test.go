//go:build e2e && development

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

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutprojection"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutsessionrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantterminalrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type fakePartnerMerchantFixture struct {
	ctx       context.Context
	db        *pgxpool.Pool
	app       *bootstrap.App
	engine    *gin.Engine
	onboarded fakeProviderMerchant
	customer  fakeProviderCheckoutCustomer
}

type fakePartnerHostedFixture struct {
	token      string
	path       string
	orderID    string
	generation int
	headers    map[string]string
}

func TestE2E_FakeProviderPartnerCheckoutRequiresCommercialTerms(t *testing.T) {
	merchant := prepareFakePartnerMerchant(t)
	hosted := startFakePartnerCheckout(t, merchant, "synthetic-partner-without-commercial-terms")
	selected := selectFakePartnerCredit(t, merchant.engine, hosted)
	require.EqualValues(t, "denied", selected.Offer.Outcome)

	// Missing commercial terms must not manufacture a purchase or payment,
	// even when the real customer is eligible and the terminal is authorized.
	var contractCount, paymentCount int
	err := merchant.db.QueryRow(merchant.ctx, `
		SELECT
			(SELECT count(*) FROM bnpl.contracts WHERE merchant_profile_id = $1),
			(SELECT count(*) FROM bnpl.payment_attempts p
			 JOIN bnpl.contracts c ON c.id = p.contract_id WHERE c.merchant_profile_id = $1)
	`, merchant.onboarded.profile).Scan(&contractCount, &paymentCount)
	require.NoError(t, err)
	require.Zero(t, contractCount)
	require.Zero(t, paymentCount)
}

func prepareFakePartnerMerchant(t *testing.T, options ...func(*config.Config)) fakePartnerMerchantFixture {
	t.Helper()
	return prepareFakePartnerMerchantWithClock(t, nil, options...)
}

func prepareFakePartnerMerchantWithClock(t *testing.T, clk *adapterclock.Fixed, options ...func(*config.Config)) fakePartnerMerchantFixture {
	t.Helper()

	// Start from the official merchant-free Development catalog, then make
	// the target's absence explicit before provisioning it.
	db := newMerchantFreeDevelopmentDatabase(t)
	ctx := fakeProviderCheckoutContext(t)
	target, err := model.ParseExternalMerchantID("11111111-1111-4111-8111-111111111111")
	require.NoError(t, err)
	var existing int
	err = db.QueryRow(ctx, "SELECT count(*) FROM bnpl.merchant_profiles WHERE external_merchant_id = $1", target).
		Scan(&existing)
	require.NoError(t, err)
	require.Zero(t, existing)

	root, err := repositoryRoot()
	require.NoError(t, err)
	t.Setenv("EXTERNAL_IDENTITY_ORGANIZATION_PROVIDER", "fake")
	t.Setenv(
		"EXTERNAL_IDENTITY_ORGANIZATION_FAKE_FIXTURES_FILE",
		filepath.Join(root, "test/e2e/testdata/fake_providers/organizations.yaml"),
	)

	app := newFakeProviderApp(t, true, options...)
	if clk != nil {
		useFakeProviderTestClock(t, app, clk)
	}
	reference, err := app.External.MerchantReferenceClient.GetMerchant(ctx, target)
	require.NoError(t, err)
	legal, err := app.External.MerchantLegalReferenceClient.GetMerchantLegalReference(ctx, target, reference.ContractingSubjectID)
	require.NoError(t, err)
	require.Equal(t, target, legal.MerchantID)
	require.Equal(t, reference.ContractingSubjectID, legal.ContractingSubjectID)

	// Identity Organization is an independent typed port, not a merchant
	// resolver or a substitute for the authoritative Merchant legal reference.
	orgID, err := model.ParseExternalOrganizationID("9750022e-c104-4d85-8fd1-9e693ae2d035")
	require.NoError(t, err)
	org, err := app.External.IdentityOrganizationClient.GetOrganization(ctx, orgID)
	require.NoError(t, err)
	require.Equal(t, orgID, org.ExternalID)
	require.Equal(t, identityorg.StatusActive, org.Status)

	onboarded := onboardFakeProviderMerchant(t, app)
	require.Equal(t, target, onboarded.merchant)
	customer := prepareFakeProviderCheckoutCredit(ctx, t, app, db, onboarded.profile)
	engine := newFakeProviderEngine(t, app)
	return fakePartnerMerchantFixture{ctx: ctx, db: db, app: app, engine: engine, onboarded: onboarded, customer: customer}
}

func startFakePartnerCheckout(
	t *testing.T,
	merchant fakePartnerMerchantFixture,
	orderID string,
) fakePartnerHostedFixture {
	t.Helper()

	ctx, db, engine := merchant.ctx, merchant.db, merchant.engine
	onboarded, customer := merchant.onboarded, merchant.customer

	issued := provisionFakePartnerTerminal(t, engine, onboarded)

	// A real terminal credential, not a subject or trusted workspace header,
	// is the sole authority on Partner routes.
	partnerHeaders := map[string]string{
		header.TerminalID: issued.TerminalID.String(),
		header.APIKey:     issued.APIKey,
	}
	const partner = "/api/v1/partner/"
	callFakePartnerCheckout(t, engine, fakePartnerRequest{
		method:  http.MethodPut,
		path:    partner + "return-destinations/synthetic-return",
		headers: partnerHeaders,
		body:    `{"return_url":"http://127.0.0.1:3100/complete"}`,
		status:  http.StatusOK,
	})

	body, err := json.Marshal(checkoutsessionrs.CreatePartnerRequestSchema{
		OutletID:             onboarded.outlet,
		MerchantOrderID:      orderID,
		IdempotencyKey:       orderID,
		CustomerPhone:        fakeProviderCustomerMobile,
		ReturnDestination:    "synthetic-return",
		RequestedAmountMinor: 10_000_000,
		Currency:             model.IRRCurrency,
	})
	require.NoError(t, err)

	wrongKey := map[string]string{
		header.TerminalID: issued.TerminalID.String(),
		header.APIKey:     "bnpl_dev_incorrect_synthetic_credential",
	}
	path := partner + "checkout-sessions"
	callFakePartnerCheckout(t, engine, fakePartnerRequest{
		method: http.MethodPost, path: path, headers: wrongKey,
		body: string(body), status: http.StatusUnauthorized,
	})
	createdResponse := callFakePartnerCheckout(t, engine, fakePartnerRequest{
		method: http.MethodPost, path: path, headers: partnerHeaders,
		body: string(body), status: http.StatusCreated,
	})
	var created checkoutsessionrs.PartnerCreateSuccessSchema
	require.NoError(t, json.Unmarshal(createdResponse.Body.Bytes(), &created))
	require.NotEmpty(t, created.Data.CheckoutSessionToken)
	require.NotEmpty(t, created.Data.CheckoutURL)
	require.Equal(t, model.OnlinePurchaseChannel, created.Data.PurchaseChannel)

	replayResponse := callFakePartnerCheckout(t, engine, fakePartnerRequest{
		method: http.MethodPost, path: path, headers: partnerHeaders,
		body: string(body), status: http.StatusOK,
	})
	var replay checkoutsessionrs.PartnerCreateSuccessSchema
	require.NoError(t, json.Unmarshal(replayResponse.Body.Bytes(), &replay))
	require.Equal(t, created.Data.CheckoutSessionToken, replay.Data.CheckoutSessionToken)
	require.Equal(t, created.Data.CheckoutURL, replay.Data.CheckoutURL)

	var sessionCount int
	err = db.QueryRow(
		ctx,
		`
		SELECT count(*)
		FROM bnpl.checkout_sessions s
		JOIN bnpl.merchant_terminals t ON t.id = s.merchant_terminal_id
		WHERE s.merchant_profile_id = $1 AND s.merchant_order_id = $2
		  AND s.purchase_channel = 'online' AND s.customer_id = $3 AND t.terminal_id = $4
		`,
		onboarded.profile,
		orderID,
		customer.id,
		issued.TerminalID,
	).Scan(&sessionCount)
	require.NoError(t, err)
	require.Equal(t, 1, sessionCount)

	return fakePartnerHostedFixture{
		token: created.Data.CheckoutSessionToken, path: "/api/v1/checkout-sessions/" + created.Data.CheckoutSessionToken,
		orderID: orderID, generation: created.Data.EvaluationGeneration, headers: partnerHeaders,
	}
}

type fakePartnerSelection struct {
	Offer      *checkoutprojection.HostedOfferSchema `json:"offer"`
	Generation int                                   `json:"evaluation_generation"`
}

func selectFakePartnerCredit(
	t *testing.T,
	engine *gin.Engine,
	hosted fakePartnerHostedFixture,
) fakePartnerSelection {
	t.Helper()

	selection := fmt.Sprintf(`{"credit_kind":"pay_in_installments","expected_evaluation_generation":%d}`, hosted.generation)
	result := callFakePartnerCheckout(t, engine, fakePartnerRequest{
		method: http.MethodPut, path: hosted.path + "/selection", body: selection, status: http.StatusOK,
	})
	var selected struct {
		Data fakePartnerSelection `json:"data"`
	}
	require.NoError(t, json.Unmarshal(result.Body.Bytes(), &selected))
	require.NotNil(t, selected.Data.Offer)
	require.Positive(t, selected.Data.Generation)

	return selected.Data
}

func provisionFakePartnerTerminal(
	t *testing.T,
	engine *gin.Engine,
	onboarded fakeProviderMerchant,
) merchantterminalrs.ProvisionResponseSchema {
	t.Helper()

	path := "/api/v1/merchant/outlets/" + onboarded.outlet.String() + "/terminal"
	headers := authHeaders(onboarded.manager.SubjectID, onboarded.manager.Permissions...)
	headers[header.AuthTenantID] = onboarded.manager.TenantID.String()
	headers[header.AuthContextID] = onboarded.manager.ContextID.String()
	headers[header.AuthMerchantID] = onboarded.merchant.String()
	headers[header.AuthOutletScope] = string(onboarded.scope.Kind)
	headers[header.AuthOutletIDs] = "[]"
	headers[header.IdempotencyKey] = "new-partner-terminal"

	callFakePartnerCheckout(t, engine, fakePartnerRequest{
		method: http.MethodPost, path: path, headers: headers,
		body: `{"purchase_channel":"payment_link"}`, status: http.StatusUnprocessableEntity,
	})
	callFakePartnerCheckout(t, engine, fakePartnerRequest{
		method: http.MethodPost, path: path, headers: headers,
		body: `{"purchase_channel":"pos"}`, status: http.StatusForbidden,
	})
	issued := callFakePartnerCheckout(t, engine, fakePartnerRequest{
		method: http.MethodPost, path: path, headers: headers,
		body: `{"purchase_channel":"online"}`, status: http.StatusCreated,
	})
	var first merchantterminalrs.ProvisionSuccessSchema
	require.NoError(t, json.Unmarshal(issued.Body.Bytes(), &first))
	require.True(t, first.Data.APIKey != "", "the actual issuance path returned a credential")
	require.False(t, first.Data.Replayed)

	replayed := callFakePartnerCheckout(t, engine, fakePartnerRequest{
		method: http.MethodPost, path: path, headers: headers,
		body: `{"purchase_channel":"online"}`, status: http.StatusOK,
	})
	var replay merchantterminalrs.ProvisionSuccessSchema
	require.NoError(t, json.Unmarshal(replayed.Body.Bytes(), &replay))
	require.True(t, replay.Data.Replayed)
	require.Equal(t, first.Data.TerminalID, replay.Data.TerminalID)
	require.True(t, first.Data.APIKey == replay.Data.APIKey, "issuance replay must return the same key")

	return first.Data
}

type fakePartnerRequest struct {
	method  string
	path    string
	headers map[string]string
	body    string
	status  int
}

func callFakePartnerCheckout(
	t *testing.T,
	engine *gin.Engine,
	call fakePartnerRequest,
) *httptest.ResponseRecorder {
	t.Helper()

	request := httptest.NewRequest(call.method, call.path, strings.NewReader(call.body))
	request.Header.Set("Content-Type", "application/json")
	for key, value := range call.headers {
		request.Header.Set(key, value)
	}

	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)
	require.Equal(
		t,
		call.status,
		response.Code,
		"%s %s",
		call.method,
		call.path,
	)

	return response
}

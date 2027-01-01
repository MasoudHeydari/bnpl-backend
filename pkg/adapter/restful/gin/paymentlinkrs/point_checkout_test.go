package paymentlinkrs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantpaymentlinkuc"
)

type pointHTTPCheckout struct {
	PointBuyerCheckout
	create     func(checkoutsessionuc.PointCheckoutFromLinkInput) (checkoutsessionuc.CreateFromPaymentLinkOutput, error)
	get        func(PointBuyerSession) (checkoutsessionuc.GetPaymentLinkSessionOutput, error)
	confirm    func(PointBuyerSession, int, uuid.UUID) (checkoutsessionuc.ConfirmOutput, error)
	selectPlan func(PointBuyerSession, model.FinancingPlanVersionID, int) (checkoutsessionuc.SelectSelectionOutput, error)
}

func (s pointHTTPCheckout) Create(_ context.Context, in checkoutsessionuc.PointCheckoutFromLinkInput) (checkoutsessionuc.CreateFromPaymentLinkOutput, error) {
	return s.create(in)
}

func (s pointHTTPCheckout) Get(_ context.Context, in PointBuyerSession) (checkoutsessionuc.GetPaymentLinkSessionOutput, error) {
	return s.get(in)
}

func (s pointHTTPCheckout) Inspect(_ context.Context, in PointBuyerSession) (checkoutsessionuc.GetPaymentLinkSessionOutput, error) {
	return s.get(in)
}

func (s pointHTTPCheckout) Select(_ context.Context, in PointBuyerSession, version model.FinancingPlanVersionID, generation int) (checkoutsessionuc.SelectSelectionOutput, error) {
	return s.selectPlan(in, version, generation)
}

func (s pointHTTPCheckout) Confirm(_ context.Context, in PointBuyerSession, generation int, command uuid.UUID) (checkoutsessionuc.ConfirmOutput, error) {
	return s.confirm(in, generation, command)
}

func TestPointConfirmHTTPReusesSameCommandAndDoesNotFallback(t *testing.T) {
	subject := model.SubjectID{1}
	session := model.CheckoutSession{ID: model.CheckoutSessionID{2}, PublicToken: offerHTTPToken}
	attempt := model.PaymentAttemptID{3}
	observation := &checkoutsessionuc.PointConfirmationObservation{
		SessionID:        session.ID,
		FinancialClaim:   true,
		CurrentAttemptID: &attempt,
	}
	var commands []uuid.UUID
	rs := resource{
		pointCheckout: pointHTTPCheckout{
			get: func(in PointBuyerSession) (checkoutsessionuc.GetPaymentLinkSessionOutput, error) {
				require.Equal(t, subject.AsExternalSubjectID(), in.Subject)
				require.Equal(t, offerHTTPToken, in.Token)
				require.Equal(t, "", in.LinkToken, "continuation uses the exact owned session")

				require.Nil(t, in.ConfirmationObservation, "a public caller cannot supply a predecessor snapshot")
				return checkoutsessionuc.GetPaymentLinkSessionOutput{
					Session:                      session,
					PointConfirmationObservation: observation,
				}, nil
			},
			confirm: func(in PointBuyerSession, generation int, command uuid.UUID) (checkoutsessionuc.ConfirmOutput, error) {
				require.Equal(t, 1, generation)
				require.Equal(t, session.PublicToken, in.Token)
				require.Same(t, observation, in.ConfirmationObservation, "pass the original server observation to the confirmation use case")
				commands = append(commands, command)

				return checkoutsessionuc.ConfirmOutput{}, cerr.Conflict(errors.New("point cannot start payment"))
			},
		},
	}
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		ctx := permission.WithAuthContext(c.Request.Context(), permission.AuthContext{SubjectID: subject})
		c.Request = c.Request.WithContext(ctx)
	})
	engine.POST("/payment-links/checkout-sessions/:checkout_session_token/confirm", rs.ConfirmContinuation)
	path := "/payment-links/checkout-sessions/" + offerHTTPToken.String() + "/confirm"
	for _, key := range []string{"same-command", "same-command", "distinct-command"} {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"expected_evaluation_generation":1}`))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Idempotency-Key", key)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, request)
		require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	}

	require.Len(t, commands, 3)
	require.Equal(t, commands[0], commands[1])
	require.NotEqual(t, commands[0], commands[2])
}

func TestPointResolveResponseOmitsOutlet(t *testing.T) {
	result := toResolvePublicResponse(merchantpaymentlinkuc.ResolvePublicOutput{
		ExternalMerchantID: model.ExternalMerchantID{1},
		PurchaseChannel:    model.PaymentLinkPurchaseChannel,
	})
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "external_outlet_id")
	require.Contains(t, string(raw), `"preview_only":false`)
	result = toResolvePublicResponse(merchantpaymentlinkuc.ResolvePublicOutput{
		ExternalMerchantID: model.ExternalMerchantID{1}, ExternalOutletID: model.ExternalOutletID{2},
		PurchaseChannel: model.PaymentLinkPurchaseChannel,
	})
	raw, err = json.Marshal(result)
	require.NoError(t, err)
	require.Contains(t, string(raw), "external_outlet_id")
}

// Public sessions are created from published links, independent of financial
// readiness. A shadow preview token never reaches the successful Point create.
func TestPublishedPointCheckoutCreateHTTPIsNotPreview(t *testing.T) {
	subject := model.SubjectID{1}
	const path = "/payment-links/example-token/checkout-sessions"
	calls := 0
	rs := resource{
		paymentLink: missingOutletHTTPLink{},
		pointCheckout: pointHTTPCheckout{
			create: func(in checkoutsessionuc.PointCheckoutFromLinkInput) (checkoutsessionuc.CreateFromPaymentLinkOutput, error) {
				require.Equal(t, subject.AsExternalSubjectID(), in.Subject)
				require.Equal(t, "example-token", in.LinkToken)
				require.NotEqual(t, uuid.Nil, in.CommandID)
				calls++
				result := checkoutsessionuc.CreateResultCreated
				if calls > 1 {
					result = checkoutsessionuc.CreateResultAlreadyExists
				}

				return checkoutsessionuc.CreateFromPaymentLinkOutput{
					Result: result,
					Session: model.CheckoutSession{
						PublicToken: offerHTTPToken, Status: model.OpenCheckoutSessionStatus,
						PurchaseChannel: model.PaymentLinkPurchaseChannel,
					},
				}, nil
			},
		},
	}
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		ctx := permission.WithAuthContext(c.Request.Context(), permission.AuthContext{SubjectID: subject})
		c.Request = c.Request.WithContext(ctx)
	})
	engine.POST("/payment-links/:payment_link_token/checkout-sessions", rs.CreateCheckoutSession)
	for _, status := range []int{http.StatusCreated, http.StatusOK} {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"requested_amount_minor":100000,"currency":"IRR"}`))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Idempotency-Key", "same-command")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, request)
		require.Equal(t, status, rec.Code, rec.Body.String())

		var response struct{ Data map[string]any }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
		require.Equal(t, false, response.Data["preview_only"])
		require.Equal(t, status == http.StatusOK, response.Data["replayed"])
	}
}

type missingOutletHTTPLink struct{ paymentLinks }

func (missingOutletHTTPLink) LoadUsableByPublicToken(context.Context, string) (model.MerchantPaymentLink, error) {
	return model.MerchantPaymentLink{}, cerr.ResourceNotFound(errors.New("outlet link not found"))
}

func TestPointSelectionRequiresExactPlanVersion(t *testing.T) {
	subject := model.SubjectID{1}
	version := model.FinancingPlanVersionID{7}
	selection := model.PointActivationPlanSelection{PlanID: model.FinancingPlanID{8}, PlanVersionID: version}
	session := model.CheckoutSession{ID: model.CheckoutSessionID{2}, PublicToken: offerHTTPToken, EvaluationGeneration: 3, SelectedCreditKind: model.PayInInstallmentsCreditKind}
	calls := 0
	rs := resource{pointCheckout: pointHTTPCheckout{
		get: func(in PointBuyerSession) (checkoutsessionuc.GetPaymentLinkSessionOutput, error) {
			require.Equal(t, subject.AsExternalSubjectID(), in.Subject)
			return checkoutsessionuc.GetPaymentLinkSessionOutput{Session: session}, nil
		},
		selectPlan: func(in PointBuyerSession, got model.FinancingPlanVersionID, generation int) (checkoutsessionuc.SelectSelectionOutput, error) {
			calls++
			require.Equal(t, version, got)
			require.Equal(t, 3, generation)
			return checkoutsessionuc.SelectSelectionOutput{Session: session, EvaluationGeneration: 3, PointPlan: selection}, nil
		},
	}}
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		ctx := permission.WithAuthContext(c.Request.Context(), permission.AuthContext{SubjectID: subject, Permissions: []string{permission.CheckoutSessionsReadSelf.Code, permission.CheckoutSessionsStartSelf.Code}})
		c.Request = c.Request.WithContext(ctx)
	})
	engine.PUT("/checkout-sessions/:checkout_session_token/selection", rs.SelectSelection)
	path := "/checkout-sessions/" + offerHTTPToken.String() + "/selection"
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"credit_kind":"pay_in_installments","expected_evaluation_generation":3}`, http.StatusUnprocessableEntity},
		{`{"financing_plan_version_id":"` + version.String() + `","credit_kind":"pay_next_month","expected_evaluation_generation":3}`, http.StatusUnprocessableEntity},
		{`{"financing_plan_version_id":"not-a-uuid","expected_evaluation_generation":3}`, http.StatusBadRequest},
		{`{"financing_plan_version_id":"` + version.String() + `","expected_evaluation_generation":0}`, http.StatusUnprocessableEntity},
		{`{"financing_plan_version_id":"` + version.String() + `","expected_evaluation_generation":3,"unknown":true}`, http.StatusBadRequest},
		{`{"financing_plan_version_id":"` + version.String() + `","expected_evaluation_generation":3}{}`, http.StatusBadRequest},

		{`{"financing_plan_version_id":"` + version.String() + `","expected_evaluation_generation":3}`, http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, tc.status, rec.Code, rec.Body.String())
		if tc.status == http.StatusOK {
			require.Contains(t, rec.Body.String(), version.String())
		}
	}
	require.Equal(t, 1, calls)
}

func TestPointReceiptPreservesCustomerDescriptionVerbatim(t *testing.T) {
	// Even text that looks like a system localization key is buyer data.
	for _, description := range []string{"سفارش آزمایشی", "validation.contract_id_invalid"} {
		receipt := toPointPurchaseReceipt(&model.PointPurchaseReceipt{Description: description})
		raw, err := json.Marshal(receipt)
		require.NoError(t, err)
		var projection struct {
			Description string `json:"description"`
		}
		require.NoError(t, json.Unmarshal(raw, &projection))
		require.Equal(t, description, projection.Description)
	}
}

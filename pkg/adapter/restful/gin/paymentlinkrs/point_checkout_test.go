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
	get     func(PointBuyerSession) (checkoutsessionuc.GetPaymentLinkSessionOutput, error)
	confirm func(PointBuyerSession, int, uuid.UUID) (checkoutsessionuc.ConfirmOutput, error)
}

func (s pointHTTPCheckout) Get(_ context.Context, in PointBuyerSession) (checkoutsessionuc.GetPaymentLinkSessionOutput, error) {
	return s.get(in)
}

func (s pointHTTPCheckout) Confirm(_ context.Context, in PointBuyerSession, generation int, command uuid.UUID) (checkoutsessionuc.ConfirmOutput, error) {
	return s.confirm(in, generation, command)
}

func TestPointConfirmHTTPReusesSameCommandAndDoesNotFallback(t *testing.T) {
	subject := model.SubjectID{1}
	session := model.CheckoutSession{PublicToken: offerHTTPToken}
	var commands []uuid.UUID
	rs := resource{
		pointCheckout: pointHTTPCheckout{
			get: func(in PointBuyerSession) (checkoutsessionuc.GetPaymentLinkSessionOutput, error) {
				require.Equal(t, subject.AsExternalSubjectID(), in.Subject)
				require.Equal(t, offerHTTPToken, in.Token)
				require.Equal(t, "", in.LinkToken, "continuation uses the exact owned session")

				return checkoutsessionuc.GetPaymentLinkSessionOutput{Session: session}, nil
			},
			confirm: func(in PointBuyerSession, generation int, command uuid.UUID) (checkoutsessionuc.ConfirmOutput, error) {
				require.Equal(t, 1, generation)
				require.Equal(t, session.PublicToken, in.Token)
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
	engine.POST("/payment/links/checkout/sessions/:session_token/confirm", rs.ConfirmContinuation)
	path := "/payment/links/checkout/sessions/" + offerHTTPToken.String() + "/confirm"
	for _, key := range []string{"same-command", "same-command", "distinct-command"} {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"evaluation_generation":1}`))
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
	result = toResolvePublicResponse(merchantpaymentlinkuc.ResolvePublicOutput{
		ExternalMerchantID: model.ExternalMerchantID{1}, ExternalOutletID: model.ExternalOutletID{2},
		PurchaseChannel: model.PaymentLinkPurchaseChannel,
	})
	raw, err = json.Marshal(result)
	require.NoError(t, err)
	require.Contains(t, string(raw), "external_outlet_id")
}

package paymentlinkrs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	resti18n "github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n/builtin"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

type cancellationOutletHTTP struct {
	paymentLinkCheckout
	subject  model.ExternalSubjectID
	customer model.ExternalCustomerID
	cancel   func(checkoutsessionuc.GetPaymentLinkSessionInput) (checkoutsessionuc.CancelOutput, error)
	t        *testing.T
}

func (s cancellationOutletHTTP) ExternalCustomerIDForSubject(_ context.Context, id model.ExternalSubjectID) (model.ExternalCustomerID, error) {
	require.Equal(s.t, s.subject, id)
	return s.customer, nil
}
func (s cancellationOutletHTTP) CancelPaymentLinkSession(_ context.Context, in checkoutsessionuc.GetPaymentLinkSessionInput) (checkoutsessionuc.CancelOutput, error) {
	return s.cancel(in)
}

type cancellationPointHTTP struct {
	PointBuyerCheckout
	cancel func(PointBuyerSession) (checkoutsessionuc.CancelOutput, error)
}

func (s cancellationPointHTTP) Cancel(_ context.Context, in PointBuyerSession) (checkoutsessionuc.CancelOutput, error) {
	return s.cancel(in)
}

func TestPaymentLinkCancellationDispatch(t *testing.T) {
	for _, tc := range []struct {
		name                                string
		nested, point, forbidden, anonymous bool
	}{
		{name: "outlet nested", nested: true}, {name: "outlet continuation"},
		{name: "point nested", nested: true, point: true}, {name: "point continuation", point: true},
		{name: "point forbidden never falls back", point: true, forbidden: true},
		{name: "anonymous cannot cancel", anonymous: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider, err := builtin.New(resti18n.LocaleENUS)
			require.NoError(t, err)
			subject := model.SubjectID(uuid.New())
			customer := model.ExternalCustomerID(uuid.New())
			link := model.MerchantPaymentLink{ID: model.MerchantPaymentLinkID(uuid.New())}
			out := checkoutsessionuc.CancelOutput{Session: model.CheckoutSession{PublicToken: offerHTTPToken, Status: model.CanceledCheckoutSessionStatus}}
			outletCalls, pointCalls := 0, 0
			rs := resource{paymentLink: offerHTTPLinks{link: link}, checkoutSession: cancellationOutletHTTP{subject: subject.AsExternalSubjectID(), customer: customer, t: t, cancel: func(in checkoutsessionuc.GetPaymentLinkSessionInput) (checkoutsessionuc.CancelOutput, error) {
				outletCalls++
				require.Equal(t, customer, in.ExternalCustomerID)
				require.Equal(t, offerHTTPToken, in.Token)
				if tc.nested {
					require.Equal(t, link.ID, in.PaymentLinkID)
				} else {
					require.True(t, in.PaymentLinkID.IsZero())
				}
				return out, nil
			}}, pointCheckout: cancellationPointHTTP{cancel: func(in PointBuyerSession) (checkoutsessionuc.CancelOutput, error) {
				pointCalls++
				require.Equal(t, subject.AsExternalSubjectID(), in.Subject)
				require.Equal(t, offerHTTPToken, in.Token)
				if tc.nested {
					require.Equal(t, "example-token", in.LinkToken)
				} else {
					require.Empty(t, in.LinkToken)
				}
				if tc.forbidden {
					return checkoutsessionuc.CancelOutput{}, cerr.Forbidden(fmt.Errorf("wrong owner"))
				}
				if tc.point {
					return out, nil
				}
				return checkoutsessionuc.CancelOutput{}, cerr.ResourceNotFound(fmt.Errorf("not point"))
			}}}
			engine := gin.New()
			engine.Use(middleware.Language(provider, resti18n.LocaleENUS), func(c *gin.Context) {
				if !tc.anonymous {
					c.Request = c.Request.WithContext(permission.WithAuthContext(c.Request.Context(), permission.AuthContext{SubjectID: subject}))
				}
				c.Next()
			})
			engine.POST("/payment-links/:payment_link_token/checkout-sessions/:checkout_session_token/cancel", rs.Cancel)
			engine.POST("/payment-links/checkout-sessions/:checkout_session_token/cancel", rs.CancelContinuation)
			path := "/payment-links/checkout-sessions/" + string(offerHTTPToken) + "/cancel"
			if tc.nested {
				path = offerHTTPPath + "/cancel"
			}
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, http.NoBody))
			switch {
			case tc.anonymous:
				require.Equal(t, 401, rec.Code, rec.Body.String())
				require.Zero(t, pointCalls)
				require.Zero(t, outletCalls)
			case tc.forbidden:
				require.Equal(t, 403, rec.Code, rec.Body.String())
				require.Equal(t, 1, pointCalls)
				require.Zero(t, outletCalls)
			default:
				require.Equal(t, 200, rec.Code, rec.Body.String())
				require.Contains(t, rec.Body.String(), "canceled")
				var response struct {
					Data map[string]any `json:"data"`
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
				require.Equal(t, string(offerHTTPToken), response.Data["checkout_session_token"])
				require.NotContains(t, response.Data, "checkout_session_id")
				require.Equal(t, 1, pointCalls)
				if tc.point {
					require.Zero(t, outletCalls)
				} else {
					require.Equal(t, 1, outletCalls)
				}
			}
		})
	}
}

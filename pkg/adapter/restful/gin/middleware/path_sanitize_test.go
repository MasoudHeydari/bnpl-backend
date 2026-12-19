package middleware_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
)

func TestSanitizeHTTPPathForLog_RedactsCheckoutPublicToken(t *testing.T) {
	t.Parallel()

	token := "cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	require.Equal(
		t,
		"/api/v1/checkout-sessions/cs_[REDACTED]/confirm",
		middleware.SanitizeHTTPPathForLog("/api/v1/checkout-sessions/"+token+"/confirm"),
	)
	require.Equal(
		t,
		"/api/v1/checkout-sessions/cs_[REDACTED]",
		middleware.SanitizeHTTPPathForLog("/api/v1/checkout-sessions/"+token),
	)
	require.Equal(
		t,
		"/api/v1/partner/checkout-sessions",
		middleware.SanitizeHTTPPathForLog("/api/v1/partner/checkout-sessions"),
	)
}

func TestSanitizeHTTPPathForLog_RedactsPaymentLinkPublicToken(t *testing.T) {
	t.Parallel()

	// mpl_ + unpadded base64url of 32 zero bytes (43 chars).
	token := "mpl_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

	require.Equal(
		t,
		"/api/v1/payment/links/mpl_[REDACTED]/checkout/sessions",
		middleware.SanitizeHTTPPathForLog("/api/v1/payment/links/"+token+"/checkout/sessions"),
	)
	require.Equal(
		t,
		"/api/v1/payment/links/mpl_[REDACTED]",
		middleware.SanitizeHTTPPathForLog("/api/v1/payment/links/"+token),
	)
	require.NotContains(
		t,
		middleware.SanitizeHTTPPathForLog("/api/v1/payment/links/"+token+"/checkout/sessions/cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"),
		token,
	)
}

func TestSanitizeHTTPRefererForLog_RedactsCheckoutPublicToken(t *testing.T) {
	t.Parallel()

	token := "cs_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	require.Equal(
		t,
		"https://bnpl.example/api/v1/checkout-sessions/cs_[REDACTED]/confirm",
		middleware.SanitizeHTTPRefererForLog(
			"https://bnpl.example/api/v1/checkout-sessions/"+token+"/confirm",
		),
	)
	require.Equal(
		t,
		"https://bnpl.example/api/v1/checkout-sessions/cs_[REDACTED]",
		middleware.SanitizeHTTPRefererForLog(
			"https://bnpl.example/api/v1/checkout-sessions/"+token+"?x=1#frag",
		),
	)
	require.NotContains(
		t,
		middleware.SanitizeHTTPRefererForLog(
			"https://bnpl.example/api/v1/checkout-sessions/"+token,
		),
		token,
	)
}

func TestSanitizeHTTPRefererForLog_RedactsPaymentLinkPublicToken(t *testing.T) {
	t.Parallel()

	token := "mpl_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

	require.Equal(
		t,
		"https://bnpl.example/api/v1/payment/links/mpl_[REDACTED]",
		middleware.SanitizeHTTPRefererForLog(
			"https://bnpl.example/api/v1/payment/links/"+token+"?x=1#frag",
		),
	)
	require.NotContains(
		t,
		middleware.SanitizeHTTPRefererForLog(
			"https://bnpl.example/api/v1/payment/links/"+token+"/checkout/sessions",
		),
		token,
	)
}

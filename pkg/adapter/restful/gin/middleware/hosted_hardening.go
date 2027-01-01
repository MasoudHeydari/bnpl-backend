package middleware

import (
	"github.com/gin-gonic/gin"
)

// HostedExternalHardening sets browser response headers for Hosted External
// routes addressed by a public checkout token in the URL.
//
// Cache-Control: no-store prevents intermediary/browser caching of checkout
// context. Referrer-Policy: no-referrer prevents the cs_ token from leaking
// through the Referer header on subsequent navigations.
func HostedExternalHardening() gin.HandlerFunc {
	return publicTokenURLHardening()
}

// PaymentLinkHardening sets browser response headers for public and customer
// payment-link routes addressed by an mpl_ token in the URL.
//
// Cache-Control: no-store prevents caching of resolve/checkout responses.
// Referrer-Policy: no-referrer prevents the payment-link token from leaking
// through the Referer header on subsequent navigations.
func PaymentLinkHardening() gin.HandlerFunc {
	return publicTokenURLHardening()
}

func publicTokenURLHardening() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Referrer-Policy", "no-referrer")
		c.Next()
	}
}

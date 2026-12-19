package middleware

import (
	"net/url"
	"regexp"
	"strings"
)

// checkoutPublicTokenPathPattern matches an opaque hosted checkout public token
// segment (cs_ + 64 lowercase hex) embedded in an HTTP path.
var checkoutPublicTokenPathPattern = regexp.MustCompile(`/cs_[0-9a-f]{64}(/|$)`)

// paymentLinkPublicTokenPathPattern matches an opaque merchant payment-link
// public token segment (mpl_ + 43-char unpadded base64url of 32 bytes).
var paymentLinkPublicTokenPathPattern = regexp.MustCompile(`/mpl_[A-Za-z0-9_-]{43}(/|$)`)

// SanitizeHTTPPathForLog redacts public checkout and payment-link tokens from
// diagnostic path values so development request logs and 5xx error logs do not
// retain full cs_<64 hex> or mpl_<base64url> locators. Route templates from
// c.FullPath() need no redaction.
func SanitizeHTTPPathForLog(path string) string {
	if path == "" {
		return path
	}

	path = redactPathToken(path, checkoutPublicTokenPathPattern, "cs_[REDACTED]")
	path = redactPathToken(path, paymentLinkPublicTokenPathPattern, "mpl_[REDACTED]")

	return path
}

func redactPathToken(path string, pattern *regexp.Regexp, marker string) string {
	return pattern.ReplaceAllStringFunc(path, func(match string) string {
		if len(match) > 0 && match[len(match)-1] == '/' {
			return "/" + marker + "/"
		}

		return "/" + marker
	})
}

// SanitizeHTTPRefererForLog redacts public checkout and payment-link tokens from
// a Referer URL while preserving a usable origin/path shape for diagnostics.
// Unparseable values fall back to path-only sanitization so a raw cs_/mpl_
// token cannot leak.
func SanitizeHTTPRefererForLog(referer string) string {
	if referer == "" {
		return referer
	}

	parsed, err := url.Parse(referer)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return SanitizeHTTPPathForLog(referer)
	}

	// Rebuild without url.URL.String() so the redaction marker is not percent-encoded.
	var b strings.Builder
	b.WriteString(parsed.Scheme)
	b.WriteString("://")
	b.WriteString(parsed.Host)
	b.WriteString(SanitizeHTTPPathForLog(parsed.Path))

	return b.String()
}

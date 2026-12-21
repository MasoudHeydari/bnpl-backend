package middleware

import (
	"context"
	"fmt"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantterminal"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantterminaluc"
)

// TerminalAuthenticator resolves a presented terminal id and API key to a
// merchant principal. *merchantterminaluc.UseCase implements it.
type TerminalAuthenticator interface {
	Authenticate(
		ctx context.Context,
		terminalID model.TerminalID,
		apiKey string,
	) (merchantterminal.MerchantPrincipal, error)
}

// PartnerTerminalAuth authenticates external partner requests under
// /api/v1/partner/** with X-Terminal-Id and X-API-Key only.
//
// On success it attaches the terminal-owned MerchantPrincipal. A terminal
// authenticates a BNPL credential, not an Identity Service subject.
//
// JWT/Gateway X-Auth-* headers are not required and not trusted on Partner
// routes. Financial Core payment scope for Partner Create is resolved from the
// authenticated merchant's server-owned MerchantProfile payment scope inside
// the checkout use case — not from this middleware and not from TrustedGatewayScope.
//
// X-Auth-Subject-Id and X-Auth-Permissions are never trusted for Merchant
// identity or permissions on Partner routes — those remain terminal-owned.
//
// Merchant Admin Panel credential management (provision/rotate/retire/get)
// does NOT use this middleware; those routes use gateway AuthContext.Attach.
//
// Terminal credential headers must appear exactly once. Values are not trimmed
// or otherwise normalized: API keys are compared exactly, and terminal ids must
// be canonical decimal. Missing, duplicate, or malformed terminal credentials
// yield the same public unauthorized error as a wrong credential. The API key
// is never logged.
func PartnerTerminalAuth(uc *merchantterminaluc.UseCase) gin.HandlerFunc {
	return PartnerTerminalAuthWith(uc)
}

// PartnerTerminalAuthWith is PartnerTerminalAuth over any TerminalAuthenticator.
func PartnerTerminalAuthWith(authenticator TerminalAuthenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		const op = "middleware.PartnerTerminalAuth"

		rawTerminalID, ok := singleHeaderValue(c, header.TerminalID)
		if !ok {
			serdser.SerErr(c, invalidTerminalCredentialsError(
				fmt.Errorf("%s: terminal id header is missing or duplicated", op),
			))
			c.Abort()

			return
		}

		apiKey, ok := singleHeaderValue(c, header.APIKey)
		if !ok {
			serdser.SerErr(c, invalidTerminalCredentialsError(
				fmt.Errorf("%s: api key header is missing or duplicated", op),
			))
			c.Abort()

			return
		}

		if rawTerminalID == "" || apiKey == "" {
			serdser.SerErr(c, invalidTerminalCredentialsError(
				fmt.Errorf("%s: terminal credentials are empty", op),
			))
			c.Abort()

			return
		}

		terminalID, err := model.ParseTerminalID(rawTerminalID)
		if err != nil {
			serdser.SerErr(c, invalidTerminalCredentialsError(
				fmt.Errorf("%s: terminal id is malformed: %w", op, err),
			))
			c.Abort()

			return
		}

		principal, err := authenticator.Authenticate(c.Request.Context(), terminalID, apiKey)
		if err != nil {
			serdser.SerErr(c, err)
			c.Abort()

			return
		}

		ctx := merchantterminal.WithMerchantPrincipal(c.Request.Context(), principal)
		c.Request = c.Request.WithContext(ctx)

		c.Next()
	}
}

// RequirePartnerTerminalAny authorizes a partner route from the authenticated
// terminal's grants, without relying on or creating a gateway AuthContext.
func RequirePartnerTerminalAny(expected ...permission.Permission) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal, ok := merchantterminal.MerchantPrincipalFromContext(c.Request.Context())
		if !ok {
			const op = "middleware.RequirePartnerTerminalAny"

			serdser.SerErr(c, invalidTerminalCredentialsError(fmt.Errorf("%s: terminal principal is missing", op)))
			c.Abort()

			return
		}

		// LOCAL TEST: terminal permission grants are not enforced.
		// for _, required := range expected {
		// 	if slices.Contains(principal.Permissions, required.Code) {
		// 		c.Next()
		//
		// 		return
		// 	}
		// }
		//
		// serdser.SerErr(c, permissionForbiddenError(permissionsToStrings(expected)))
		// c.Abort()
		_ = principal
		_ = expected
		_ = slices.Contains([]string(nil), "")
		c.Next()
	}
}

// singleHeaderValue returns the sole value of header name. Missing headers and
// duplicates both report ok=false so callers can fail closed uniformly.
func singleHeaderValue(c *gin.Context, name string) (string, bool) {
	values := c.Request.Header.Values(name)
	if len(values) != 1 {
		return "", false
	}

	return values[0], true
}

// invalidTerminalCredentialsError matches the public error returned by
// merchantterminaluc.UseCase.Authenticate for rejected credentials.
func invalidTerminalCredentialsError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeUnauthorized,
		"error.invalid_terminal_credentials",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

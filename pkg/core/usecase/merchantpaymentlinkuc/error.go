package merchantpaymentlinkuc

import (
	"errors"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

var errCreateReplay = errors.New("payment link issuance receipt was committed concurrently")

func validationError(code string, field string, messageKey cerr.MessageKey) error {
	return cerr.NewPublic(
		cerr.CodeInvalidArgument,
		messageKey,
		nil,
		cerr.Details{
			Fields: []string{field},
			Violations: []cerr.Violation{
				{
					Code:       code,
					MessageKey: messageKey,
					Fields:     []string{field},
				},
			},
		},
	)
}

func publicError(code cerr.Code, messageKey cerr.MessageKey, cause error) error {
	return cerr.NewPublic(
		code,
		messageKey,
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

func conflictError(code string, messageKey cerr.MessageKey, cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		messageKey,
		cause,
		cerr.Details{
			Fields: []string{},
			Violations: []cerr.Violation{
				{
					Code:       code,
					MessageKey: messageKey,
				},
			},
		},
	)
}

func merchantIDRequiredError() error {
	return validationError("REQUIRED", "external_merchant_id", "error.merchant_id_required")
}

func outletIDRequiredError() error {
	return validationError("REQUIRED", "external_outlet_id", "error.outlet_id_required")
}

func presenceIDRequiredError() error {
	return validationError("REQUIRED", "external_presence_id", "error.payment_link_presence_id_required")
}

func linkIDRequiredError() error {
	return validationError("REQUIRED", "link_id", "error.payment_link_id_required")
}

func idempotencyKeyRequiredError() error {
	return validationError("REQUIRED", "idempotency_key", "error.payment_link_idempotency_key_required")
}

func idempotencyKeyTooLongError() error {
	return validationError("MAX_LENGTH", "idempotency_key", "error.payment_link_idempotency_key_too_long")
}

func gracePeriodInvalidError() error {
	return validationError("INVALID", "grace_period", "error.payment_link_grace_period_invalid")
}

func gracePeriodTooLongError() error {
	return validationError("MAX_LENGTH", "grace_period", "error.payment_link_grace_period_too_long")
}

func outletNotFoundError(cause error) error {
	return publicError(cerr.CodeResourceNotFound, "error.merchant_outlet_not_found", cause)
}

func outletOwnershipError(cause error) error {
	return publicError(cerr.CodeForbidden, "error.merchant_outlet_ownership_mismatch", cause)
}

func linkNotFoundError(cause error) error {
	return publicError(cerr.CodeResourceNotFound, "error.payment_link_not_found", cause)
}

func linkOwnershipError(cause error) error {
	return publicError(cerr.CodeForbidden, "error.payment_link_ownership_mismatch", cause)
}

func paymentLinkCreateNotAllowedError(cause error) error {
	return publicError(cerr.CodeForbidden, "error.payment_link_create_not_allowed", cause)
}

func merchantProfileNotFoundError(cause error) error {
	return publicError(cerr.CodeResourceNotFound, "error.merchant_profile_not_found", cause)
}

func merchantNotActiveError(cause error) error {
	return publicError(cerr.CodeConflict, "error.merchant_is_not_active_for_payment_link", cause)
}

func outletNotActiveError(cause error) error {
	return publicError(cerr.CodeConflict, "error.merchant_outlet_is_not_active_for_payment_link", cause)
}

func idempotencyConflictError(cause error) error {
	return conflictError("IDEMPOTENCY_KEY_CONFLICT", "error.payment_link_idempotency_conflict", cause)
}

func rotationInProgressError(cause error) error {
	return conflictError("PAYMENT_LINK_ROTATION_IN_PROGRESS", "error.payment_link_rotation_in_progress", cause)
}

func issuanceReplayUnavailableError(cause error) error {
	return conflictError("PAYMENT_LINK_ISSUANCE_REPLAY_UNAVAILABLE", "error.payment_link_issuance_replay_unavailable", cause)
}

func noActiveLinkError(cause error) error {
	return publicError(cerr.CodeConflict, "error.payment_link_no_active_version", cause)
}

func linkNotUsableError(cause error) error {
	return publicError(cerr.CodeResourceNotFound, "error.payment_link_not_usable", cause)
}

func resolveRateLimitedError(cause error, retryAfterSeconds int) error {
	if retryAfterSeconds < 1 {
		retryAfterSeconds = 1
	}

	return cerr.NewPublic(
		cerr.CodeTooManyRequests,
		"error.payment_link_resolve_rate_limited",
		cause,
		cerr.Details{
			Fields:            []string{},
			Violations:        []cerr.Violation{},
			RetryAfterSeconds: &retryAfterSeconds,
		},
	)
}

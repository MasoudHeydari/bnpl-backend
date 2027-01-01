package checkoutsessionuc

import (
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
)

// validationError builds a single-field public validation error. Every checkout
// session input rejection has the same shape, so the field name and violation
// code are the only things that vary.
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

func merchantIDRequiredError() error {
	return validationError("REQUIRED", "external_merchant_id", "error.merchant_id_required")
}

func externalCustomerIDRequiredError() error {
	return validationError("REQUIRED", "identity_subject_id", "error.identity_subject_id_required")
}

func checkoutSessionIDRequiredError() error {
	return validationError("REQUIRED", "checkout_session_id", "error.checkout_session_id_required")
}

func checkoutSessionTokenInvalidError(cause error) error {
	_ = cause

	return validationError("INVALID", "checkout_session_token", "error.checkout_session_id_invalid")
}

func outletIDRequiredError() error {
	return validationError("REQUIRED", "external_outlet_id", "error.outlet_id_required")
}

func merchantOrderIDRequiredError() error {
	return validationError("REQUIRED", "merchant_order_id", "error.merchant_order_id_required")
}

func merchantOrderIDTooLongError() error {
	return validationError("MAX_LENGTH", "merchant_order_id", "error.merchant_order_id_too_long")
}

func customerReferenceTooLongError() error {
	return validationError("MAX_LENGTH", "customer_reference", "error.customer_reference_too_long")
}

func customerPhoneRequiredError() error {
	return validationError("REQUIRED", "customer_phone_number", "error.customer_phone_required")
}

func customerPhoneInvalidError() error {
	return validationError("INVALID", "customer_phone_number", "error.customer_phone_invalid")
}

func returnDestinationRequiredError() error {
	return validationError("REQUIRED", "return_destination_name", "error.return_destination_required")
}

func returnDestinationTooLongError() error {
	return validationError("MAX_LENGTH", "return_destination_name", "error.return_destination_too_long")
}

func returnDestinationInvalidError() error {
	return validationError("INVALID", "return_destination_name", "error.return_destination_invalid")
}

func destinationNameRequiredError() error {
	return validationError("REQUIRED", "destination_name", "error.destination_name_required")
}

func destinationNameTooLongError() error {
	return validationError("MAX_LENGTH", "destination_name", "error.destination_name_too_long")
}

func destinationNameInvalidError() error {
	return validationError("INVALID", "return_destination_name", "error.destination_name_invalid")
}

func returnURLRequiredError() error {
	return validationError("REQUIRED", "return_url", "error.return_url_required")
}

func returnURLTooLongError() error {
	return validationError("MAX_LENGTH", "return_url", "error.return_url_too_long")
}

func returnURLInvalidError() error {
	return validationError("INVALID", "return_url", "error.return_url_invalid")
}

func returnURLMustUseHTTPSError() error {
	return validationError("INVALID", "return_url", "error.return_url_must_use_https")
}

func merchantStateTooLongError() error {
	return validationError("MAX_LENGTH", "merchant_state", "error.merchant_state_too_long")
}

func requestedAmountRequiredError() error {
	return validationError(
		"REQUIRED",
		"requested_amount_minor",
		"error.requested_amount_must_be_greater_than_zero",
	)
}

func requestedAmountOutOfRangeError() error {
	return validationError(
		"OUT_OF_RANGE",
		"requested_amount_minor",
		"error.requested_amount_exceeds_supported_range",
	)
}

func currencyInvalidError() error {
	return validationError("INVALID", "currency", "error.currency_invalid")
}

// returnDestinationNotRegisteredError rejects a destination name the merchant
// never registered. Accepting an arbitrary URL instead would turn the hosted
// handoff into an open redirect, so an unknown name is always a hard failure.
func returnDestinationNotRegisteredError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeInvalidArgument,
		"error.merchant_return_destination_is_not_registered",
		cause,
		cerr.Details{
			Fields: []string{"return_destination_name"},
			Violations: []cerr.Violation{
				{
					Code:       "NOT_REGISTERED",
					MessageKey: "error.merchant_return_destination_is_not_registered",
					Fields:     []string{"return_destination_name"},
				},
			},
		},
	)
}

// outletNotOwnedError rejects a storefront that resolves to a different
// merchant than the authenticated one.
func outletNotOwnedError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeForbidden,
		"error.outlet_is_not_owned_by_the_authenticated_merchant",
		cause,
		cerr.Details{
			Fields: []string{"external_outlet_id"},
			Violations: []cerr.Violation{
				{
					Code:       "FORBIDDEN",
					MessageKey: "error.outlet_is_not_owned_by_the_authenticated_merchant",
					Fields:     []string{"external_outlet_id"},
				},
			},
		},
	)
}

// outletAuthenticatedMismatchError rejects a Partner body outlet that does not
// match the terminal-authenticated outlet.
func outletAuthenticatedMismatchError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeForbidden,
		"error.outlet_does_not_match_authenticated_terminal",
		cause,
		cerr.Details{
			Fields: []string{"external_outlet_id"},
			Violations: []cerr.Violation{
				{
					Code:       "FORBIDDEN",
					MessageKey: "error.outlet_does_not_match_authenticated_terminal",
					Fields:     []string{"external_outlet_id"},
				},
			},
		},
	)
}

// newCheckoutNotAllowedError rejects Partner checkout origination when Merchant
// Reference denies new_checkout_allowed (or marks order-preparation-only).
func newCheckoutNotAllowedError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeForbidden,
		"error.new_checkout_not_allowed",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// merchantNotActiveError rejects checkout creation for a merchant that is not
// currently allowed to offer BNPL.
func merchantNotActiveError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeForbidden,
		"error.merchant_is_not_active_for_bnpl",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutSessionNotFoundError is returned for both missing sessions and
// sessions owned by someone else, so a caller cannot probe for foreign
// checkouts.
func checkoutSessionNotFoundError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeResourceNotFound,
		"error.checkout_session_not_found",
		cause,
		cerr.Details{
			Fields:     []string{"checkout_session_id"},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutCustomerIdentityConflictError blocks continuation when the checkout
// is already bound to a different customer than the authenticated or resolved
// subject. This is an internal identity invariant, not a merchant customer
// binding.
func checkoutCustomerIdentityConflictError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeForbidden,
		"error.checkout_customer_identity_conflict",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutSessionExpiredError reports an elapsed handoff lifetime.
func checkoutSessionExpiredError() error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_session_expired",
		nil,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutSessionNotContinuableError reports a session state that no longer
// accepts customer evaluation.
func checkoutSessionNotContinuableError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_session_cannot_continue_in_its_current_state",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutSessionNotCancelableError reports a session state that cannot be
// canceled.
func checkoutSessionNotCancelableError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_session_cannot_be_canceled_in_its_current_state",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutPaymentInProgressError refuses Cancel while payment/confirmation
// outcome is still owned by Financial Core. Canceling here could race a
// successful payment. Do not use this on Confirm — use confirmation-specific
// errors so clients do not see cancel-worded copy.
func checkoutPaymentInProgressError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_payment_is_in_progress_and_must_be_resolved_first",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutPaymentBlocksExpiryError refuses lazy/background expiry while the
// session is confirming or awaiting an authoritative payment outcome.
func checkoutPaymentBlocksExpiryError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_payment_is_in_progress_and_must_be_resolved_before_expiry",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutConfirmationInProgressError tells Confirm callers that confirmation
// or initial payment fulfillment is still running and a later retry may succeed.
func checkoutConfirmationInProgressError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_confirmation_is_in_progress",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutConfirmationCannotContinueError refuses Confirm when durable state is
// inconsistent or stuck (for example confirming without an owning attempt/saga).
func checkoutConfirmationCannotContinueError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_confirmation_cannot_continue",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutVerificationConflictError reports a Verify request that is not
// acceptable in the current checkout state (wrong status, order mismatch, etc.).
func checkoutVerificationConflictError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_verification_conflict",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutVerificationDeadlinePassedError reports Verify after the stored deadline.
func checkoutVerificationDeadlinePassedError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_verification_deadline_passed",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// paymentLinkCheckoutConflictError describes incompatible terms for a scoped key.
func paymentLinkCheckoutConflictError(cause error) error {
	const messageKey = "error.idempotency_key_conflicts_with_an_existing_request"

	return cerr.NewPublic(
		cerr.CodeIdempotencyConflict,
		messageKey,
		cause,
		cerr.Details{
			Fields: []string{"idempotency_key"},
			Violations: []cerr.Violation{
				{Code: "IDEMPOTENCY_CONFLICT", MessageKey: messageKey, Fields: []string{"idempotency_key"}},
			},
		},
	)
}

// merchantOrderConflictError reports a reused merchant order reference carrying
// different commercial terms. The stored session is never mutated.
func merchantOrderConflictError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeIdempotencyConflict,
		"error.merchant_order_id_conflicts_with_an_existing_checkout_session",
		cause,
		cerr.Details{
			Fields: []string{"merchant_order_id"},
			Violations: []cerr.Violation{
				{
					Code:       "IDEMPOTENCY_CONFLICT",
					MessageKey: "error.merchant_order_id_conflicts_with_an_existing_checkout_session",
					Fields:     []string{"merchant_order_id"},
				},
			},
		},
	)
}

// checkoutSessionCreateUnresolvedConflictError is returned when a concurrent
// create raced and the use case could not reconcile to a stable session.
func checkoutSessionCreateUnresolvedConflictError() error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_session_could_not_be_created_due_to_a_concurrent_conflict",
		nil,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

func checkoutOfferNotReadyError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_offer_is_not_ready",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

func checkoutOfferReconfirmRequiredError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_offer_reconfirm_required",
		cause,
		cerr.Details{
			Fields:     []string{"expected_evaluation_generation"},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutCreditKindSelectionStaleError rejects a Partner credit-kind PUT whose
// expected_evaluation_generation no longer matches the durable session. The
// session is not mutated.
func checkoutCreditKindSelectionStaleError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_credit_kind_selection_stale",
		cause,
		cerr.Details{
			Fields:     []string{"expected_evaluation_generation"},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutOfferUnavailableError is returned when a refreshed evaluation denies
// financing. The CheckoutSession is already transitioned to unavailable; this
// is not a reconfirm_required result and must not carry an unusable offer.
func checkoutOfferUnavailableError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_offer_unavailable",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// isDeterministicOfferNoLongerHonorable reports whether PrepareCheckoutContract
// failed with a known deterministic pre-contract rejection that proves no
// Contract was committed for the current Decision (insufficient credit,
// unusable credit account, or Decision/allocation no longer live).
func isDeterministicOfferNoLongerHonorable(err error) bool {
	if errors.Is(err, merchantadmission.ErrDenied) || errors.Is(err, extcustomer.ErrVerifiedEvidenceRequired) {
		return true
	}

	var appErr *cerr.Error
	if !errors.As(err, &appErr) {
		return false
	}

	switch appErr.MessageKey {
	case "error.insufficient_credit_for_contract",
		"error.credit_account_is_not_usable_for_new_contract",
		"error.checkout_decision_allocation_expired",
		"error.monthly_previous_cycle_unpaid":
		return true
	}

	for _, violation := range appErr.Details.Violations {
		switch violation.Code {
		case "INSUFFICIENT_CREDIT",
			"CREDIT_ACCOUNT_NOT_USABLE",
			"CHECKOUT_DECISION_ALLOCATION_EXPIRED",
			"MONTHLY_PREVIOUS_CYCLE_UNPAID":
			return true
		}
	}

	return false
}

// checkoutOTPRequiredError rejects a confirm that carries no one-time code.
func checkoutOTPRequiredError() error {
	return validationError("REQUIRED", "otp_code", "error.checkout_otp_required")
}

// checkoutOTPInvalidError rejects a malformed or wrong one-time code. The cause
// is kept for logs only and never distinguishes malformed from wrong input.
func checkoutOTPInvalidError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeInvalidArgument,
		"error.checkout_otp_invalid",
		cause,
		cerr.Details{
			Fields: []string{"otp_code"},
			Violations: []cerr.Violation{
				{
					Code:       "INVALID",
					MessageKey: "error.checkout_otp_invalid",
					Fields:     []string{"otp_code"},
				},
			},
		},
	)
}

// checkoutOTPExpiredError reports an issued one-time code past its lifetime.
// The customer must restart the checkout verification to receive a new code.
func checkoutOTPExpiredError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_otp_expired",
		cause,
		cerr.Details{
			Fields:     []string{"otp_code"},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutOTPLockedError reports that the wrong-code budget of the issued
// one-time code is exhausted. Only a fresh code can unlock verification.
func checkoutOTPLockedError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeForbidden,
		"error.checkout_otp_locked",
		cause,
		cerr.Details{
			Fields:     []string{"otp_code"},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutOTPNotRequestedError reports a confirm that arrived before any
// one-time code was issued for the checkout.
func checkoutOTPNotRequestedError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_otp_not_requested",
		cause,
		cerr.Details{
			Fields:     []string{"otp_code"},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutOTPAlreadyConsumedError rejects reuse of a successfully verified OTP.
func checkoutOTPAlreadyConsumedError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_otp_already_consumed",
		cause,
		cerr.Details{
			Fields:     []string{"otp_code"},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutOTPIssuanceNotAllowedError rejects OTP issuance when the Checkout
// state does not permit another code (manual review, completed, etc.).
func checkoutOTPIssuanceNotAllowedError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeConflict,
		"error.checkout_otp_issuance_not_allowed",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutOTPSendCooldownError reports a new OTP requested before the policy
// send cooldown has elapsed.
func checkoutOTPSendCooldownError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeTooManyRequests,
		"error.checkout_otp_send_cooldown",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutOTPSendLimitError reports that the checkout has exhausted its OTP
// send budget under the security policy.
func checkoutOTPSendLimitError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeTooManyRequests,
		"error.checkout_otp_send_limit_reached",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutOTPRateLimitedError reports that a cross-checkout OTP send budget
// (phone or merchant) was exceeded. The public message is intentionally
// generic so clients cannot learn which bucket rejected the request.
func checkoutOTPRateLimitedError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeTooManyRequests,
		"error.checkout_otp_rate_limited",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// checkoutCreditPurchaseUnavailableForPhoneError reports that BNPL cannot
// finance the merchant-asserted phone. The public message stays phone-scoped
// so callers cannot distinguish CRS miss, BNPL profile miss, or suspension.
func checkoutCreditPurchaseUnavailableForPhoneError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeForbidden,
		"error.checkout_credit_purchase_unavailable_for_phone",
		cause,
		cerr.Details{
			Fields:     []string{},
			Violations: []cerr.Violation{},
		},
	)
}

// isCreditPurchaseUnavailableForPhone reports whether err is the merchant-safe
// phone financing rejection.
func isCreditPurchaseUnavailableForPhone(err error) bool {
	var appErr *cerr.Error
	if !errors.As(err, &appErr) {
		return false
	}

	return appErr.MessageKey == "error.checkout_credit_purchase_unavailable_for_phone"
}

// invalidStoredPurchaseChannelError reports corrupt or incomplete persisted
// checkout data rather than treating it as a valid online purchase.
func invalidStoredPurchaseChannelError(op string) error {
	return cerr.InternalError(fmt.Errorf("%s: stored checkout purchase channel is invalid", op))
}

func pointCheckoutNotReadyError(cause error) error {
	return cerr.NewPublic(
		cerr.CodeServiceUnavailable,
		"error.point_payment_link_checkout_not_ready",
		cause,
		cerr.Details{},
	)
}

// checkoutPaymentConfirmationRequiredError keeps the public retry response
// independent of any internal provider or existing token credential.
func checkoutPaymentConfirmationRequiredError() error {
	return cerr.NewPublic(cerr.CodeConflict, "error.checkout_payment_confirmation_required",
		fmt.Errorf("checkout payment retry requires the original checkout confirmation authority"), cerr.Details{Violations: []cerr.Violation{{Code: "CHECKOUT_CONFIRMATION_REQUIRED", MessageKey: "error.checkout_payment_confirmation_required"}}})
}

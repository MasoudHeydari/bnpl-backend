package model

import (
	"database/sql/driver"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Bounds for merchant-supplied checkout session values. They exist so an
// integration cannot store unbounded opaque data behind the hosted checkout
// boundary.
const (
	// MaxCheckoutSessionMerchantOrderIDLength bounds the merchant-owned order reference.
	MaxCheckoutSessionMerchantOrderIDLength = 256

	// MaxCheckoutSessionCustomerReferenceLength bounds the merchant-owned customer reference.
	MaxCheckoutSessionCustomerReferenceLength = 256

	// MaxCheckoutSessionMerchantStateLength bounds the opaque merchant correlation value.
	MaxCheckoutSessionMerchantStateLength = 256

	// MaxCustomerPhoneLength bounds the raw merchant-asserted customer phone
	// string before jurisdiction-specific canonicalization.
	MaxCustomerPhoneLength = 32
)

// CheckoutSessionID is the internal BNPL primary key for a merchant checkout
// session (checkout_sessions.id).
//
// It is INTERNAL only: it is used for foreign keys, locking, and logs, and is
// never exposed to merchants or browsers. Public boundaries address a checkout
// by its CheckoutSessionToken instead.
type CheckoutSessionID uuid.UUID

// ParseCheckoutSessionID parses a CheckoutSessionID from its canonical UUID string form.
func ParseCheckoutSessionID(value string) (CheckoutSessionID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return CheckoutSessionID{}, fmt.Errorf("parse checkout session id: %w", err)
	}

	return CheckoutSessionID(id), nil
}

// UUID returns the underlying uuid.UUID value for boundary conversions.
func (id CheckoutSessionID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical UUID string representation.
func (id CheckoutSessionID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether id is the zero (nil) UUID.
func (id CheckoutSessionID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText implements encoding.TextMarshaler.
func (id CheckoutSessionID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

// UnmarshalText implements encoding.TextUnmarshaler.
func (id *CheckoutSessionID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = CheckoutSessionID(u)

	return nil
}

// Scan implements sql.Scanner.
func (id *CheckoutSessionID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = CheckoutSessionID(u)

	return nil
}

// Value implements driver.Valuer.
func (id CheckoutSessionID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// ConfirmationAttemptID identifies one durable checkout confirmation attempt
// (checkout_sessions.confirmation_attempt_id).
//
// A new attempt is minted when Confirm claims open → confirming. The checkout
// confirmation Saga business key is the attempt id so a compensated prior
// attempt does not block a fresh Confirm after offer refresh.
type ConfirmationAttemptID uuid.UUID

// ParseConfirmationAttemptID parses a ConfirmationAttemptID from its canonical UUID string form.
func ParseConfirmationAttemptID(value string) (ConfirmationAttemptID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return ConfirmationAttemptID{}, fmt.Errorf("parse confirmation attempt id: %w", err)
	}

	return ConfirmationAttemptID(id), nil
}

// UUID returns the underlying uuid.UUID value for boundary conversions.
func (id ConfirmationAttemptID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical UUID string representation.
func (id ConfirmationAttemptID) String() string { return uuid.UUID(id).String() }

// IsZero reports whether id is the zero (nil) UUID.
func (id ConfirmationAttemptID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

// MarshalText implements encoding.TextMarshaler.
func (id ConfirmationAttemptID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

// UnmarshalText implements encoding.TextUnmarshaler.
func (id *ConfirmationAttemptID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = ConfirmationAttemptID(u)

	return nil
}

// Scan implements sql.Scanner.
func (id *ConfirmationAttemptID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = ConfirmationAttemptID(u)

	return nil
}

// Value implements driver.Valuer.
func (id ConfirmationAttemptID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// CheckoutSessionStatus is the lifecycle state of a merchant checkout handoff.
//
// The status describes the checkout conversation, not payment authority.
// A failed Financial Core payment attempt does not terminate the checkout:
// the customer may retry inside the same open session after a retryable failure.
type CheckoutSessionStatus string

const (
	// OpenCheckoutSessionStatus indicates the handoff is usable and the customer may continue checkout.
	OpenCheckoutSessionStatus CheckoutSessionStatus = "open"

	// ConfirmingCheckoutSessionStatus indicates the customer accepted the presented
	// offer and Confirm owns the session while contract/payment initialization runs.
	// Cancel and expiry must not close a confirming session.
	ConfirmingCheckoutSessionStatus CheckoutSessionStatus = "confirming"

	// ProcessingCheckoutSessionStatus indicates an authoritative external payment outcome is pending.
	ProcessingCheckoutSessionStatus CheckoutSessionStatus = "processing"

	// VerifyPendingCheckoutSessionStatus indicates Financial Core success is durable
	// and BNPL awaits explicit merchant Verify. Used for online/pos only — never
	// for payment_link, which auto-completes. It is not successful terminal status.
	VerifyPendingCheckoutSessionStatus CheckoutSessionStatus = "verify_pending"

	// CompletedCheckoutSessionStatus is the successful terminal checkout state.
	// completion_method distinguishes merchant_verified (online/pos Verify) from
	// automatic (payment_link after durable FC success).
	CompletedCheckoutSessionStatus CheckoutSessionStatus = "completed"

	// CancellationPendingCheckoutSessionStatus indicates the merchant missed the
	// verify deadline. Financial compensation is not yet authoritative; contract
	// and credit exposure remain until a future FC refund/reversal path.
	CancellationPendingCheckoutSessionStatus CheckoutSessionStatus = "cancellation_pending"

	// CanceledCheckoutSessionStatus indicates the merchant or customer abandoned the checkout.
	CanceledCheckoutSessionStatus CheckoutSessionStatus = "canceled"

	// ExpiredCheckoutSessionStatus indicates the handoff lifetime elapsed before completion.
	ExpiredCheckoutSessionStatus CheckoutSessionStatus = "expired"

	// UnavailableCheckoutSessionStatus indicates BNPL financing could not be offered
	// for this checkout. Unavailable is terminal for the session; a later eligible
	// purchase requires a new checkout attempt.
	UnavailableCheckoutSessionStatus CheckoutSessionStatus = "unavailable"
)

// CheckoutSessionOrigin records which create path produced a checkout session.
//
// It decides how customer identity is established. External partner sessions
// resolve the Merchant-asserted verified phone through Identity during Partner
// Create, then require OTP later as possession proof and authorization of the
// exact offer generation. Internal sessions are created already bound to a
// resolved customer.
type CheckoutSessionOrigin string

const (
	// ExternalPartnerCheckoutSessionOrigin indicates the session was created by
	// an external merchant through the partner API.
	ExternalPartnerCheckoutSessionOrigin CheckoutSessionOrigin = "external_partner"

	// InternalCheckoutSessionOrigin indicates the session was created by a
	// first-party caller on behalf of a known customer.
	InternalCheckoutSessionOrigin CheckoutSessionOrigin = "internal"
)

// IsValid reports whether the origin is a known canonical value.
func (o CheckoutSessionOrigin) IsValid() bool {
	switch o {
	case ExternalPartnerCheckoutSessionOrigin, InternalCheckoutSessionOrigin:
		return true

	default:
		return false
	}
}

// CheckoutCancellationReason records who abandoned a checkout session.
//
// Merchant-facing status remains "canceled". The reason exists so integration
// events can distinguish customer vs merchant abandonment without inventing
// parallel status values.
type CheckoutCancellationReason string

const (
	// CustomerCanceledCheckoutReason indicates the authenticated customer abandoned checkout.
	CustomerCanceledCheckoutReason CheckoutCancellationReason = "customer_canceled"

	// MerchantCanceledCheckoutReason indicates the owning merchant canceled the checkout.
	MerchantCanceledCheckoutReason CheckoutCancellationReason = "merchant_canceled"

	// TechnicalFailureCheckoutReason indicates BNPL terminated the checkout after
	// verifying there is no successful or unknown financial effect. It must not
	// be used as a stand-in for customer or merchant abandonment.
	TechnicalFailureCheckoutReason            CheckoutCancellationReason = "technical_failure"
	MerchantVerificationTimeoutCheckoutReason CheckoutCancellationReason = "merchant_verification_timeout"
)

// IsValid reports whether the cancellation reason is a known canonical value.
func (r CheckoutCancellationReason) IsValid() bool {
	switch r {
	case CustomerCanceledCheckoutReason,
		MerchantCanceledCheckoutReason,
		TechnicalFailureCheckoutReason, MerchantVerificationTimeoutCheckoutReason:
		return true

	default:
		return false
	}
}

var checkoutSessionStatusTransitions = newStatusTransitionTable(
	"checkout session status",
	map[CheckoutSessionStatus][]CheckoutSessionStatus{
		OpenCheckoutSessionStatus: {
			ConfirmingCheckoutSessionStatus,
			// A replacement checkout payment is submitted against the Contract
			// that is already linked. That handoff returns to processing without
			// minting another ConfirmationAttempt. Authoritative FC success may
			// also enter verify_pending (online/pos) or completed (payment_link)
			// directly when the processing update was lost.
			ProcessingCheckoutSessionStatus,
			VerifyPendingCheckoutSessionStatus,
			CompletedCheckoutSessionStatus,
			CanceledCheckoutSessionStatus,
			ExpiredCheckoutSessionStatus,
			UnavailableCheckoutSessionStatus,
		},
		// confirming owns the session through contract/payment initialization.
		// Safe local termination may cancel it only after financial-safety
		// evidence is verified. Merchant-funding may jump to verify_pending
		// (online/pos) or completed (payment_link); initial-payment advances to
		// processing; a failed init before FC may return to open so the
		// customer can retry Confirm.
		ConfirmingCheckoutSessionStatus: {
			ProcessingCheckoutSessionStatus,
			VerifyPendingCheckoutSessionStatus,
			CompletedCheckoutSessionStatus,
			OpenCheckoutSessionStatus,
			CanceledCheckoutSessionStatus,
			ExpiredCheckoutSessionStatus,
		},
		// processing normally leaves on an authoritative payment outcome.
		// Safe local termination may cancel or expire it only after verified
		// absence of successful/unknown financial effect.
		ProcessingCheckoutSessionStatus: {
			VerifyPendingCheckoutSessionStatus,
			CompletedCheckoutSessionStatus,
			// Retryable payment failure returns the session to open so the
			// customer may confirm again against the same Contract.
			OpenCheckoutSessionStatus,
			CanceledCheckoutSessionStatus,
			ExpiredCheckoutSessionStatus,
		},
		VerifyPendingCheckoutSessionStatus: {
			CompletedCheckoutSessionStatus,
			CancellationPendingCheckoutSessionStatus,
		},
		// Only authoritative FC compensation may terminalize cancellation_pending.
		CancellationPendingCheckoutSessionStatus: {
			CanceledCheckoutSessionStatus,
		},
	},
	[]CheckoutSessionStatus{
		CompletedCheckoutSessionStatus,
		CanceledCheckoutSessionStatus,
		ExpiredCheckoutSessionStatus,
		UnavailableCheckoutSessionStatus,
	},
)

// IsValid reports whether the checkout session status is known by the domain.
func (s CheckoutSessionStatus) IsValid() bool {
	return checkoutSessionStatusTransitions.isValid(s)
}

// CanTransitionTo reports whether the checkout session status may change to next.
func (s CheckoutSessionStatus) CanTransitionTo(next CheckoutSessionStatus) bool {
	return checkoutSessionStatusTransitions.canTransitionTo(s, next)
}

// ValidateTransitionTo returns an error when the checkout session status may not change to next.
func (s CheckoutSessionStatus) ValidateTransitionTo(next CheckoutSessionStatus) error {
	return checkoutSessionStatusTransitions.validateTransitionTo(s, next)
}

// IsTerminal reports whether the checkout session status is terminal.
func (s CheckoutSessionStatus) IsTerminal() bool {
	return checkoutSessionStatusTransitions.isTerminal(s)
}

// AllowsCustomerContinuation reports whether a customer may still evaluate or
// confirm financing inside this checkout session.
func (s CheckoutSessionStatus) AllowsCustomerContinuation() bool {
	return s == OpenCheckoutSessionStatus
}

// BlocksCancelAndExpiry reports whether cancel APIs and the open-session expiry
// job must refuse to close the session because Confirm, payment, merchant
// verification, or pending cancellation owns it.
func (s CheckoutSessionStatus) BlocksCancelAndExpiry() bool {
	switch s {
	case ConfirmingCheckoutSessionStatus,
		ProcessingCheckoutSessionStatus,
		VerifyPendingCheckoutSessionStatus,
		CancellationPendingCheckoutSessionStatus:
		return true

	default:
		return false
	}
}

// IsActiveCheckoutAttempt reports whether the session still occupies the single
// active slot for its merchant order (including post-FC verification windows).
func (s CheckoutSessionStatus) IsActiveCheckoutAttempt() bool {
	switch s {
	case OpenCheckoutSessionStatus,
		ConfirmingCheckoutSessionStatus,
		ProcessingCheckoutSessionStatus,
		VerifyPendingCheckoutSessionStatus,
		CancellationPendingCheckoutSessionStatus:
		return true

	default:
		return false
	}
}

// IsFinanciallySuccessful reports whether durable FC success is recorded on the
// checkout conversation, regardless of completion method.
func (s CheckoutSessionStatus) IsFinanciallySuccessful() bool {
	switch s {
	case VerifyPendingCheckoutSessionStatus,
		CompletedCheckoutSessionStatus,
		CancellationPendingCheckoutSessionStatus:
		return true

	default:
		return false
	}
}

// IsCompleted reports whether the checkout reached successful terminal status.
func (s CheckoutSessionStatus) IsCompleted() bool {
	return s == CompletedCheckoutSessionStatus
}

// CheckoutCompletionMethod records how a completed checkout became terminal.
type CheckoutCompletionMethod string

const (
	// MerchantVerifiedCheckoutCompletionMethod means Partner Verify completed
	// the checkout after verify_pending (online/pos).
	MerchantVerifiedCheckoutCompletionMethod CheckoutCompletionMethod = "merchant_verified"

	// AutomaticCheckoutCompletionMethod means BNPL auto-completed after durable
	// FC success without merchant Verify (payment_link).
	AutomaticCheckoutCompletionMethod CheckoutCompletionMethod = "automatic"
)

// IsValid reports whether the completion method is a known canonical value.
func (m CheckoutCompletionMethod) IsValid() bool {
	switch m {
	case MerchantVerifiedCheckoutCompletionMethod, AutomaticCheckoutCompletionMethod:
		return true

	default:
		return false
	}
}

// CheckoutSession is the merchant integration boundary for one BNPL checkout.
//
// It carries merchant-supplied correlation data and the resolved return
// destination, and links the checkout to the Identity-resolved customer,
// personalized Decision, and eventual Contract. For external checkouts,
// resolving identity does not authorize the purchase: OTP later authorizes the
// exact offer generation. Merchants never receive customer credit facts from
// this record; those remain on the Hosted customer boundary.
type CheckoutSession struct {
	// ID is the internal primary key. It is never exposed to merchants or browsers.
	ID CheckoutSessionID `db:"id" json:"id"`

	// PublicToken is the unguessable public handle shared with merchants and browsers.
	PublicToken CheckoutSessionToken `db:"public_token" json:"public_token"`

	// Origin records which create path produced the session.
	Origin CheckoutSessionOrigin `db:"origin" json:"origin"`

	// MerchantProfileID is the owning merchant BNPL profile primary key.
	MerchantProfileID MerchantProfileID `db:"merchant_profile_id" json:"merchant_profile_id"`

	// MerchantOutletID is the selling point resolved at Partner Create.
	MerchantOutletID MerchantOutletID `db:"merchant_outlet_id" json:"merchant_outlet_id"`

	// PurchaseChannel is the trusted sales channel. Partner Create derives it
	// from the authenticated MerchantTerminal; payment_link is set only by
	// payment-link issuance. It is never taken from the request body.
	PurchaseChannel PurchaseChannel `db:"purchase_channel" json:"purchase_channel"`

	// MerchantTerminalID is the authenticated partner terminal that created the
	// session. Nil for payment_link and internal sessions; required for pos.
	MerchantTerminalID *MerchantTerminalID `db:"merchant_terminal_id" json:"merchant_terminal_id,omitempty"`

	// MerchantPaymentLinkID is the payment-link version that created the
	// session. Required when PurchaseChannel is payment_link; nil otherwise.
	MerchantPaymentLinkID *MerchantPaymentLinkID `db:"merchant_payment_link_id" json:"merchant_payment_link_id,omitempty"`

	// MerchantOrderID is the merchant-owned business order reference. Multiple
	// checkout attempts may share one order after prior attempts terminalize.
	MerchantOrderID string `db:"merchant_order_id" json:"merchant_order_id"`

	// IdempotencyKey uniquely identifies one create request / checkout attempt
	// for the merchant. Replays with the same key and payload return this session.
	IdempotencyKey string `db:"idempotency_key" json:"idempotency_key"`

	// CustomerReference is an optional merchant-owned correlation handle echoed
	// for the merchant's own bookkeeping. It is NOT an identity mapping: BNPL
	// never resolves a customer from it.
	CustomerReference string `db:"customer_reference" json:"customer_reference"`

	// PointPurchaseDescription is the optional buyer note, not a trusted order ID.
	PointPurchaseDescription string `db:"point_purchase_description" json:"description,omitempty"`

	// CustomerPhoneCiphertext is the envelope-encrypted canonical E.164 phone the
	// merchant supplied for OTP verification. Never serialized.
	CustomerPhoneCiphertext *string `db:"customer_phone_ciphertext" json:"-"`

	// CustomerPhoneKeyID identifies the key that encrypted CustomerPhoneCiphertext.
	CustomerPhoneKeyID *string `db:"customer_phone_key_id" json:"-"`

	// CustomerID is the internal customer profile primary key, set once BNPL trusts the customer identity.
	CustomerID *CustomerID `db:"customer_id" json:"customer_id,omitempty"`

	// ReturnDestination is the symbolic name of a pre-registered merchant return destination.
	ReturnDestination string `db:"return_destination" json:"return_destination"`

	// ReturnURL is the absolute URL resolved from ReturnDestination at creation time.
	ReturnURL string `db:"return_url" json:"return_url"`

	// MerchantState is opaque merchant correlation data echoed back on browser return.
	MerchantState string `db:"merchant_state" json:"merchant_state"`

	// RequestedAmountMinor is the checkout amount requested by the merchant in minor units.
	RequestedAmountMinor uint64 `db:"requested_amount_minor" json:"requested_amount_minor"`

	// Currency is the currency of RequestedAmountMinor.
	Currency Currency `db:"currency" json:"currency"`

	// PreferredCreditKind is the merchant-communicated preference. It is
	// advisory only: it may pre-highlight an option but never selects,
	// evaluates, or prices a credit kind. Empty when not communicated.
	PreferredCreditKind CreditKind `db:"preferred_credit_kind" json:"preferred_credit_kind,omitempty"`

	// SelectedCreditKind is the customer-selected credit product. Empty until
	// the customer chooses; no Decision or Offer exists before selection.
	// One checkout may use only one credit account and policy.
	SelectedCreditKind CreditKind `db:"selected_credit_kind" json:"selected_credit_kind,omitempty"`

	// Status is the current checkout session lifecycle state.
	Status CheckoutSessionStatus `db:"status" json:"status"`

	// ConfirmationAttemptID is the active durable confirmation attempt while
	// Status is confirming. Cleared on safe confirming → open reopen.
	ConfirmationAttemptID *ConfirmationAttemptID `db:"confirmation_attempt_id" json:"-"`

	// DecisionID links the personalized checkout Decision created for the bound customer.
	DecisionID *DecisionID `db:"decision_id" json:"decision_id,omitempty"`

	// ContractID links the BNPL contract created from the accepted offer.
	ContractID *ContractID `db:"contract_id" json:"contract_id,omitempty"`

	// CancellationReason records who abandoned the checkout when Status is canceled.
	// Merchant-facing status stays "canceled"; integration events may echo the reason.
	CancellationReason *CheckoutCancellationReason `db:"cancellation_reason" json:"cancellation_reason,omitempty"`

	// EvaluationGeneration increments when a new Decision must be created for this
	// session (for example after the previous offer expired). It is part of the
	// Decision idempotency key so prior Decisions remain immutable history.
	EvaluationGeneration int `db:"evaluation_generation" json:"evaluation_generation"`

	// ExpiresAt is when an open handoff stops being usable.
	ExpiresAt time.Time `db:"expires_at" json:"expires_at"`

	// VerificationPendingAt is when BNPL recorded durable FC success and entered
	// verify_pending. It anchors the merchant verify deadline.
	VerificationPendingAt *time.Time `db:"verification_pending_at" json:"verification_pending_at,omitempty"`

	// VerificationDeadlineAt is the exclusive deadline for merchant Verify.
	VerificationDeadlineAt *time.Time `db:"verification_deadline_at" json:"verification_deadline_at,omitempty"`

	// VerificationPolicyVersion snapshots the compile-time policy that computed
	// VerificationDeadlineAt. Later policy revisions must not rewrite it.
	VerificationPolicyVersion *string `db:"verification_policy_version" json:"verification_policy_version,omitempty"`

	// CompletionMethod is set when Status is completed:
	// merchant_verified (Partner Verify) or automatic (payment_link).
	CompletionMethod *CheckoutCompletionMethod `db:"completion_method" json:"completion_method,omitempty"`

	// MerchantVerifiedAt is when Partner Verify completed the checkout.
	// Set only for completion_method=merchant_verified; equals CompletedAt then.
	MerchantVerifiedAt *time.Time `db:"merchant_verified_at" json:"merchant_verified_at,omitempty"`

	// MerchantVerifiedTerminalID is the authenticated partner terminal that
	// performed Verify. Required for merchant_verified; nil for automatic.
	// Audit evidence only — never an API secret.
	MerchantVerifiedTerminalID *MerchantTerminalID `db:"merchant_verified_terminal_id" json:"merchant_verified_terminal_id,omitempty"`

	// CancellationPendingAt is when Status became cancellation_pending.
	CancellationPendingAt *time.Time `db:"cancellation_pending_at" json:"cancellation_pending_at,omitempty"`

	// CompletedAt is always set when Status is completed. For merchant_verified
	// it equals MerchantVerifiedAt; for automatic it is the auto-complete time.
	// It must never mean FC success alone without terminal completion.
	CompletedAt *time.Time `db:"completed_at" json:"completed_at,omitempty"`

	// CanceledAt is set when Status becomes canceled.
	CanceledAt *time.Time `db:"canceled_at" json:"canceled_at,omitempty"`

	// CreatedAt is when the session row was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// UpdatedAt is when the session row was last modified.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

// IsExpiredAt reports whether the handoff lifetime has elapsed at now.
func (s CheckoutSession) IsExpiredAt(now time.Time) bool {
	return !now.Before(s.ExpiresAt)
}

// IsMerchantVerified reports whether Partner Verify completed this checkout.
func (s CheckoutSession) IsMerchantVerified() bool {
	return s.Status == CompletedCheckoutSessionStatus &&
		s.CompletionMethod != nil &&
		*s.CompletionMethod == MerchantVerifiedCheckoutCompletionMethod
}

// OwnedByOutlet reports whether the session was originated for outletID.
// Partner credentials must use this (with merchant ownership) so Outlet A
// cannot observe or mutate Outlet B resources under the same merchant.
func (s CheckoutSession) OwnedByOutlet(outletID MerchantOutletID) bool {
	return !outletID.IsZero() && s.MerchantOutletID == outletID
}

// MatchesCreateRequest reports whether an idempotent replay carries the same
// commercial terms as the stored session. A mismatch is an idempotency conflict
// and must never mutate the stored session.
func (s CheckoutSession) MatchesCreateRequest(
	outletID MerchantOutletID,
	merchantOrderID string,
	customerReference string,
	returnDestination string,
	merchantState string,
	requestedAmountMinor uint64,
	currency Currency,
) bool {
	return s.MerchantOutletID == outletID &&
		s.MerchantOrderID == merchantOrderID &&
		s.CustomerReference == customerReference &&
		s.ReturnDestination == returnDestination &&
		s.MerchantState == merchantState &&
		s.RequestedAmountMinor == requestedAmountMinor &&
		s.Currency == currency
}

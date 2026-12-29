package model

import (
	"database/sql/driver"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// ContractID uniquely identifies a Contract.
type ContractID uuid.UUID

// ParseContractID parses a ContractID from its canonical string form.
func ParseContractID(value string) (ContractID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return ContractID{}, fmt.Errorf("parse contract id: %w", err)
	}

	return ContractID(id), nil
}

func (id ContractID) UUID() uuid.UUID { return uuid.UUID(id) }

func (id ContractID) String() string { return uuid.UUID(id).String() }

func (id ContractID) IsZero() bool { return uuid.UUID(id) == uuid.Nil }

func (id ContractID) MarshalText() ([]byte, error) { return uuid.UUID(id).MarshalText() }

func (id *ContractID) UnmarshalText(data []byte) error {
	var u uuid.UUID
	if err := u.UnmarshalText(data); err != nil {
		return err
	}

	*id = ContractID(u)

	return nil
}

func (id *ContractID) Scan(src any) error {
	var u uuid.UUID
	if err := u.Scan(src); err != nil {
		return err
	}

	*id = ContractID(u)

	return nil
}

func (id ContractID) Value() (driver.Value, error) { return uuid.UUID(id).Value() }

// ExternalMerchantEntitlementID identifies a merchant entitlement issued by Financial Core.
type ExternalMerchantEntitlementID uuid.UUID

// ParseExternalMerchantEntitlementID validates a nonzero UUID before normalizing it.
// Canonical, compact hexadecimal, braced and urn:uuid: forms are accepted with
// case-insensitive hexadecimal digits and URN prefix. Whitespace is never trimmed.
func ParseExternalMerchantEntitlementID(value string) (ExternalMerchantEntitlementID, error) {
	const op = "model.ParseExternalMerchantEntitlementID"
	// Parse alone accepts any 38-byte wrapper around a valid UUID. Validate
	// the entire representation so malformed financial identifiers are rejected.
	if err := uuid.Validate(value); err != nil {
		return ExternalMerchantEntitlementID{}, fmt.Errorf("%s: invalid UUID: %w", op, err)
	}

	id, err := uuid.Parse(value)
	if err != nil {
		return ExternalMerchantEntitlementID{}, fmt.Errorf("%s: invalid UUID: %w", op, err)
	}

	if id == uuid.Nil {
		return ExternalMerchantEntitlementID{}, fmt.Errorf("%s: UUID must not be zero", op)
	}

	return ExternalMerchantEntitlementID(id), nil
}

// UUID returns the underlying UUID.
func (id ExternalMerchantEntitlementID) UUID() uuid.UUID { return uuid.UUID(id) }

// String returns the canonical UUID representation.
func (id ExternalMerchantEntitlementID) String() string { return id.UUID().String() }

// IsZero reports whether the identifier is absent.
func (id ExternalMerchantEntitlementID) IsZero() bool { return id.UUID() == uuid.Nil }

// MarshalText encodes the canonical UUID.
func (id ExternalMerchantEntitlementID) MarshalText() ([]byte, error) { return id.UUID().MarshalText() }

// UnmarshalText decodes a nonzero UUID.
func (id *ExternalMerchantEntitlementID) UnmarshalText(data []byte) error {
	parsed, err := ParseExternalMerchantEntitlementID(string(data))
	if err != nil {
		return err
	}

	*id = parsed

	return nil
}

// Scan reads a nonzero UUID from a database column.
func (id *ExternalMerchantEntitlementID) Scan(src any) error {
	const op = "model.ExternalMerchantEntitlementID.Scan"
	// uuid.UUID.Scan also uses the permissive Parse for textual values.
	// Route text through the strict parser; preserve support for raw 16-byte
	// UUIDs supplied by a database driver.
	switch value := src.(type) {
	case string:
		return id.UnmarshalText([]byte(value))

	case []byte:
		if len(value) != len(uuid.UUID{}) {
			return id.UnmarshalText(value)
		}
	}

	var value uuid.UUID
	err := value.Scan(src)
	if err != nil {
		return err
	}

	if value == uuid.Nil {
		return fmt.Errorf("%s: UUID must not be zero", op)
	}

	*id = ExternalMerchantEntitlementID(value)

	return nil
}

// Value returns the UUID database value and rejects an absent identifier.
func (id ExternalMerchantEntitlementID) Value() (driver.Value, error) {
	const op = "model.ExternalMerchantEntitlementID.Value"
	if id.IsZero() {
		return nil, fmt.Errorf("%s: UUID must not be zero", op)
	}

	return id.UUID().Value()
}

// ContractStatus identifies the lifecycle state of a BNPL contract.
type ContractStatus string

// Known BNPL contract lifecycle statuses.
const (
	PaymentPendingContractStatus ContractStatus = "payment_pending"
	ActiveContractStatus         ContractStatus = "active"
	CancelingContractStatus      ContractStatus = "canceling"
	CompletedContractStatus      ContractStatus = "completed"
	CanceledContractStatus       ContractStatus = "canceled"
	ExpiredContractStatus        ContractStatus = "expired"
	DefaultedContractStatus      ContractStatus = "defaulted"
)

var contractStatusTransitions = newStatusTransitionTable(
	"contract status",
	map[ContractStatus][]ContractStatus{
		PaymentPendingContractStatus: {
			ActiveContractStatus,
			CanceledContractStatus,
			ExpiredContractStatus,
		},
		ActiveContractStatus: {
			CompletedContractStatus,
			CancelingContractStatus,
			DefaultedContractStatus,
		},
		// canceling → canceled is reserved for authoritative cancellation
		// completion. canceling → active is the compensating transition used
		// only when the cancellation request is definitively rejected before
		// any authoritative cancellation effect is accepted.
		CancelingContractStatus: {
			ActiveContractStatus,
			CanceledContractStatus,
		},
	},
	[]ContractStatus{
		CompletedContractStatus,
		CanceledContractStatus,
		ExpiredContractStatus,
		DefaultedContractStatus,
	},
)

// IsValid reports whether the contract status is known by the domain.
func (s ContractStatus) IsValid() bool {
	return contractStatusTransitions.isValid(s)
}

// CanTransitionTo reports whether the contract status may change to next.
func (s ContractStatus) CanTransitionTo(next ContractStatus) bool {
	return contractStatusTransitions.canTransitionTo(s, next)
}

// ValidateTransitionTo returns an error when the contract status may not change to next.
func (s ContractStatus) ValidateTransitionTo(next ContractStatus) error {
	return contractStatusTransitions.validateTransitionTo(s, next)
}

// IsTerminal reports whether the contract status is terminal.
func (s ContractStatus) IsTerminal() bool {
	return contractStatusTransitions.isTerminal(s)
}

// IsPaymentPending reports whether the contract is in the pre-activation
// financial-fulfillment state: it is waiting for Financial Core success before
// it may become active. That success is either the customer's initial payment
// or, for merchant-funding policies, FC merchant funding / economic
// recognition. It does NOT imply that a PaymentAttempt exists.
func (s ContractStatus) IsPaymentPending() bool {
	return s == PaymentPendingContractStatus
}

// AllowsCustomerPaymentContinuation reports whether ordinary hosted customer
// payment continuation is permitted for this Contract lifecycle status.
// A failed or canceled PaymentAttempt never revives a non-payment-pending Contract.
func (s ContractStatus) AllowsCustomerPaymentContinuation() bool {
	return s.IsPaymentPending()
}

// IsActive reports whether the contract is financially active.
func (s ContractStatus) IsActive() bool {
	return s == ActiveContractStatus
}

// IsCanceling reports whether a cancellation process is in progress. The local
// state may precede external acceptance and remains non-terminal until an
// authoritative cancellation result completes or the process is compensated.
func (s ContractStatus) IsCanceling() bool {
	return s == CancelingContractStatus
}

// IsCanceled reports whether the contract is terminally canceled.
func (s ContractStatus) IsCanceled() bool {
	return s == CanceledContractStatus
}

// ContractCancellationReason identifies why a customer-initiated contract
// cancellation was requested.
//
// Reasons are canonical wire values. Add new constants here when additional
// cancellation reasons become supported; do not scatter magic strings.
type ContractCancellationReason string

const (
	// CustomerRequestedContractCancellationReason means the authenticated
	// customer explicitly requested cancellation of an active contract.
	CustomerRequestedContractCancellationReason           ContractCancellationReason = "customer_requested"
	MerchantVerificationTimeoutContractCancellationReason ContractCancellationReason = "merchant_verification_timeout"
)

// IsValid reports whether the cancellation reason is known by the domain.
func (r ContractCancellationReason) IsValid() bool {
	switch r {
	case CustomerRequestedContractCancellationReason, MerchantVerificationTimeoutContractCancellationReason:
		return true

	default:
		return false
	}
}

// String returns the canonical wire representation of the cancellation reason.
func (r ContractCancellationReason) String() string {
	return string(r)
}

// Contract represents a checkout BNPL contract across its full lifecycle.
type Contract struct {
	// ID uniquely identifies this BNPL contract.
	ID ContractID `db:"id" json:"id"`

	// DecisionID references the checkout decision that created this contract.
	DecisionID DecisionID `db:"decision_id" json:"decision_id"`

	// CheckoutKey is the merchant checkout identity associated with this contract.
	CheckoutKey string `db:"checkout_key" json:"checkout_key"`

	// CustomerID is the internal customer profile primary key for this contract.
	CustomerID CustomerID `db:"customer_id" json:"customer_id"`

	// CreditOwnerID identifies the immutable legal person behind this account.
	CreditOwnerID CreditOwnerID `db:"credit_owner_id" json:"credit_owner_id"`

	// CreditAccountID identifies the credit-capacity account whose exposure this contract consumes.
	CreditAccountID CreditAccountID `db:"credit_account_id" json:"credit_account_id"`

	// MerchantProfileID identifies the merchant BNPL profile for this contract.
	MerchantProfileID MerchantProfileID `db:"merchant_profile_id" json:"merchant_profile_id"`

	// MerchantOutletID optionally identifies the branch profile used for checkout.
	MerchantOutletID *MerchantOutletID `db:"merchant_outlet_id" json:"merchant_outlet_id,omitempty"`

	// PointCheckoutSessionID is set only for a contract bound to immutable point decision evidence.
	PointCheckoutSessionID *CheckoutSessionID `db:"point_checkout_session_id" json:"-"`

	// PurchaseChannel is the trusted sales channel frozen from the checkout decision allocation.
	PurchaseChannel PurchaseChannel `db:"purchase_channel" json:"purchase_channel"`

	// CreditKind is the credit product of the consumed credit account.
	CreditKind CreditKind `db:"credit_kind" json:"credit_kind"`

	// FinancingPlanVersionID identifies the published plan version this contract was sold under.
	FinancingPlanVersionID FinancingPlanVersionID `db:"financing_plan_version_id" json:"financing_plan_version_id"`

	// FinancingPlanCode is the stable plan code snapshot used as the financing_plan_code policy fact.
	FinancingPlanCode string `db:"financing_plan_code" json:"financing_plan_code"`

	// FinancingPlanVersion and FinancingInitialPayment are read projections
	// from the immutable version identified by FinancingPlanVersionID.
	FinancingPlanInstallmentCount int  `db:"plan_installment_count" json:"-"`
	FinancingPlanVersion          int  `db:"plan_version" json:"-"`
	FinancingInitialPayment       bool `db:"plan_initial_payment" json:"-"`

	// AgreementID freezes the merchant_cooperation Agreement copied from the
	// checkout decision allocation at contract creation.
	AgreementID AgreementID `db:"agreement_id" json:"agreement_id"`

	// GuaranteeAgreementID permanently identifies the sponsor instrument.
	GuaranteeAgreementID *AgreementID `db:"guarantee_agreement_id" json:"guarantee_agreement_id,omitempty"`

	// AgreementTemplateID and AgreementTemplateVersion denormalize template
	// evidence from the frozen allocation agreement.
	AgreementTemplateID      AgreementTemplateID `db:"agreement_template_id" json:"agreement_template_id"`
	AgreementTemplateVersion int                 `db:"agreement_template_version" json:"agreement_template_version"`

	// Currency is the currency of all monetary fields on this contract.
	Currency Currency `db:"currency" json:"currency"`

	// RequestedAmountMinor is the original checkout request amount in minor units.
	RequestedAmountMinor uint64 `db:"requested_amount_minor" json:"requested_amount_minor"`

	// ApprovedFinancedAmountMinor is the financed amount approved for the customer.
	ApprovedFinancedAmountMinor uint64 `db:"approved_financed_amount_minor" json:"approved_financed_amount_minor"`

	// UpfrontAmountMinor is the amount the customer must pay up front.
	UpfrontAmountMinor uint64 `db:"upfront_amount_minor" json:"upfront_amount_minor"`

	// InstallmentCount is the number of installments in the contract schedule.
	InstallmentCount int `db:"installment_count" json:"installment_count"`

	// PayableNowAmountMinor is the amount currently due for immediate payment.
	PayableNowAmountMinor uint64 `db:"payable_now_amount_minor" json:"payable_now_amount_minor"`

	// RemainingPrincipalAmountMinor is the outstanding financed principal in minor units.
	RemainingPrincipalAmountMinor uint64 `db:"remaining_principal_amount_minor" json:"remaining_principal_amount_minor"`

	// Status is the current lifecycle state of the contract.
	Status ContractStatus `db:"status" json:"status"`

	// PaymentReference is an optional external payment reference for the contract.
	PaymentReference *string `db:"payment_reference" json:"payment_reference,omitempty"`

	// PaymentID optionally references a local payment orchestration record.
	PaymentID *PaymentAttemptID `db:"payment_id" json:"payment_id,omitempty"`

	// FinancialInvoiceID is the Financial Core invoice id snapshot for checkout payment.
	FinancialInvoiceID *string `db:"financial_invoice_id" json:"financial_invoice_id,omitempty"`

	// FinancialMerchantEntitlementID is the Financial Core merchant entitlement recorded after activation.
	FinancialMerchantEntitlementID *ExternalMerchantEntitlementID `db:"financial_merchant_entitlement_id" json:"financial_merchant_entitlement_id,omitempty"`

	// FinancialReceivableID is the Financial Core receivable created for the financed principal.
	FinancialReceivableID *string `db:"financial_receivable_id" json:"financial_receivable_id,omitempty"`

	// FinancialPaymentIntentID is the Financial Core payment-intent id snapshot.
	FinancialPaymentIntentID *string `db:"financial_payment_intent_id" json:"financial_payment_intent_id,omitempty"`

	// FinancialPaymentAttemptID is the latest Financial Core payment-attempt id snapshot.
	FinancialPaymentAttemptID *string `db:"financial_payment_attempt_id" json:"financial_payment_attempt_id,omitempty"`

	// SuccessfulFinancialPaymentAttemptID is the Financial Core attempt id that succeeded.
	SuccessfulFinancialPaymentAttemptID *string `db:"successful_financial_payment_attempt_id" json:"successful_financial_payment_attempt_id,omitempty"`

	// FinancialPaymentSessionID is the Financial Core payment-session id snapshot.
	FinancialPaymentSessionID *string `db:"financial_payment_session_id" json:"financial_payment_session_id,omitempty"`

	// FinancialPaymentLink is the customer-facing Financial Core payment URL.
	FinancialPaymentLink *string `db:"financial_payment_link" json:"financial_payment_link,omitempty"`

	// FinancialPaymentExpiresAt is when the Financial Core payment session expires.
	FinancialPaymentExpiresAt *time.Time `db:"financial_payment_expires_at" json:"financial_payment_expires_at,omitempty"`

	// FinancialPaymentReusedIdempotentResult reports whether checkout reused an idempotent Financial Core result.
	FinancialPaymentReusedIdempotentResult bool `db:"financial_payment_reused_idempotent_result" json:"financial_payment_reused_idempotent_result"`

	// ExpiresAt is when the pending contract expires if not activated.
	ExpiresAt time.Time `db:"expires_at" json:"expires_at"`

	// ActivatedAt is when the contract became active after its policy-required Financial Core fulfillment completed authoritatively.
	ActivatedAt *time.Time `db:"activated_at" json:"activated_at,omitempty"`

	// CompletedAt is when the contract was fully repaid and closed.
	CompletedAt *time.Time `db:"completed_at" json:"completed_at,omitempty"`

	// CanceledAt is when the contract was canceled.
	CanceledAt *time.Time `db:"canceled_at" json:"canceled_at,omitempty"`

	// CancellationIdempotencyKey is the client idempotency key for contract cancellation.
	CancellationIdempotencyKey *string `db:"cancellation_idempotency_key" json:"cancellation_idempotency_key,omitempty"`

	// CancellationReason identifies why cancellation was requested.
	CancellationReason *ContractCancellationReason `db:"cancellation_reason" json:"cancellation_reason,omitempty"`

	// CancellationRequestFingerprint fingerprints the cancellation request for reuse detection.
	CancellationRequestFingerprint *string `db:"cancellation_request_fingerprint" json:"cancellation_request_fingerprint,omitempty"`

	// CancellationRequestedAt is when cancellation was requested.
	CancellationRequestedAt *time.Time `db:"cancellation_requested_at" json:"cancellation_requested_at,omitempty"`

	// CancellationFinancialCoreIdempotencyKey is the Financial Core idempotency key for cancel.
	CancellationFinancialCoreIdempotencyKey *string `db:"cancellation_financial_core_idempotency_key" json:"cancellation_financial_core_idempotency_key,omitempty"`

	// CancellationTenantID is the tenant correlation id retained for cancellation Saga work.
	CancellationTenantID *TenantID `db:"cancellation_tenant_id" json:"-"`

	// CancellationContextID is the context correlation id retained for cancellation Saga work.
	CancellationContextID *ContextID `db:"cancellation_context_id" json:"-"`

	// CancellationFinancialCoreAcceptedAt is when Financial Core accepted the cancel request.
	CancellationFinancialCoreAcceptedAt *time.Time `db:"cancellation_financial_core_accepted_at" json:"-"`

	// CreatedAt is when the contract was created.
	CreatedAt time.Time `db:"created_at" json:"created_at"`

	// UpdatedAt is when the contract was last modified.
	UpdatedAt time.Time `db:"updated_at" json:"updated_at"`
}

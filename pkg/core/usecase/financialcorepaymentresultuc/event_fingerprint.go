package financialcorepaymentresultuc

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const financialCorePaymentResultFingerprintVersion = "financial-core-payment-result:v1:"

type canonicalPaymentResultFingerprint struct {
	SourceService             string                         `json:"source_service"`
	EventID                   string                         `json:"event_id"`
	EventType                 string                         `json:"event_type"`
	EventVersion              string                         `json:"event_version"`
	PaymentPurpose            string                         `json:"payment_purpose"`
	SourceType                string                         `json:"source_type,omitempty"`
	SourceID                  string                         `json:"source_id,omitempty"`
	InvoiceID                 string                         `json:"invoice_id,omitempty"`
	FinancialPaymentIntentID  string                         `json:"financial_payment_intent_id"`
	FinancialPaymentAttemptID string                         `json:"financial_payment_attempt_id"`
	PaymentSessionID          string                         `json:"payment_session_id,omitempty"`
	ContractID                string                         `json:"contract_id,omitempty"`
	InstallmentID             string                         `json:"installment_id,omitempty"`
	Status                    string                         `json:"status"`
	AmountMinor               uint64                         `json:"amount_minor"`
	Currency                  string                         `json:"currency"`
	PaidAt                    string                         `json:"paid_at,omitempty"`
	EventOccurredAt           string                         `json:"event_occurred_at,omitempty"`
	FailureCode               string                         `json:"failure_code,omitempty"`
	CheckoutAccounting        *checkoutAccountingObservation `json:"checkout_accounting,omitempty"`
}

type checkoutReportedMoney struct {
	amount   uint64
	currency model.Currency
	paidAt   time.Time
}

func (uc *UseCase) paymentResultPayloadFingerprint(
	input ProcessInput,
	purpose model.FinancialCorePaymentPurpose,
) (string, error) {
	return uc.paymentResultFingerprint(input, purpose, false)
}

func (uc *UseCase) paymentResultFingerprint(
	input ProcessInput,
	purpose model.FinancialCorePaymentPurpose,
	legacyRecovery bool,
) (string, error) {
	const op = "financialcorepaymentresultuc.UseCase.paymentResultFingerprint"

	status := canonicalPaymentStatus(input)
	identity := input.reportedCheckoutIdentity()

	canonical := canonicalPaymentResultFingerprint{
		SourceService:             input.SourceService,
		EventID:                   input.EventID,
		EventType:                 input.EventType,
		EventVersion:              input.EventVersion,
		PaymentPurpose:            string(purpose),
		SourceType:                input.SourceType,
		SourceID:                  input.SourceID,
		InvoiceID:                 identity.invoice,
		FinancialPaymentIntentID:  input.PaymentIntentID,
		FinancialPaymentAttemptID: identity.attempt,
		PaymentSessionID:          identity.session,
		Status:                    status,
		AmountMinor:               input.PaidAmountMinor,
		Currency:                  input.Currency.String(),
		CheckoutAccounting:        input.checkoutAccounting,
	}

	if !input.ContractID.IsZero() {
		canonical.ContractID = input.ContractID.String()
	}

	if !input.InstallmentID.IsZero() {
		canonical.InstallmentID = input.InstallmentID.String()
	}

	paidAt := input.PaidAt
	if reported := input.checkoutReportedMoney; reported != nil {
		canonical.AmountMinor = reported.amount
		canonical.Currency = reported.currency.String()
		paidAt = reported.paidAt
	}

	if !paidAt.IsZero() {
		canonical.PaidAt = paidAt.UTC().Format(time.RFC3339Nano)
	}

	// Recovery wake-ups use attempt + generation, not the invocation's clock.
	// Keep the Financial Core outcome in the fingerprint, but not poll time.
	if !input.EventOccurredAt.IsZero() && (legacyRecovery || input.EventType != PaymentStatusRecoveryEventType) {
		canonical.EventOccurredAt = input.EventOccurredAt.UTC().Format(time.RFC3339Nano)
	}

	if input.FailureCode != nil {
		canonical.FailureCode = *input.FailureCode
	}

	raw, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("%s: marshal canonical payment result fingerprint: %w", op, err)
	}

	canonicalData := append([]byte(financialCorePaymentResultFingerprintVersion), raw...)

	value, err := uc.fingerprintHasher.Hash(string(canonicalData))
	if err != nil {
		return "", fmt.Errorf("%s: hash fingerprint: %w", op, err)
	}

	if err := value.Validate(); err != nil {
		return "", fmt.Errorf("%s: validate fingerprint: %w", op, err)
	}

	return value.String(), nil
}

// matchesLegacyRecoveryFingerprint recognizes only old BNPL recovery envelopes
// with all the same command and authoritative result facts. Earlier binaries
// included the first poll timestamp in the hash; the timestamp survives in
// the locked inbox payload and is used only for this exact compatibility check.
func (uc *UseCase) matchesLegacyRecoveryFingerprint(
	row model.Inbox,
	input ProcessInput,
	purpose model.FinancialCorePaymentPurpose,
) (bool, error) {
	if input.EventType != PaymentStatusRecoveryEventType ||
		input.EventVersion != paymentStatusRecoveryEventVersion ||
		input.SourceService != PaymentStatusRecoverySourceService ||
		row.EventID != input.EventID || row.EventType != input.EventType ||
		row.EventVersion != input.EventVersion || row.SourceService != input.SourceService {
		return false, nil
	}

	recoveredAt, valid := legacyRecoveryTimestamp(row.Payload, input, purpose)
	if !valid {
		return false, nil
	}

	input.EventOccurredAt = recoveredAt
	legacy, err := uc.paymentResultFingerprint(input, purpose, true)
	if err != nil {
		return false, err
	}

	return legacy == row.PayloadFingerprint, nil
}

// legacyRecoveryTimestamp parses candidate legacy evidence. Malformed or
// unrelated evidence is a non-match, not a transient hashing failure.
func legacyRecoveryTimestamp(
	payload []byte,
	input ProcessInput,
	purpose model.FinancialCorePaymentPurpose,
) (time.Time, bool) {
	var saved struct {
		EventID          string    `json:"event_id"`
		EventType        string    `json:"event_type"`
		PaymentAttemptID string    `json:"payment_attempt_id"`
		PaymentIntentID  string    `json:"payment_intent_id"`
		Purpose          string    `json:"purpose"`
		Generation       int       `json:"recovery_generation"`
		RecoveredAt      time.Time `json:"recovered_at"`
	}

	err := json.Unmarshal(payload, &saved)
	if err != nil {
		return time.Time{}, false
	}

	attemptID, err := model.ParsePaymentAttemptID(saved.PaymentAttemptID)
	if err != nil || attemptID.IsZero() || saved.Generation <= 0 ||
		paymentStatusRecoveryEventID(attemptID, saved.Generation) != input.EventID ||
		saved.EventID != input.EventID || saved.EventType != input.EventType ||
		saved.PaymentIntentID != input.PaymentIntentID || saved.Purpose != string(purpose) ||
		saved.RecoveredAt.IsZero() {
		return time.Time{}, false
	}

	return saved.RecoveredAt, true
}

package checkoutpayment

import (
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// AdmitSepRetryInput carries the authenticated workload's explicit consent
// for retrying a specific predecessor of the same stable business source.
type AdmitSepRetryInput struct {
	SourceType               string
	SourceID                 string
	SourceVersion            *int64
	PreviousPaymentIntentID  string
	PreviousPaymentAttemptID string
	Consent                  model.SepRetryConsent
}

func (i AdmitSepRetryInput) Validate() error {
	const op = "checkoutpayment.AdmitSepRetryInput.Validate"

	if err := i.Consent.Validate(); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	if strings.TrimSpace(i.SourceType) == "" || strings.TrimSpace(i.SourceID) == "" ||
		(i.SourceVersion != nil && *i.SourceVersion < 1) ||
		!isSEPIdentifier(i.PreviousPaymentIntentID) || !isSEPIdentifier(i.PreviousPaymentAttemptID) {
		return fmt.Errorf("%s: invalid source or predecessor identity", op)
	}

	return nil
}

// CreateSepReplacementCheckoutInput keeps the original checkout economics
// separate from the exact FC admission to consume. It is not ordinary Create.
type CreateSepReplacementCheckoutInput struct {
	Checkout                CreateCheckoutPaymentInput
	PreviousPaymentIntentID string
	AdmissionID             string
	Mode                    model.SepRetryMode
}

func (i CreateSepReplacementCheckoutInput) Validate() error {
	const op = "checkoutpayment.CreateSepReplacementCheckoutInput.Validate"

	if i.Mode.DisclosureVersion() == "" || !isSEPIdentifier(i.PreviousPaymentIntentID) ||
		!isSEPIdentifier(i.AdmissionID) || i.Checkout.ProviderCode != "sep" {
		return fmt.Errorf("%s: explicit SEP provider, admission, predecessor and mode are required", op)
	}

	return nil
}

func isSEPIdentifier(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}

// SepRetryFailureReason preserves only documented ErrorInfo reasons, never
// inferred from a human-readable provider diagnostic.
type SepRetryFailureReason string

const (
	SepRetryUnauthenticated    SepRetryFailureReason = "financial.sep_retry.unauthenticated"
	SepRetryForbidden          SepRetryFailureReason = "financial.sep_retry.forbidden"
	SepRetryInvalidRequest     SepRetryFailureReason = "financial.sep_retry.invalid_request"
	SepRetryNotFound           SepRetryFailureReason = "financial.sep_retry.not_found"
	SepRetryOperationConflict  SepRetryFailureReason = "financial.sep_retry.operation_conflict"
	SepRetryNotEnabled         SepRetryFailureReason = "financial.sep_retry.not_enabled"
	SepRetryRiskPolicyDisabled SepRetryFailureReason = "financial.sep_retry.risk_policy_disabled"
	SepRetryNotEligible        SepRetryFailureReason = "financial.sep_retry.not_eligible"
	SepRetryOutcomeUnavailable SepRetryFailureReason = "financial.sep_retry.outcome_unavailable"
)

func (r SepRetryFailureReason) IsValid() bool {
	switch r {
	case SepRetryUnauthenticated, SepRetryForbidden, SepRetryInvalidRequest, SepRetryNotFound,
		SepRetryOperationConflict, SepRetryNotEnabled, SepRetryRiskPolicyDisabled, SepRetryNotEligible,
		SepRetryOutcomeUnavailable:
		return true

	default:
		return false
	}
}

package model

import (
	"errors"
	"fmt"
	"regexp"
)

// Merchant participation and eligibility decision reason codes are stable
// machine-readable identifiers recorded on governed merchant lifecycle
// decisions. Approving a participation request never activates credit sales;
// activation additionally requires a valid cooperation agreement, approved
// financing and channel eligibility, and the local BNPL status gates.
const (
	// MerchantParticipationApprovedDecisionReason records approval of a
	// participation request. It does not activate credit sales.
	MerchantParticipationApprovedDecisionReason = "MERCHANT_PARTICIPATION_APPROVED"

	// MerchantParticipationRejectedDecisionReason records rejection of a
	// participation request when the reviewer supplies no more specific code.
	MerchantParticipationRejectedDecisionReason = "MERCHANT_PARTICIPATION_REJECTED"

	// MerchantFinancingEligibilityApprovedDecisionReason records approval of a
	// merchant financing plan eligibility.
	MerchantFinancingEligibilityApprovedDecisionReason = "MERCHANT_FINANCING_ELIGIBILITY_APPROVED"

	// MerchantFinancingEligibilityRejectedDecisionReason records rejection of
	// a merchant financing plan eligibility request.
	MerchantFinancingEligibilityRejectedDecisionReason = "MERCHANT_FINANCING_ELIGIBILITY_REJECTED"

	// MerchantFinancingEligibilitySuspendedDecisionReason records suspension
	// of an approved merchant financing plan eligibility.
	MerchantFinancingEligibilitySuspendedDecisionReason = "MERCHANT_FINANCING_ELIGIBILITY_SUSPENDED"

	// MerchantFinancingEligibilityRevokedDecisionReason records revocation of
	// a merchant financing plan eligibility.
	MerchantFinancingEligibilityRevokedDecisionReason = "MERCHANT_FINANCING_ELIGIBILITY_REVOKED"

	// MerchantChannelEligibilityApprovedDecisionReason records approval of a
	// merchant purchase channel eligibility.
	MerchantChannelEligibilityApprovedDecisionReason = "MERCHANT_CHANNEL_ELIGIBILITY_APPROVED"

	// MerchantChannelEligibilityRejectedDecisionReason records rejection of a
	// merchant purchase channel eligibility request.
	MerchantChannelEligibilityRejectedDecisionReason = "MERCHANT_CHANNEL_ELIGIBILITY_REJECTED"

	// MerchantChannelEligibilitySuspendedDecisionReason records suspension of
	// an approved merchant purchase channel eligibility.
	MerchantChannelEligibilitySuspendedDecisionReason = "MERCHANT_CHANNEL_ELIGIBILITY_SUSPENDED"

	// MerchantChannelEligibilityRevokedDecisionReason records revocation of a
	// merchant purchase channel eligibility.
	MerchantChannelEligibilityRevokedDecisionReason = "MERCHANT_CHANNEL_ELIGIBILITY_REVOKED"
)

// MaxDecisionReasonCodes bounds reviewer-supplied reason codes per decision.
const MaxDecisionReasonCodes = 10

// ErrInvalidDecisionReasonCode is returned when a reviewer-supplied reason
// code is not a stable upper-snake-case identifier.
var ErrInvalidDecisionReasonCode = errors.New("invalid decision reason code")

var decisionReasonCodePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{2,63}$`)

// ValidateDecisionReasonCodes checks reviewer-supplied reason codes: at most
// MaxDecisionReasonCodes distinct upper-snake-case identifiers.
func ValidateDecisionReasonCodes(codes []string) error {
	const op = "model.ValidateDecisionReasonCodes"

	if len(codes) > MaxDecisionReasonCodes {
		return fmt.Errorf("%s: %w: too many reason codes", op, ErrInvalidDecisionReasonCode)
	}

	seen := make(map[string]struct{}, len(codes))

	for _, code := range codes {
		if !decisionReasonCodePattern.MatchString(code) {
			return fmt.Errorf("%s: %w: %q", op, ErrInvalidDecisionReasonCode, code)
		}

		if _, dup := seen[code]; dup {
			return fmt.Errorf("%s: %w: duplicate %q", op, ErrInvalidDecisionReasonCode, code)
		}

		seen[code] = struct{}{}
	}

	return nil
}

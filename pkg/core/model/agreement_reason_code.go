package model

// Agreement decision reason codes are stable machine-readable identifiers
// recorded on governed agreement lifecycle decisions.
const (
	// AgreementGeneratedDecisionReason records that an agreement document was
	// rendered from a published template and now awaits signer acceptance.
	AgreementGeneratedDecisionReason = "AGREEMENT_GENERATED"

	// AgreementActivatedDecisionReason records activation after every required
	// signer accepted the exact document.
	AgreementActivatedDecisionReason = "AGREEMENT_ACTIVATED"

	// AgreementExpiredDecisionReason records the end of the validity window.
	AgreementExpiredDecisionReason = "AGREEMENT_EXPIRED"

	// AgreementTerminatedDecisionReason records an administrative termination.
	AgreementTerminatedDecisionReason = "AGREEMENT_TERMINATED"
)

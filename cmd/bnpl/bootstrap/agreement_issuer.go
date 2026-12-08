package bootstrap

import (
	"os"
	"strconv"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// agreementIssuerFactsFromEnvironment loads deployment-controlled identity
// rather than trusting an agreement request body. Missing/invalid settings
// disable legal issuance without preventing historical reads or repayment.
func agreementIssuerFactsFromEnvironment() model.AgreementPartyFacts {
	revision, err := strconv.ParseInt(strings.TrimSpace(os.Getenv("BNPL_AGREEMENT_ISSUER_REVISION")), 10, 64)
	if err != nil {
		return model.AgreementPartyFacts{}
	}

	return model.AgreementPartyFacts{
		LegalName:      strings.TrimSpace(os.Getenv("BNPL_AGREEMENT_ISSUER_LEGAL_NAME")),
		RegistrationID: strings.TrimSpace(os.Getenv("BNPL_AGREEMENT_ISSUER_REGISTRATION_ID")),
		ExternalID:     strings.TrimSpace(os.Getenv("BNPL_AGREEMENT_ISSUER_ID")),
		Source:         "bnpl_issuer_configuration", SourceRevision: revision,
	}
}

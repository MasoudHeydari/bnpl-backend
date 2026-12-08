package config

import (
	"strconv"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// AgreementIssuer holds the deployment-controlled identity used for new agreements.
type AgreementIssuer struct {
	ExternalID     string `yaml:"external_id"`
	LegalName      string `yaml:"legal_name"`
	RegistrationID string `yaml:"registration_id"`
	Revision       string `yaml:"revision"`
}

// PartyFacts converts the configured issuer to authoritative domain evidence.
// Absent or invalid values do not permit new issuance. They must not stop
// historical reads, repayment, or reconciliation at startup.
func (c AgreementIssuer) PartyFacts() model.AgreementPartyFacts {
	revision, err := strconv.ParseInt(strings.TrimSpace(c.Revision), 10, 64)
	if err != nil {
		return model.AgreementPartyFacts{}
	}

	facts := model.AgreementPartyFacts{
		ExternalID:     strings.TrimSpace(c.ExternalID),
		LegalName:      strings.TrimSpace(c.LegalName),
		RegistrationID: strings.TrimSpace(c.RegistrationID),
		Source:         "bnpl_issuer_configuration",
		SourceRevision: revision,
	}
	if err := facts.Validate(); err != nil {
		return model.AgreementPartyFacts{}
	}

	return facts
}

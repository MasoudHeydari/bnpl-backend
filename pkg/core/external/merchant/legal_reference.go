package merchant

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// LegalReferenceClient is restricted independently of commercial reference reads.
type LegalReferenceClient interface {
	GetMerchantLegalReference(context.Context, model.ExternalMerchantID, model.ExternalSubjectID) (LegalReference, error)
}

// LegalReference contains validated, sensitive evidence for agreement issuance only.
type LegalReference struct {
	MerchantID           model.ExternalMerchantID
	ContractingSubjectID model.ExternalSubjectID
	LegalDataVersion     string
	EvidenceReference    string
	VerifiedAt           time.Time
	ObservedAt           time.Time
	ValidUntil           *time.Time
	Individual           *IndividualLegalParty
	Company              *CompanyLegalParty
	LegalAddress         *string
	PostalCode           *string
}

// IndividualLegalParty holds verified legal facts, preserving leading zeroes.
type IndividualLegalParty struct {
	GivenName    string
	FamilyName   string
	NationalCode string
}

// CompanyLegalParty holds verified legal facts, distinct from a trade name.
type CompanyLegalParty struct {
	RegisteredName     string
	NationalIdentifier string
	RegistrationNumber *string
}

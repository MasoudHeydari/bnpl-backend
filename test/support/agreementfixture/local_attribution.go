package agreementfixture

import (
	"encoding/json"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// MerchantPartySnapshot builds complete, synthetic legal evidence for read projections.
func MerchantPartySnapshot(merchant model.ExternalMerchantID, subject model.ExternalSubjectID, version int64, verifiedAt time.Time) (json.RawMessage, error) {
	return json.Marshal(model.AgreementPartySnapshot{
		Schema: model.AgreementSnapshotVersion,
		Name:   "Synthetic merchant",
		Counterparty: model.AgreementPartyFacts{
			LegalName:       "Synthetic merchant",
			Source:          "merchant_legal_reference_v1",
			MerchantVersion: version,
			MerchantLegal: &model.MerchantAgreementLegalFacts{
				MerchantID:         merchant,
				SubjectID:          subject,
				Kind:               "company",
				NationalIdentifier: "11111111111",
				LegalDataVersion:   "fixture-v1",
				EvidenceReference:  "fixture",
				VerifiedAt:         verifiedAt,
			},
		},
		Issuer: model.AgreementPartyFacts{
			LegalName:      "Synthetic issuer",
			Source:         "fixture",
			SourceRevision: 1,
			ExternalID:     SeedActorSubjectID.String(),
			RegistrationID: "fixture-issuer",
		},
	})
}

package agreementrs

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/stretchr/testify/require"
)

// The previous authority endpoints serialized model.SigningAuthority directly.
// Compare the explicit transport projection to that exact historical wire shape
// to detect changes in omission, precision, enum/UUID, RawMessage or timestamps.
func TestSigningAuthorityProjectionPreservesWireContract(t *testing.T) {
	now := time.Date(2026, 12, 28, 8, 7, 6, 123456789, time.FixedZone("test", 12600))
	subject := model.SubjectID(uuid.New())
	authority := model.SigningAuthorityID(uuid.New())
	decision := model.DecisionID(uuid.New())
	populated := model.SigningAuthority{
		ID:                 authority,
		SubjectID:          subject,
		PartyType:          model.AgreementPartyType("merchant"),
		PartyID:            uuid.New(),
		Title:              "مدیرعامل",
		AuthorityScope:     "exact source text",
		Scope:              json.RawMessage(`{"nested":[{"money":18446744073709551615}],"nil":null}`),
		EvidenceSHA256:     "checksum",
		EvidenceSource:     "source",
		SubmittedBy:        &subject,
		ValidatedBy:        &subject,
		ValidatedAt:        &now,
		SupersedesID:       &authority,
		ValidFrom:          now,
		ValidTo:            &now,
		EvidenceReference:  "record",
		EvidenceStorageKey: "private-storage-already-omitted",
		Status:             model.SigningAuthorityStatus("active"),
		ReviewedBy:         &subject,
		ReviewedAt:         &now,
		LastDecisionID:     &decision,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	for name, row := range map[string]model.SigningAuthority{"zero": {}, "all_fields": populated, "explicit_raw_null": {Scope: json.RawMessage("null")}} {
		t.Run(name, func(t *testing.T) {
			baseline, err := json.Marshal(row)
			require.NoError(t, err)
			actual, err := json.Marshal(toSigningAuthorityResponse(row))
			require.NoError(t, err)
			require.Equal(t, strings.NewReplacer(`"subject_id":`, `"signer_subject_id":`, `"valid_to":`, `"valid_until":`, `"supersedes_id":`, `"supersedes_signing_authority_id":`).Replace(string(baseline)), string(actual))
			require.NotContains(t, string(actual), "private-storage-already-omitted")
		})
	}
	for name, rows := range map[string][]model.SigningAuthority{"nil": nil, "empty": {}, "one": {populated}} {
		t.Run(name, func(t *testing.T) {
			baseline, err := json.Marshal(rows)
			require.NoError(t, err)
			actual, err := json.Marshal(toSigningAuthorityResponses(rows))
			require.NoError(t, err)
			require.Equal(t, strings.NewReplacer(`"subject_id":`, `"signer_subject_id":`, `"valid_to":`, `"valid_until":`, `"supersedes_id":`, `"supersedes_signing_authority_id":`).Replace(string(baseline)), string(actual))
		})
	}
}

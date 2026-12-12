package config

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestAgreementIssuerPartyFacts(t *testing.T) {
	const document = `usecases:
  agreement_issuer:
    external_id: "${BNPL_AGREEMENT_ISSUER_ID}"
    legal_name: "${BNPL_AGREEMENT_ISSUER_LEGAL_NAME}"
    registration_id: "${BNPL_AGREEMENT_ISSUER_REGISTRATION_ID}"
    revision: "${BNPL_AGREEMENT_ISSUER_REVISION}"`
	t.Setenv("BNPL_AGREEMENT_ISSUER_ID", " issuer-test ")
	t.Setenv("BNPL_AGREEMENT_ISSUER_LEGAL_NAME", " صادرکننده نمونه ")
	t.Setenv("BNPL_AGREEMENT_ISSUER_REGISTRATION_ID", " 000123 ")

	for _, tc := range []struct {
		revision string
		valid    bool
	}{
		{"2", true},
		{"", false},
		{"abc", false},
		{"0", false},
		{"-1", false},
	} {
		t.Run("revision="+tc.revision, func(t *testing.T) {
			t.Setenv("BNPL_AGREEMENT_ISSUER_REVISION", tc.revision)
			var cfg Config
			require.NoError(t, yaml.Unmarshal([]byte(os.ExpandEnv(document)), &cfg))

			got := cfg.Usecases.AgreementIssuer.PartyFacts()
			if tc.valid {
				require.NoError(t, got.Validate())
				require.Equal(t, "issuer-test", got.ExternalID)
				require.Equal(t, "صادرکننده نمونه", got.LegalName)
				require.Equal(t, "000123", got.RegistrationID)
				require.EqualValues(t, 2, got.SourceRevision)
				return
			}

			require.Equal(t, model.AgreementPartyFacts{}, got)
		})
	}
}

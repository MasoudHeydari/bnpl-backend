//go:build development && integration

package merchantadmission_test

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestPostgreSQLMerchantAdmissionRequiresFrozenAttributionAcrossChannels(t *testing.T) {
	for _, channel := range []model.PurchaseChannel{
		model.OnlinePurchaseChannel,
		model.POSPurchaseChannel,
		model.PaymentLinkPurchaseChannel,
	} {
		t.Run(string(channel)+"/matching_reference", func(t *testing.T) {
			f := setup(t, channel)
			require.NoError(t, f.check())

			f.evidence.ContractingSubjectID = model.ExternalSubjectID{}
			assertOriginationDeniedWithUnchangedAgreement(t, f)
		})
		t.Run(string(channel)+"/historical_snapshot", func(t *testing.T) {
			f := setupWithPartySnapshot(t, channel, func(*model.AgreementPartySnapshot) string {
				return "{}"
			})
			assertOriginationDeniedWithUnchangedAgreement(t, f)
		})
	}
}

func TestPostgreSQLMerchantAdmissionRejectsInvalidFrozenLegalFacts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		alter func(*model.AgreementPartySnapshot)
	}{
		{name: "missing_legal_attribution", alter: func(s *model.AgreementPartySnapshot) {
			s.Counterparty.MerchantLegal = nil
		}},
		{name: "zero_frozen_merchant", alter: func(s *model.AgreementPartySnapshot) {
			s.Counterparty.MerchantLegal.MerchantID = model.ExternalMerchantID{}
		}},
		{name: "zero_frozen_subject", alter: func(s *model.AgreementPartySnapshot) {
			s.Counterparty.MerchantLegal.SubjectID = model.ExternalSubjectID{}
		}},
		{name: "wrong_frozen_merchant", alter: func(s *model.AgreementPartySnapshot) {
			s.Counterparty.MerchantLegal.MerchantID = model.ExternalMerchantID(uuid.New())
		}},
		{name: "wrong_frozen_subject", alter: func(s *model.AgreementPartySnapshot) {
			s.Counterparty.MerchantLegal.SubjectID = model.ExternalSubjectID(uuid.New())
		}},
		{name: "incomplete_frozen_provenance", alter: func(s *model.AgreementPartySnapshot) {
			s.Counterparty.MerchantLegal.EvidenceReference = ""
		}},
		{name: "unsupported_frozen_schema", alter: func(s *model.AgreementPartySnapshot) {
			s.Schema++
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupWithPartySnapshot(t, model.OnlinePurchaseChannel, func(s *model.AgreementPartySnapshot) string {
				tc.alter(s)
				raw, err := json.Marshal(s)
				require.NoError(t, err)
				return string(raw)
			})
			assertOriginationDeniedWithUnchangedAgreement(t, f)
		})
	}
}

func assertOriginationDeniedWithUnchangedAgreement(t *testing.T, f *fixture) {
	t.Helper()

	err := f.check()
	require.ErrorIs(t, err, merchantadmission.ErrDenied)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

	var activeWithOriginalEvidence bool
	require.NoError(t, f.pool.QueryRow(
		f.ctx,
		`SELECT status='active' AND governing_since IS NOT NULL AND party_snapshot=$2::jsonb FROM agreements WHERE id=$1`,
		f.allocation.AgreementID,
		f.partySnapshot,
	).Scan(&activeWithOriginalEvidence))
	require.True(t, activeWithOriginalEvidence, "admission denial must not rewrite legal evidence or governing status")
}

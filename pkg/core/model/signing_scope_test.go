package model_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestSigningAuthorityExactScopedAgreement(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	partner := model.BusinessPartnerID(uuid.New())
	subject := model.SubjectID(uuid.New())
	submitter := model.SubjectID(uuid.New())
	reviewer := model.SubjectID(uuid.New())
	at := now.Add(-time.Minute)
	end := now.Add(time.Hour)
	digest := strings.Repeat("a", 64)
	scope := json.RawMessage(`{"version":1,"agreement_type":"organizational_credit_guarantee","currency":"IRR","max_amount_minor":1000,"minimum_signers":2}`)
	authority := model.SigningAuthority{
		SubjectID: subject, PartyID: partner.UUID(), PartyType: model.BusinessPartnerAgreementPartyType,
		Status: model.ApprovedSigningAuthorityStatus, Scope: scope, ValidFrom: at, ValidTo: &end,
		SubmittedBy: &submitter, ValidatedBy: &submitter, ValidatedAt: &at, ReviewedBy: &reviewer, ReviewedAt: &at,
		EvidenceSource: "registry", EvidenceReference: "ref", EvidenceSHA256: digest, EvidenceStorageKey: model.SigningAuthorityEvidenceKey(digest),
	}
	exact := model.Agreement{
		AgreementType: model.OrganizationalCreditGuaranteeAgreementType, PartyType: model.BusinessPartnerAgreementPartyType,
		BusinessPartnerID: &partner, GuaranteedLimitMinor: 1000, GuaranteedLimitCurrency: model.IRRCurrency, RequiredAcceptanceCount: 2,
	}
	require.True(t, authority.CanSign(subject, exact, now))
	for _, tc := range []struct {
		name string
		edit func(*model.SigningAuthority, *model.Agreement)
	}{
		{"wrong party", func(_ *model.SigningAuthority, a *model.Agreement) {
			id := model.BusinessPartnerID(uuid.New())
			a.BusinessPartnerID = &id
		}},
		{"wrong agreement type", func(_ *model.SigningAuthority, a *model.Agreement) {
			a.AgreementType = model.MerchantCooperationAgreementType
		}},
		{"wrong currency", func(_ *model.SigningAuthority, a *model.Agreement) { a.GuaranteedLimitCurrency = model.Currency("EUR") }},
		{"ceiling exceeded", func(_ *model.SigningAuthority, a *model.Agreement) { a.GuaranteedLimitMinor++ }},
		{"threshold too low", func(_ *model.SigningAuthority, a *model.Agreement) { a.RequiredAcceptanceCount-- }},
		{"unknown scope", func(a *model.SigningAuthority, _ *model.Agreement) {
			a.Scope = json.RawMessage(`{"version":2,"agreement_type":"organizational_credit_guarantee","currency":"IRR"}`)
		}},
		{"legacy", func(a *model.SigningAuthority, _ *model.Agreement) { a.Scope = json.RawMessage(`{}`) }},
		{"unsupported scope clause", func(a *model.SigningAuthority, _ *model.Agreement) {
			a.Scope = json.RawMessage(`{"version":1,"agreement_type":"organizational_credit_guarantee","currency":"IRR","special_rule":true}`)
		}},
		{"reviewer same as maker", func(a *model.SigningAuthority, _ *model.Agreement) { a.ReviewedBy = a.SubmittedBy }},
		{"revoked", func(a *model.SigningAuthority, _ *model.Agreement) { a.Status = model.RevokedSigningAuthorityStatus }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth, agr := authority, exact
			tc.edit(&auth, &agr)
			require.False(t, auth.CanSign(subject, agr, now))
		})
	}

	require.False(t, authority.CanSign(model.SubjectID(uuid.New()), exact, now))
	require.False(t, authority.CanSign(subject, exact, end))
}

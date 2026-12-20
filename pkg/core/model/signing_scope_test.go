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

func TestPointSigningAuthorityRequiresExplicitMasterOrExactAnnexGrant(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	before := now.Add(-time.Hour)
	submitter, reviewer, subject := model.SubjectID{1}, model.SubjectID{2}, model.SubjectID{3}
	profile, siblingProfile := model.MerchantProfileID{4}, model.MerchantProfileID{5}
	point, siblingPoint := model.MerchantAcceptancePointID{6}, model.MerchantAcceptancePointID{7}
	master := model.Agreement{
		ID: model.AgreementID{8}, MerchantProfileID: &profile,
		AgreementType: model.MerchantMasterAgreementType, PartyType: model.MerchantAgreementPartyType,
		RequiredAcceptanceCount: 2,
	}
	annex := master
	annex.ID = model.AgreementID{9}
	annex.AgreementType = model.AcceptancePointCommercialAnnexAgreementType
	annex.AcceptancePointID, annex.MasterAgreementID = &point, &master.ID

	digest := strings.Repeat("a", 64)
	authority := model.SigningAuthority{
		SubjectID: subject, PartyID: profile.UUID(), PartyType: model.MerchantAgreementPartyType,
		Status: model.ApprovedSigningAuthorityStatus, ValidFrom: before,
		SubmittedBy: &submitter, ValidatedBy: &submitter, ValidatedAt: &before, ReviewedBy: &reviewer, ReviewedAt: &before,
		EvidenceSource: "synthetic", EvidenceReference: "test", EvidenceSHA256: digest,
		EvidenceStorageKey: model.SigningAuthorityEvidenceKey(digest),
	}
	type pointScope struct {
		Version           int                              `json:"version"`
		AgreementType     model.AgreementType              `json:"agreement_type"`
		MinimumSigners    int                              `json:"minimum_signers,omitempty"`
		AcceptancePointID *model.MerchantAcceptancePointID `json:"acceptance_point_id,omitempty"`
	}
	masterScope := pointScope{Version: 1, AgreementType: master.AgreementType, MinimumSigners: 2}
	annexScope := pointScope{Version: 1, AgreementType: annex.AgreementType, MinimumSigners: 2, AcceptancePointID: &point}

	for _, tt := range []struct {
		name  string
		scope pointScope
		doc   model.Agreement
		want  bool
	}{
		{name: "separately approved Master", scope: masterScope, doc: master, want: true},
		{name: "separately approved exact Annex", scope: annexScope, doc: annex, want: true},
		{name: "Master grant cannot sign Annex", scope: masterScope, doc: annex},
		{name: "Annex grant cannot sign Master", scope: annexScope, doc: master},
		{name: "cooperation grant cannot sign Master", scope: pointScope{Version: 1, AgreementType: model.MerchantCooperationAgreementType}, doc: master},
		{name: "no merchant-wide Annex grant", scope: pointScope{Version: 1, AgreementType: annex.AgreementType}, doc: annex},
		{name: "sibling point is not covered", scope: annexScope, doc: replacePointSigningTarget(annex, &profile, &siblingPoint)},
		{name: "other merchant is not covered", scope: annexScope, doc: replacePointSigningTarget(annex, &siblingProfile, &point)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			candidate := authority
			raw, err := json.Marshal(tt.scope)
			require.NoError(t, err)
			candidate.Scope = raw
			require.Equal(t, tt.want, candidate.CanSignPointAgreement(subject, tt.doc, now))
			require.False(t, candidate.CanSign(subject, tt.doc, now), "the legacy writer must not sign V1 documents")
			if tt.want {
				_, err = candidate.EvaluatedScope()
				require.Error(t, err, "the existing admin API must not submit V1 grants")
				candidate.Status = model.RevokedSigningAuthorityStatus
				require.False(t, candidate.CanSignPointAgreement(subject, tt.doc, now))
			}
		})
	}

	for _, raw := range []string{
		`{"version":1,"agreement_type":"merchant_cooperation","acceptance_point_id":null}`,
		`{"version":1,"agreement_type":"acceptance_point_commercial_annex","acceptance_point_id":"07000000-0000-0000-0000-000000000000","acceptance_point_id":"06000000-0000-0000-0000-000000000000"}`,
	} {
		var scope model.SigningScope
		require.ErrorIs(t, json.Unmarshal([]byte(raw), &scope), model.ErrInvalidSigningAuthority)
		authority.Scope = json.RawMessage(raw)
		require.False(t, authority.CanSignPointAgreement(subject, annex, now))
	}
}

func replacePointSigningTarget(
	doc model.Agreement,
	profile *model.MerchantProfileID,
	point *model.MerchantAcceptancePointID,
) model.Agreement {
	doc.MerchantProfileID, doc.AcceptancePointID = profile, point
	return doc
}

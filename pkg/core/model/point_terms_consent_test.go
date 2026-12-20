package model

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPointTermsConsentBindsExplicitAcknowledgmentToIssuedDocument(t *testing.T) {
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	profile := MerchantProfileID{1}
	actor := SubjectID{2}
	point := MerchantAcceptancePoint{ID: MerchantAcceptancePointID{3}, MerchantProfileID: profile}
	master := Agreement{
		ID: AgreementID{4}, MerchantProfileID: &profile, AgreementType: MerchantMasterAgreementType,
		PartyType: MerchantAgreementPartyType, Status: PendingAcceptanceAgreementStatus,
		TemplateID: AgreementTemplateID{5}, TemplateVersion: 1, DocumentSHA256: strings.Repeat("a", 64),
		DocumentStorageKey: "synthetic/master.pdf", DocumentContentType: "application/pdf", CreatedAt: now.Add(-time.Hour),
	}
	masterAck := PointTermsAcknowledgment{
		Accepted: true, AgreementID: master.ID, TemplateID: master.TemplateID,
		TemplateVersion: master.TemplateVersion, DocumentSHA256: master.DocumentSHA256,
	}
	draft, err := master.PreparePointTermsConsent(masterAck, profile, actor, now, nil, nil)
	require.NoError(t, err)
	require.Equal(t, actor, draft.Actor)
	require.Equal(t, profile, draft.MerchantProfileID)
	require.True(t, draft.AcceptancePointID.IsZero())

	annex := master
	annex.ID, annex.TemplateID, annex.TemplateVersion = AgreementID{6}, AgreementTemplateID{7}, 2
	annex.DocumentSHA256, annex.DocumentStorageKey = strings.Repeat("b", 64), "synthetic/annex.pdf"
	annex.AgreementType = AcceptancePointCommercialAnnexAgreementType
	annex.MasterAgreementID, annex.AcceptancePointID = &master.ID, &point.ID
	master.Status, master.GoverningSince = ActiveAgreementStatus, &master.CreatedAt
	annexAck := PointTermsAcknowledgment{
		Accepted: true, AgreementID: annex.ID, TemplateID: annex.TemplateID,
		TemplateVersion: annex.TemplateVersion, DocumentSHA256: annex.DocumentSHA256,
	}
	draft, err = annex.PreparePointTermsConsent(annexAck, profile, actor, now, &point, &master)
	require.NoError(t, err)
	require.Equal(t, point.ID, draft.AcceptancePointID)
	require.Equal(t, master.ID, draft.MasterAgreementID)
	require.Equal(t, freezePointOfferAgreement(annex), draft.Agreement)

	for name, modify := range map[string]func(*Agreement, *PointTermsAcknowledgment){
		"missing explicit acknowledgment": func(_ *Agreement, ack *PointTermsAcknowledgment) { ack.Accepted = false },
		"other digest":                    func(_ *Agreement, ack *PointTermsAcknowledgment) { ack.DocumentSHA256 = master.DocumentSHA256 },
		"old template":                    func(_ *Agreement, ack *PointTermsAcknowledgment) { ack.TemplateVersion-- },
		"preview or draft cannot be accepted": func(doc *Agreement, _ *PointTermsAcknowledgment) {
			doc.Status = DraftAgreementStatus
		},
		"document was not published": func(doc *Agreement, _ *PointTermsAcknowledgment) { doc.DocumentStorageKey = "" },
		"exact expiration":           func(doc *Agreement, _ *PointTermsAcknowledgment) { doc.ValidTo = &now },
	} {
		t.Run(name, func(t *testing.T) {
			candidate, ack := annex, annexAck
			modify(&candidate, &ack)
			_, err := candidate.PreparePointTermsConsent(ack, profile, actor, now, &point, &master)
			require.ErrorIs(t, err, ErrPointTermsConsentRequired)
		})
	}

	_, err = annex.PreparePointTermsConsent(masterAck, profile, actor, now, &point, &master)
	require.ErrorIs(t, err, ErrPointTermsConsentRequired)
	_, err = annex.PreparePointTermsConsent(annexAck, MerchantProfileID{8}, actor, now, &point, &master)
	require.ErrorIs(t, err, ErrPointTermsConsentRequired)
	sibling := point
	sibling.ID = MerchantAcceptancePointID{9}
	_, err = annex.PreparePointTermsConsent(annexAck, profile, actor, now, &sibling, &master)
	require.ErrorIs(t, err, ErrPointTermsConsentRequired)
	master.Status = SuspendedAgreementStatus
	_, err = annex.PreparePointTermsConsent(annexAck, profile, actor, now, &point, &master)
	require.ErrorIs(t, err, ErrPointTermsConsentRequired)
}

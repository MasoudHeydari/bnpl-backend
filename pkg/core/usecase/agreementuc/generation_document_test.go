package agreementuc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/objectstorage"
)

func TestGenerationRejectsIncompletePDFEnvelope(t *testing.T) {
	prefix := "%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n"
	whole := fmt.Sprintf("%sxref\n0 2\n0000000000 65535 f \n0000000009 00000 n \ntrailer\n<</Size 2/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", prefix, len(prefix))
	require.True(t, completeAgreementPDF([]byte(whole)))
	require.False(t, completeAgreementPDF([]byte(prefix+"%%EOF")))
	require.False(t, completeAgreementPDF([]byte(whole[:len(whole)-4])))
	require.False(t, completeAgreementPDF([]byte(fmt.Sprintf("%sxref\ntrailer\n<</Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", prefix, 9))))
}

func TestGenerationSnapshotDigestPreservesLegacyReservation(t *testing.T) {
	reservation := generation{
		draft: model.Agreement{
			AgreementType: model.MerchantCooperationAgreementType,
			PartySnapshot: []byte(`{"name":"Sample Merchant"}`),
			TermsSnapshot: []byte(`{"commission":120}`),
		},
		template: model.AgreementTemplate{Code: "merchant-cooperation"},
		version:  model.AgreementTemplateVersion{HTMLBody: "<p>{{.Party.name}}</p>"},
	}

	digest, err := generationSnapshotDigest(reservation)
	require.NoError(t, err)
	require.Equal(t, "986ae4a8c08babb3460d7d26d604276eb80679e81477af4ed8a82c7aa64b4456", digest)
}

func TestGenerationSnapshotDigestBindsExactAnnexScope(t *testing.T) {
	point, err := model.ParseMerchantAcceptancePointID("11111111-1111-4111-8111-111111111111")
	require.NoError(t, err)
	sibling, err := model.ParseMerchantAcceptancePointID("22222222-2222-4222-8222-222222222222")
	require.NoError(t, err)
	master, err := model.ParseAgreementID("33333333-3333-4333-8333-333333333333")
	require.NoError(t, err)
	replacement, err := model.ParseAgreementID("44444444-4444-4444-8444-444444444444")
	require.NoError(t, err)

	reservation := generation{draft: model.Agreement{
		AgreementType:     model.AcceptancePointCommercialAnnexAgreementType,
		AcceptancePointID: &point,
		MasterAgreementID: &master,
	}}
	digest, err := generationSnapshotDigest(reservation)
	require.NoError(t, err)

	siblingReservation := reservation
	siblingReservation.draft.AcceptancePointID = &sibling
	siblingDigest, err := generationSnapshotDigest(siblingReservation)
	require.NoError(t, err)
	require.NotEqual(t, digest, siblingDigest)

	replacementReservation := reservation
	replacementReservation.draft.MasterAgreementID = &replacement
	replacementDigest, err := generationSnapshotDigest(replacementReservation)
	require.NoError(t, err)
	require.NotEqual(t, digest, replacementDigest)

	ctx := context.Background()
	h := newHarness(t)
	pdf, err := (&stubRenderer{}).RenderHTML(ctx, "<p>Synthetic annex</p>")
	require.NoError(t, err)
	hash := sha256.Sum256(pdf)
	sum := hex.EncodeToString(hash[:])
	key := "agreements/" + reservation.draft.ID.String() + "/issued.pdf"

	_, err = h.store.PutIfAbsent(ctx, key, bytes.NewReader(pdf), int64(len(pdf)), objectstorage.PutOptions{
		ContentType: pdfContentType,
		Metadata:    map[string]string{"sha256": sum, "agreement-snapshot-sha256": digest},
	})
	require.NoError(t, err)

	stored, err := h.uc.renderAndStore(ctx, reservation)
	require.NoError(t, err)
	require.Equal(t, sum, stored.sha256)

	for _, mismatched := range []generation{siblingReservation, replacementReservation} {
		_, err := h.uc.renderAndStore(ctx, mismatched)
		require.True(t, cerr.IsCode(err, cerr.CodeInternalError), "%v", err)
	}
	require.Empty(t, h.renderer.calls, "recovery must never render over a mismatched artifact")
}

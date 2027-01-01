package agreementuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestInspectArtifactReportsIssuedStorageWithoutMutation(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)
	out, _ := h.merchantAgreement(t, 1)
	id := out.Agreement.ID
	key := h.store.onlyKey(t)

	got, err := h.uc.InspectArtifact(ctx, id, time.Time{})
	require.NoError(t, err)
	require.Equal(t, ArtifactInspection{Status: ArtifactIssuedVerified}, got)

	h.store.objects[key] = append([]byte("tampered"), h.store.objects[key]...)
	got, err = h.uc.InspectArtifact(ctx, id, time.Time{})
	require.NoError(t, err)
	require.Equal(t, ArtifactInspection{Status: ArtifactHashMismatch}, got)
	require.Contains(t, h.store.objects, key, "inspection must not repair or delete")

	delete(h.store.objects, key)
	got, err = h.uc.InspectArtifact(ctx, id, time.Time{})
	require.NoError(t, err)
	require.Equal(t, ArtifactInspection{Status: ArtifactIssuedMissing}, got)
	require.Len(t, h.renderer.calls, 1)
	require.Equal(t, out.Agreement, h.agreements.agreements[id])
}

func TestInspectArtifactReportsPendingReservationAndExactVersion(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.activeTemplate(t, "merchant_coop", model.MerchantCooperationAgreementType, merchantTemplateBody)
	h.renderer.err = errors.New("temporary render outage")
	_, err := h.uc.GenerateAgreement(ctx, merchantGenerateInput(h, model.MerchantProfileID(uuid.New()), 1))
	require.Error(t, err)
	require.Len(t, h.agreements.agreements, 1)

	for id, draft := range h.agreements.agreements {
		cutoff := draft.CreatedAt.Add(time.Second)
		missing, err := h.uc.InspectArtifact(ctx, id, cutoff)
		require.NoError(t, err)
		require.Equal(t, ArtifactInspection{Status: ArtifactReservedMissing, OlderReservation: true}, missing)
		require.Empty(t, h.store.objects)
		require.Equal(t, draft, h.agreements.agreements[id])

		q := h.agreements.Conn(nil)
		template, err := q.GetTemplateByID(ctx, draft.TemplateID)
		require.NoError(t, err)
		version, err := q.GetTemplateVersion(ctx, draft.TemplateID, draft.TemplateVersion)
		require.NoError(t, err)
		h.renderer.err = nil
		_, err = h.uc.renderAndStore(ctx, generation{draft: draft, template: template, version: version})
		require.NoError(t, err)

		rendered := len(h.renderer.calls)
		valid, err := h.uc.InspectArtifact(ctx, id, draft.CreatedAt)
		require.NoError(t, err)
		require.Equal(t, ArtifactInspection{Status: ArtifactReservedVerified}, valid)

		forged := draft
		forged.GenerationFingerprint = "unrelated reservation"
		h.agreements.agreements[id] = forged
		invalid, err := h.uc.InspectArtifact(ctx, id, cutoff)
		require.NoError(t, err)
		require.Equal(t, ArtifactInspection{Status: ArtifactInconsistent, OlderReservation: true}, invalid)
		require.Equal(t, forged, h.agreements.agreements[id])
		require.Len(t, h.store.objects, 1)
		require.Len(t, h.renderer.calls, rendered, "inspection itself must never render")
	}
}

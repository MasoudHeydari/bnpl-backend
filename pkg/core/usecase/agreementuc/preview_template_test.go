package agreementuc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type stubPreviewRenderer struct {
	stubRenderer
	previewCalls int
}

func (r *stubPreviewRenderer) RenderPreviewHTML(ctx context.Context, html string) ([]byte, error) {
	r.previewCalls++
	return r.RenderHTML(ctx, html)
}

func TestPreviewMerchantDraftDoesNotIssueAnAgreement(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	renderer := &stubPreviewRenderer{}
	h.uc.renderer = renderer

	for _, kind := range []model.AgreementType{
		model.MerchantMasterAgreementType, model.AcceptancePointCommercialAnnexAgreementType,
	} {
		in := TemplatePreviewInput{
			Type: kind, TemplateCode: "draft", Version: 2,
			HTMLBody: `<h1>{{.AgreementID}} {{.Party.name}}</h1><p>{{.Terms.currency}}</p>`,
		}
		content, err := h.uc.PreviewTemplate(ctx, in)
		require.NoError(t, err)
		require.True(t, completeAgreementPDF(content))
		require.Contains(t, renderer.calls[len(renderer.calls)-1], "پذیرنده آزمایشی")
		require.Contains(t, renderer.calls[len(renderer.calls)-1], "PREVIEW-ONLY")
	}
	require.Equal(t, 2, renderer.previewCalls)
	require.Empty(t, h.agreements.agreements)
	require.Empty(t, h.agreements.acceptances)
	require.Empty(t, h.store.objects)
}

func TestPreviewMerchantDraftReportsTemplateFailuresAndRequiresPreviewRenderer(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	renderer := &stubPreviewRenderer{}
	h.uc.renderer = renderer
	input := TemplatePreviewInput{Type: model.MerchantMasterAgreementType, TemplateCode: "draft", Version: 1}
	for _, html := range []string{"{{", "<p>{{.Party.missing}}</p>"} {
		input.HTMLBody = html
		_, err := h.uc.PreviewTemplate(ctx, input)
		requireCode(t, err, cerr.CodeInvalidArgument)
	}
	require.Zero(t, renderer.previewCalls)

	h.uc.renderer = &stubRenderer{}
	input.HTMLBody = "<p>{{.Party.name}}</p>"
	_, err := h.uc.PreviewTemplate(ctx, input)
	requireCode(t, err, cerr.CodePDFRendererUnavailable)
	require.Empty(t, h.store.objects)
}

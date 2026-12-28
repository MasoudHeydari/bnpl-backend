package agreementuc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"strings"
	"unicode/utf8"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pdf"
)

// TemplatePreviewInput carries a candidate template, not an agreement.
// The operator invoking preview must be authorized to view/edit that source.
type TemplatePreviewInput struct {
	Type         model.AgreementType
	TemplateCode string
	Version      int
	HTMLBody     string
}

type previewBody struct {
	bytes.Buffer
}

func (b *previewBody) Write(p []byte) (int, error) {
	if len(p) > MaxTemplateHTMLBytes-b.Len() {
		return 0, errors.New("rendered preview exceeds the HTML limit")
	}
	return b.Buffer.Write(p)
}

// PreviewTemplate renders a candidate Merchant template on synthetic data.
// It deliberately has no agreement ID, governing appendix, storage key, or
// acceptance digest and cannot create any agreement or command receipt.
func (uc *UseCase) PreviewTemplate(ctx context.Context, in TemplatePreviewInput) ([]byte, error) {
	const op = "agreementuc.UseCase.PreviewTemplate"

	if in.Type != model.MerchantCooperationAgreementType && !in.Type.IsMerchantOnboardingV1() {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: a Merchant agreement template is required", op))
	}
	code := strings.TrimSpace(in.TemplateCode)
	if code == "" || len(code) > 128 || !utf8.ValidString(code) || in.Version < 1 ||
		len(in.HTMLBody) > MaxTemplateHTMLBytes || !utf8.ValidString(in.HTMLBody) ||
		strings.TrimSpace(in.HTMLBody) == "" {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: invalid template code, version, or HTML body", op))
	}

	p, err := template.New("preview").Option("missingkey=error").Parse(in.HTMLBody)
	if err != nil {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: parse draft: %w", op, err))
	}
	party := map[string]any{
		"name":         "پذیرنده آزمایشی",
		"counterparty": map[string]any{"name": "پذیرنده آزمایشی", "registration_id": "PREVIEW-PARTY", "source": "synthetic"},
		"issuer":       map[string]any{"name": "صادرکننده آزمایشی", "registration_id": "PREVIEW-ISSUER", "source": "synthetic"},
	}
	terms := map[string]any{"currency": "IRR", "merchant_terms": []any{}}
	if in.Type != model.MerchantMasterAgreementType {
		terms["merchant_terms"] = []map[string]any{{
			"plan_code": "preview_only", "plan_version": 1, "purchase_channel": "payment_link",
			"installment_count": 4, "initial_payment_required": true,
			"commission_at_issue_bps": 250, "commission_min_bps": 200, "commission_max_bps": 300,
		}}
	}
	var html previewBody
	err = p.Execute(&html, renderData{
		AgreementType: in.Type.String(), AgreementID: "PREVIEW-ONLY",
		ChangeKind: "preview", TemplateCode: code, TemplateVersion: in.Version,
		Party: party, Terms: terms, RequiredAcceptanceCount: 1,
	})
	if err != nil {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: execute draft: %w", op, err))
	}

	r, ok := uc.renderer.(pdf.PreviewRenderer)
	if !ok {
		return nil, cerr.PDFRendererUnavailable(fmt.Errorf("%s: %w", op, pdf.ErrUnavailable))
	}
	out, err := r.RenderPreviewHTML(ctx, html.String())
	if err != nil {
		if errors.Is(err, pdf.ErrUnavailable) {
			return nil, cerr.PDFRendererUnavailable(fmt.Errorf("%s: %w", op, err))
		}
		return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: render draft: %w", op, err))
	}
	if !completeAgreementPDF(out) {
		return nil, cerr.InternalError(fmt.Errorf("%s: renderer returned an invalid preview PDF", op))
	}
	return out, nil
}

//go:build integration

package agreementuc

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf/gotenberg"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/test/support/gotenbergfixture"
)

// persianCooperationTemplate is a multi-page RTL template with a table.
const persianCooperationTemplate = `<!doctype html><html lang="fa" dir="rtl"><head><meta charset="utf-8">
<style>body{direction:rtl;line-height:1.9;font-size:13px}h1{text-align:center}
th,td{border:1px solid #444;padding:4px 8px}th{background:#e8eef7}thead{display:table-header-group}</style></head><body>
<h1>قرارداد همکاری پذیرندگی خرید اعتباری</h1>
<p>این قرارداد میان شرکت «پرداخت اعتباری» و <b>{{.Party.name}}</b> منعقد می‌شود. شرایط الزام‌آور در پیوست مالی آمده است.</p>
{CLAUSES}<h3>ماده {{$i}} - تعهدات طرفین</h3>
<p>پذیرنده متعهد می‌شود کالا و خدمات خریداران اعتباری را مطابق شرایط اعلام‌شده بدون دریافت هزینه اضافه ارائه کند و صورت‌حساب‌ها را در مهلت مقرر تسویه نماید. هرگونه تغییر در شرایط مالی تنها با توافق کتبی طرفین و ثبت در سامانه معتبر است.</p>
{END}
<table><thead><tr><th>ردیف</th><th>طرح تسهیلات</th><th>سقف مبلغ (ریال)</th></tr></thead><tbody>
{ROWS}<tr><td>{{$i}}</td><td>طرح تقسیط شماره {{$i}}</td><td>{{$i}}۰۰۰۰۰۰</td></tr>
{END}</tbody></table></body></html>`

// persianGuaranteeTemplate is a multi-page RTL guarantee for a business partner.
const persianGuaranteeTemplate = `<!doctype html><html lang="fa" dir="rtl"><head><meta charset="utf-8">
<style>body{direction:rtl;line-height:1.9;font-size:13px}h1{text-align:center}
th,td{border:1px solid #444;padding:4px 8px}th{background:#f3e9d8}thead{display:table-header-group}</style></head><body>
<h1>قرارداد ضمانت اعتبار سازمانی</h1>
<p>شرکت <b>{{.Party.name}}</b> به‌عنوان شریک کسب‌وکار، سقف اعتبار سازمانی به مبلغ
{{.GuaranteedLimitMinor}} {{.GuaranteedLimitCurrency}} را تضمین می‌کند. مرجع: {{.AgreementID}}.</p>
{CLAUSES}<h3>ماده {{$i}} - تعهدات ضامن</h3>
<p>ضامن متعهد می‌شود مانده تعهدات اعتباری اعضای تحت پوشش را تا سقف تضمین پوشش دهد و
هرگونه کاهش ظرفیت را پیش از تخصیص جدید به سامانه اعلام کند. BNPL / English IDs
مانند Partner-{{$i}} در متن فارسی مجاز است.</p>
{END}
<table><thead><tr><th>ردیف</th><th>شرح تعهد</th><th>سقف (ریال)</th></tr></thead><tbody>
{ROWS}<tr><td>{{$i}}</td><td>تعهد پوشش شماره {{$i}}</td><td>{{$i}}۵۰۰۰۰۰</td></tr>
{END}</tbody></table></body></html>`

// Repetition is a fixture property, not an admin-provided legal snapshot.
func visualFixtureBody(input string, clauses, rows int) string {
	expand := func(marker string, count int) {
		before, after, ok := strings.Cut(input, marker)
		if !ok {
			return
		}

		body, rest, ok := strings.Cut(after, "{END}")
		if !ok {
			return
		}

		var repeated strings.Builder
		for i := 1; i <= count; i++ {
			repeated.WriteString(strings.ReplaceAll(body, "{{$i}}", strconv.Itoa(i)))
		}

		input = before + repeated.String() + rest
	}
	expand("{CLAUSES}", clauses)
	expand("{ROWS}", rows)
	return input
}

var visualPagePattern = regexp.MustCompile(`/Type\s*/Page[^s]`)

func newVisualGotenbergRenderer(t *testing.T) *gotenberg.Renderer {
	t.Helper()

	baseURL := gotenbergfixture.Start(t)

	r, err := gotenberg.New(
		gotenberg.Config{BaseURL: baseURL, Timeout: 0, MaxConcurrent: 1},
		cbnoop.New(),
		lognoop.New(),
		nil,
	)
	require.NoError(t, err)

	// Probe with a tiny document before exercising the agreement use case.
	_, err = r.RenderHTML(context.Background(), `<html lang="fa" dir="rtl"><body><p>سلام</p></body></html>`)
	require.NoError(t, err, "configured Gotenberg renderer at %s", baseURL)

	return r
}

// TestGenerateAgreementVisualPersianPDF generates real multi-page Persian
// agreements (merchant + business partner) through the use case, writes them
// for visual inspection, and converts pages to PNG when pdftoppm is available.
func TestGenerateAgreementVisualPersianPDF(t *testing.T) {
	renderer := newVisualGotenbergRenderer(t)

	h := newHarness(t)
	h.uc.renderer = renderer

	t.Run("merchant cooperation", func(t *testing.T) {
		h.activeTemplate(t, "merchant_coop_visual", model.MerchantCooperationAgreementType, visualFixtureBody(persianCooperationTemplate, 14, 60))

		input := merchantGenerateInput(h, model.MerchantProfileID{1}, 1)
		input.TemplateCode = "merchant_coop_visual"

		out, err := h.uc.GenerateAgreement(context.Background(), input)
		require.NoError(t, err)

		doc, err := h.uc.GetDocument(context.Background(), out.Agreement.ID)
		require.NoError(t, err)
		assertVisualPDF(t, "merchant-cooperation", doc.Content, doc.SHA256)
	})

	t.Run("business partner guarantee", func(t *testing.T) {
		h.activeTemplate(t, "partner_guarantee_visual", model.OrganizationalCreditGuaranteeAgreementType, visualFixtureBody(persianGuaranteeTemplate, 12, 50))

		partnerID := model.BusinessPartnerID(uuid.New())
		input := partnerGenerateInput(h, partnerID, 1)
		input.TemplateCode = "partner_guarantee_visual"

		out, err := h.uc.GenerateAgreement(context.Background(), input)
		require.NoError(t, err)

		doc, err := h.uc.GetDocument(context.Background(), out.Agreement.ID)
		require.NoError(t, err)
		assertVisualPDF(t, "business-partner-guarantee", doc.Content, doc.SHA256)
	})
}

func partnerGenerateInput(h *harness, partnerID model.BusinessPartnerID, required int) GenerateInput {
	return GenerateInput{
		CommandID:               uuid.New(),
		TemplateCode:            "partner_guarantee",
		AgreementType:           model.OrganizationalCreditGuaranteeAgreementType,
		BusinessPartnerID:       &partnerID,
		GuaranteedLimitMinor:    500_000_000,
		GuaranteedLimitCurrency: model.IRRCurrency,
		RequiredAcceptanceCount: required,
		Actor:                   h.admin,
	}
}

func assertVisualPDF(t *testing.T, name string, content []byte, sha256 string) {
	t.Helper()

	require.True(t, bytes.HasPrefix(content, []byte("%PDF-")))
	require.Greater(t, len(content), 20_000, "document with an embedded font is not trivial")
	require.GreaterOrEqual(t, len(visualPagePattern.FindAll(content, -1)), 2)
	require.True(t, bytes.Contains(bytes.ToLower(content), []byte("vazirmatn")), "embedded font marker")

	dir := filepath.Join(os.TempDir(), "bnpl-agreement-pdf-visual", "agreementuc", name)
	require.NoError(t, os.MkdirAll(dir, 0o750))

	pdfPath := filepath.Join(dir, "agreement.pdf")
	require.NoError(t, os.WriteFile(pdfPath, content, 0o640))
	t.Logf("PDF written to %s (sha256 %s)", pdfPath, sha256)

	if _, err := exec.LookPath("pdffonts"); err == nil {
		out, err := exec.Command("pdffonts", pdfPath).CombinedOutput()
		require.NoError(t, err, string(out))
		require.Contains(t, strings.ToLower(string(out)), "vazirmatn")
		require.Contains(t, string(out), "yes", "font must be embedded")
	}

	if _, err := exec.LookPath("pdftoppm"); err == nil {
		prefix := filepath.Join(dir, "page")
		combined, err := exec.Command("pdftoppm", "-png", "-r", "90", pdfPath, prefix).CombinedOutput()
		require.NoError(t, err, string(combined))

		pages, err := filepath.Glob(prefix + "*.png")
		require.NoError(t, err)
		require.GreaterOrEqual(t, len(pages), 2)

		for _, page := range pages {
			t.Logf("PNG page: %s", page)
		}
	}
}

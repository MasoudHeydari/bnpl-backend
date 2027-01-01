//go:build integration

package gotenberg_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf/gotenberg"
	"github.com/parstis/bnpl-backend/test/support/gotenbergfixture"
)

var pdfPagePattern = regexp.MustCompile(`/Type\s*/Page[^s]`)

func TestGotenbergIntegration_PersianMultiPage(t *testing.T) {
	baseURL := gotenbergfixture.Start(t)

	r, err := gotenberg.New(
		gotenberg.Config{BaseURL: baseURL, Timeout: 45 * time.Second, MaxConcurrent: 1},
		cbnoop.New(),
		lognoop.New(),
		nil,
	)
	require.NoError(t, err)

	html := persianSampleHTML("قرارداد همکاری پذیرندگی", 14, 60)
	pdf, err := r.RenderHTML(context.Background(), html)
	require.NoError(t, err)
	assertPersianPDFQuality(t, "merchant", pdf)

	html = persianSampleHTML("قرارداد ضمانت اعتبار سازمانی", 12, 50)
	pdf, err = r.RenderHTML(context.Background(), html)
	require.NoError(t, err)
	assertPersianPDFQuality(t, "business-partner", pdf)
}

func TestGotenbergIntegration_RejectsExternalResourceFetch(t *testing.T) {
	baseURL := gotenbergfixture.Start(t)

	r, err := gotenberg.New(gotenberg.Config{BaseURL: baseURL}, cbnoop.New(), lognoop.New(), nil)
	require.NoError(t, err)

	// Positive control proves the configured renderer is really available.
	_, err = r.RenderHTML(context.Background(), "<p>متن آزمایشی قرارداد</p>")
	require.NoError(t, err)
	for _, document := range []string{
		`<img src="https://example.invalid/remote.png"><p>متن قرارداد</p>`,
		`<style>@import "https://example.invalid/font.css";</style><p>متن قرارداد</p>`,
	} {
		payload, err := r.RenderHTML(context.Background(), document)
		require.ErrorContains(t, err, "external or unsupported document asset")
		require.Nil(t, payload)
	}
}

func TestGotenbergIntegration_Timeout(t *testing.T) {
	baseURL := gotenbergfixture.Start(t)

	r, err := gotenberg.New(
		gotenberg.Config{BaseURL: baseURL, Timeout: time.Second},
		cbnoop.New(),
		lognoop.New(),
		nil,
	)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()

	_, err = r.RenderHTML(ctx, persianSampleHTML("timeout", 2, 5))
	require.Error(t, err)
}

func persianSampleHTML(title string, clauses, rows int) string {
	var b strings.Builder

	b.WriteString(`<!doctype html><html lang="fa" dir="rtl"><head><meta charset="utf-8">`)
	b.WriteString(`<style>body{direction:rtl;line-height:1.9;font-size:13px}`)
	b.WriteString(`h1{text-align:center}th,td{border:1px solid #444;padding:4px 8px}`)
	b.WriteString(`th{background:#e8eef7}thead{display:table-header-group}</style></head><body>`)
	b.WriteString(`<h1>` + title + `</h1>`)
	b.WriteString(`<p>این قرارداد میان شرکت «پرداخت اعتباری» و پذیرنده / شریک کسب‌وکار منعقد می‌شود. BNPL ID: Partner-42.</p>`)

	for clause := 1; clause <= clauses; clause++ {
		b.WriteString(fmt.Sprintf(`<h3>ماده %d - تعهدات طرفین</h3>`, clause))
		b.WriteString(`<p>پذیرنده متعهد می‌شود کالا و خدمات خریداران اعتباری را مطابق شرایط اعلام‌شده، `)
		b.WriteString(`بدون دریافت هزینه اضافه ارائه کند و صورت‌حساب‌ها را در مهلت مقرر تسویه نماید. `)
		b.WriteString(`هرگونه تغییر در شرایط مالی تنها با توافق کتبی طرفین و ثبت در سامانه معتبر است.</p>`)
	}

	b.WriteString(`<table><thead><tr><th>ردیف</th><th>طرح تسهیلات</th><th>تعداد اقساط</th><th>سقف مبلغ (ریال)</th></tr></thead><tbody>`)

	for row := 1; row <= rows; row++ {
		b.WriteString(fmt.Sprintf(
			`<tr><td>%d</td><td>طرح تقسیط شماره %d</td><td>%d</td><td>%d۰۰۰۰۰۰</td></tr>`,
			row, row, 4+row%9, row*7,
		))
	}

	b.WriteString(`</tbody></table></body></html>`)

	return b.String()
}

func assertPersianPDFQuality(t *testing.T, name string, data []byte) {
	t.Helper()

	require.True(t, bytes.HasPrefix(data, []byte("%PDF-")))
	require.Greater(t, len(data), 20_000)
	require.GreaterOrEqual(t, len(pdfPagePattern.FindAll(data, -1)), 2)
	require.True(t, bytes.Contains(bytes.ToLower(data), []byte("vazirmatn")))

	dir := filepath.Join(os.TempDir(), "bnpl-agreement-pdf-visual", "gotenberg-integration", name)
	require.NoError(t, os.MkdirAll(dir, 0o750))

	pdfPath := filepath.Join(dir, "agreement.pdf")
	require.NoError(t, os.WriteFile(pdfPath, data, 0o640))
	t.Logf("PDF written to %s", pdfPath)

	if _, err := exec.LookPath("pdffonts"); err == nil {
		out, err := exec.Command("pdffonts", pdfPath).CombinedOutput()
		require.NoError(t, err, string(out))
		requireOnlyVazirmatnFonts(t, string(out))
	}

	if _, err := exec.LookPath("pdftoppm"); err == nil {
		prefix := filepath.Join(dir, "page")
		out, err := exec.Command("pdftoppm", "-png", "-r", "90", pdfPath, prefix).CombinedOutput()
		require.NoError(t, err, string(out))

		pages, err := filepath.Glob(prefix + "*.png")
		require.NoError(t, err)
		require.GreaterOrEqual(t, len(pages), 2)
	}
}

func TestGotenbergIntegration_PreviewCarriesNoticeOnEveryPage(t *testing.T) {
	tool, err := exec.LookPath("pdftotext")
	if err != nil {
		t.Skip("pdftotext is required to inspect rendered preview pages")
	}
	r, err := gotenberg.New(
		gotenberg.Config{BaseURL: gotenbergfixture.Start(t), Timeout: 45 * time.Second, MaxConcurrent: 1},
		cbnoop.New(), lognoop.New(), nil,
	)
	require.NoError(t, err)

	pdf, err := r.RenderPreviewHTML(t.Context(), persianSampleHTML("پیش‌نمایش آزمایشی", 12, 45))
	require.NoError(t, err)
	if fontTool, err := exec.LookPath("pdffonts"); err == nil {
		fontCommand := exec.CommandContext(t.Context(), fontTool, "-")
		fontCommand.Stdin = bytes.NewReader(pdf)
		fonts, err := fontCommand.CombinedOutput()
		require.NoError(t, err, string(fonts))
		requireOnlyVazirmatnFonts(t, string(fonts))
	}

	cmd := exec.CommandContext(t.Context(), tool, "-layout", "-", "-")
	cmd.Stdin = bytes.NewReader(pdf)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))

	count := 0
	for _, page := range strings.Split(string(out), "\f") {
		if strings.TrimSpace(page) == "" {
			continue
		}
		count++
		require.Contains(t, page, "NOT FOR SIGNING")
		require.Regexp(t, `[0-9]+\s*/\s*[0-9]+`, page)
	}
	require.GreaterOrEqual(t, count, 2)
}

func requireOnlyVazirmatnFonts(t *testing.T, table string) {
	t.Helper()

	lines := strings.Split(strings.TrimSpace(table), "\n")
	require.Greater(t, len(lines), 2)
	for _, row := range lines[2:] {
		fields := strings.Fields(row)
		require.GreaterOrEqual(t, len(fields), 6, row)
		require.Regexp(t, `^(?:[A-Z]{6}\+)?Vazirmatn-(?:Regular|Bold)$`, fields[0], row)
		require.Equal(t, "yes", fields[len(fields)-5], row)
	}
}

//go:build integration

package gotenberg_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf/gotenberg"
)

const pinnedGotenbergImage = "docker.arvancloud.ir/gotenberg/gotenberg:8.20.1"

var pdfPagePattern = regexp.MustCompile(`/Type\s*/Page[^s]`)

func TestGotenbergIntegration_PersianMultiPage(t *testing.T) {
	baseURL, cleanup := startGotenberg(t)
	defer cleanup()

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
	baseURL, cleanup := startGotenberg(t)
	defer cleanup()

	// Probe Chromium network denial directly (without the adapter CSP). The
	// service image sets CHROMIUM_DENY_PUBLIC_IPS / DENY_PRIVATE_IPS; with
	// failOnResourceLoadingFailed the convert must fail when HTML references a
	// remote image.
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile("files", "index.html")
	require.NoError(t, err)

	_, err = part.Write([]byte(`<!doctype html><html><body>
<img src="https://example.invalid/remote.png" width="10" height="10">
<p>x</p></body></html>`))
	require.NoError(t, err)

	require.NoError(t, writer.WriteField("failOnResourceLoadingFailed", "true"))
	require.NoError(t, writer.WriteField("skipNetworkIdleEvent", "true"))
	require.NoError(t, writer.Close())

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		strings.TrimRight(baseURL, "/")+"/forms/chromium/convert/html",
		&body,
	)
	require.NoError(t, err)

	req.Header.Set("Content-Type", writer.FormDataContentType())

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	require.NoError(t, err)

	require.NotEqual(t, http.StatusOK, resp.StatusCode, "remote fetch must not produce a PDF: %s", payload)
	require.False(t, bytes.HasPrefix(payload, []byte("%PDF-")))
}

func TestGotenbergIntegration_Timeout(t *testing.T) {
	baseURL, cleanup := startGotenberg(t)
	defer cleanup()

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

func startGotenberg(t *testing.T) (baseURL string, cleanup func()) {
	t.Helper()

	if url := strings.TrimSpace(os.Getenv("PDF_GOTENBERG_BASE_URL")); url != "" {
		requireGotenbergReachableOrSkip(t, url)

		return url, func() {}
	}

	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker is required for Gotenberg integration tests")
	}

	ctx := context.Background()
	req := testcontainers.ContainerRequest{
		Image:        pinnedGotenbergImage,
		ExposedPorts: []string{"3000/tcp"},
		Env: map[string]string{
			"CHROMIUM_DENY_PRIVATE_IPS":   "true",
			"CHROMIUM_DENY_PUBLIC_IPS":    "true",
			"CHROMIUM_DISABLE_JAVASCRIPT": "true",
			"LIBREOFFICE_DISABLE_ROUTES":  "true",
			"API_BODY_LIMIT":              "15MB",
		},
		WaitingFor: wait.ForHTTP("/health").WithPort("3000/tcp").WithStartupTimeout(2 * time.Minute),
	}

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Skipf("unable to start Gotenberg container: %v", err)
	}

	host, err := container.Host(ctx)
	require.NoError(t, err)

	port, err := container.MappedPort(ctx, "3000/tcp")
	require.NoError(t, err)

	cleanup = func() {
		_ = container.Terminate(context.Background())
	}

	return fmt.Sprintf("http://%s:%s", host, port.Port()), cleanup
}

func requireGotenbergReachableOrSkip(t *testing.T, baseURL string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		strings.TrimRight(baseURL, "/")+"/health",
		nil,
	)
	if err != nil {
		t.Skipf("gotenberg unavailable at %s: %v", baseURL, err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Skipf("gotenberg unavailable at %s: %v", baseURL, err)
	}

	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Skipf("gotenberg unavailable at %s: health status %d", baseURL, resp.StatusCode)
	}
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
		require.Contains(t, strings.ToLower(string(out)), "vazirmatn")
		require.Contains(t, string(out), "yes")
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

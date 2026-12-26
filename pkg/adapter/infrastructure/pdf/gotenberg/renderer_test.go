package gotenberg_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf/gotenberg"
	corepdf "github.com/parstis/bnpl-backend/pkg/core/pdf"
)

func TestNewRequiresDependencies(t *testing.T) {
	t.Parallel()

	_, err := gotenberg.New(gotenberg.Config{}, nil, lognoop.New(), nil)
	require.Error(t, err)

	_, err = gotenberg.New(gotenberg.Config{BaseURL: "http://gotenberg:3000"}, cbnoop.New(), nil, nil)
	require.Error(t, err)

	_, err = gotenberg.New(gotenberg.Config{BaseURL: "not-a-url"}, cbnoop.New(), lognoop.New(), nil)
	require.Error(t, err)

	_, err = gotenberg.New(gotenberg.Config{BaseURL: "http://gotenberg:3000/forms"}, cbnoop.New(), lognoop.New(), nil)
	require.Error(t, err)
}

func TestRenderHTMLRejectsEmptyHTML(t *testing.T) {
	t.Parallel()

	r, err := gotenberg.New(
		gotenberg.Config{BaseURL: "http://gotenberg:3000"},
		cbnoop.New(),
		lognoop.New(),
		nil,
	)
	require.NoError(t, err)

	_, err = r.RenderHTML(context.Background(), "  ")
	require.ErrorIs(t, err, corepdf.ErrEmptyHTML)
}

func TestRenderHTMLPostsMultipartAndAcceptsPDF(t *testing.T) {
	t.Parallel()

	var sawFiles []string
	var sawFailOnResource string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, "/forms/chromium/convert/html", req.URL.Path)

		mediaType, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
		require.NoError(t, err)
		require.Equal(t, "multipart/form-data", mediaType)

		reader := multipart.NewReader(req.Body, params["boundary"])
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				break
			}

			require.NoError(t, err)

			name := part.FormName()
			filename := part.FileName()
			payload, err := io.ReadAll(part)
			require.NoError(t, err)
			_ = part.Close()

			switch {
			case filename != "":
				sawFiles = append(sawFiles, filename)
				if filename == "index.html" {
					require.Contains(t, string(payload), "Vazirmatn")
					require.Contains(t, string(payload), "Content-Security-Policy")
					require.NotContains(t, string(payload), "http://")
					require.NotContains(t, string(payload), "https://")
				}

			case name == "failOnResourceLoadingFailed":
				sawFailOnResource = string(payload)

			case name == "paperWidth":
				require.Equal(t, "8.27", string(payload))
			}
		}

		w.Header().Set("Content-Type", "application/pdf")
		_, err = w.Write(stubConverterPDF("Vazirmatn-Regular"))
		assert.NoError(t, err)
	}))
	defer server.Close()

	r, err := gotenberg.New(
		gotenberg.Config{BaseURL: server.URL, Timeout: 5 * time.Second},
		cbnoop.New(),
		lognoop.New(),
		server.Client(),
	)
	require.NoError(t, err)

	pdf, err := r.RenderHTML(context.Background(), `<html lang="fa" dir="rtl"><body><p>سلام BNPL</p></body></html>`)
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(pdf, []byte("%PDF-")))
	require.ElementsMatch(t, []string{
		"index.html",
		"Vazirmatn-Regular.ttf",
		"Vazirmatn-Bold.ttf",
	}, sawFiles)
	require.Equal(t, "true", sawFailOnResource)
}

func TestRenderHTMLRejectsNonPDFAndErrorStatus(t *testing.T) {
	t.Parallel()

	t.Run("non pdf", func(t *testing.T) {
		t.Parallel()

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("not-a-pdf"))
		}))
		defer server.Close()

		r, err := gotenberg.New(
			gotenberg.Config{BaseURL: server.URL},
			cbnoop.New(),
			lognoop.New(),
			server.Client(),
		)
		require.NoError(t, err)

		_, err = r.RenderHTML(context.Background(), "<p>x</p>")
		require.Error(t, err)
		require.Contains(t, err.Error(), "not a PDF")
	})

	t.Run("status 503", func(t *testing.T) {
		t.Parallel()

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("busy"))
		}))
		defer server.Close()

		r, err := gotenberg.New(
			gotenberg.Config{BaseURL: server.URL},
			cbnoop.New(),
			lognoop.New(),
			server.Client(),
		)
		require.NoError(t, err)

		_, err = r.RenderHTML(context.Background(), "<p>x</p>")
		require.Error(t, err)
		require.Contains(t, err.Error(), "503")
	})
}

func TestRenderHTMLRejectsOversizedHTML(t *testing.T) {
	t.Parallel()

	r, err := gotenberg.New(
		gotenberg.Config{BaseURL: "http://gotenberg:3000", MaxBodyBytes: 64},
		cbnoop.New(),
		lognoop.New(),
		nil,
	)
	require.NoError(t, err)

	_, err = r.RenderHTML(context.Background(), "<p>"+strings.Repeat("متن ", 80)+"</p>")
	require.Error(t, err)
	require.Contains(t, err.Error(), "max body bytes")
}

func TestRenderHTMLHonorsContextTimeout(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("%PDF-1.7\n"))
	}))
	defer server.Close()

	r, err := gotenberg.New(
		gotenberg.Config{BaseURL: server.URL, Timeout: time.Second},
		cbnoop.New(),
		lognoop.New(),
		&http.Client{Timeout: time.Second},
	)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	_, err = r.RenderHTML(ctx, "<p>"+strings.Repeat("متن ", 20)+"</p>")
	require.Error(t, err)
}

func TestRenderHTMLRejectsIncompletePDF(t *testing.T) {
	t.Parallel()

	for _, payload := range []string{
		"%PDF-1.7\nxref\nstartxref\n9\n",
		"%PDF-1.7\nxref\nstartxref\n999999\n%%EOF\n",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, err := io.WriteString(w, payload)
			assert.NoError(t, err)
		}))
		t.Cleanup(server.Close)

		r, err := gotenberg.New(gotenberg.Config{BaseURL: server.URL}, cbnoop.New(), lognoop.New(), server.Client())
		require.NoError(t, err)
		pdf, err := r.RenderHTML(context.Background(), "<p>آزمون سند ناقص</p>")
		require.ErrorContains(t, err, "is incomplete")
		require.Nil(t, pdf)
	}
}

func TestRenderHTMLBoundsMultipartWithEmbeddedFonts(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("oversized multipart must be rejected before network I/O")
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(server.Close)

	r, err := gotenberg.New(
		gotenberg.Config{BaseURL: server.URL, MaxBodyBytes: 32 << 10},
		cbnoop.New(),
		lognoop.New(),
		server.Client(),
	)
	require.NoError(t, err)
	data, err := r.RenderHTML(context.Background(), "<p>متن کوتاه</p>")
	require.ErrorContains(t, err, "multipart request exceeds")
	require.Nil(t, data)
}

func TestRenderHTMLCancellationWhileWaitingForSlot(t *testing.T) {
	t.Parallel()

	entered, release := make(chan struct{}, 1), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case entered <- struct{}{}:
			<-release
			_, err := w.Write(stubConverterPDF("Vazirmatn-Regular"))
			assert.NoError(t, err)

		default:
			t.Error("a second conversion reached the provider while the slot was held")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	defer close(release)

	renderer, err := gotenberg.New(
		gotenberg.Config{BaseURL: server.URL, MaxConcurrent: 1},
		cbnoop.New(),
		lognoop.New(),
		server.Client(),
	)
	require.NoError(t, err)

	first := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		close(started)
		_, err := renderer.RenderHTML(context.Background(), "<p>اول</p>")
		first <- err
	}()

	<-started
	select {
	case <-entered:

	case err := <-first:
		t.Fatalf("first call did not reserve a live slot: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	data, err := renderer.RenderHTML(ctx, "<p>دوم</p>")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorContains(t, err, "wait for render slot")
	require.Nil(t, data)
}

func TestPreviewUsesRendererOwnedMarginNotice(t *testing.T) {
	t.Parallel()
	got := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		reader, err := req.MultipartReader()
		if !assert.NoError(t, err) {
			return
		}
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if !assert.NoError(t, err) {
				return
			}
			if part.FileName() == "index.html" {
				b, err := io.ReadAll(part)
				assert.NoError(t, err)
				got <- string(b)
			}
			_ = part.Close()
		}
		_, _ = w.Write(stubConverterPDF("Vazirmatn-Regular"))
	}))
	t.Cleanup(server.Close)

	r, err := gotenberg.New(gotenberg.Config{BaseURL: server.URL}, cbnoop.New(), lognoop.New(), server.Client())
	require.NoError(t, err)
	const body = "<html><body><p>Synthetic draft</p></body></html>"
	_, err = r.RenderPreviewHTML(context.Background(), body)
	require.NoError(t, err)
	_, err = r.RenderHTML(context.Background(), body)
	require.NoError(t, err)

	require.Len(t, got, 2)
	require.Contains(t, <-got, "PREVIEW ONLY - NOT FOR SIGNING")
	require.NotContains(t, <-got, "PREVIEW ONLY")
}

func TestRenderRejectsPDFWithFallbackFontEvenWhenHTTPAndPDFAreValid(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(stubConverterPDF("NotoSans-Regular"))
	}))
	t.Cleanup(server.Close)

	renderer, err := gotenberg.New(gotenberg.Config{BaseURL: server.URL}, cbnoop.New(), lognoop.New(), server.Client())
	require.NoError(t, err)
	out, err := renderer.RenderHTML(t.Context(), "<p>text</p>")
	require.ErrorContains(t, err, "non-Vazirmatn")
	require.Nil(t, out)
}

func stubConverterPDF(fontName string) []byte {
	const stream = "BT /F1 10 Tf 10 10 Td (text) Tj ET\n"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type3 /FontDescriptor 6 0 R /CharProcs << /test 5 0 R >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream),
		"<< /Type /FontDescriptor /FontName /AAAAAA+" + fontName + " >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offsets := make([]int, 0, len(objects))
	for i, object := range objects {
		offsets = append(offsets, b.Len())
		_, _ = fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}

	xref := b.Len()
	_, _ = fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		_, _ = fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}

	_, _ = fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return b.Bytes()
}

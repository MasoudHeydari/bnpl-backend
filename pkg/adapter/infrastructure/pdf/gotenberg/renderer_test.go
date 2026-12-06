package gotenberg_test

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf/gotenberg"
	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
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
		_, _ = w.Write([]byte("%PDF-1.7\n% mock gotenberg\n"))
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
		"footer.html",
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

package gotenberg

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf/fonts"
	"github.com/parstis/bnpl-backend/pkg/core/circuitbreaker"
	corelog "github.com/parstis/bnpl-backend/pkg/core/log"
	corepdf "github.com/parstis/bnpl-backend/pkg/core/pdf"
)

var (
	_ corepdf.Renderer        = (*Renderer)(nil)
	_ corepdf.PreviewRenderer = (*Renderer)(nil)
)

const (
	circuitName        = "pdf.gotenberg"
	previewCircuitName = "pdf.gotenberg.preview"
	pdfMagic           = "%PDF-"
)

// Renderer renders HTML to PDF through Gotenberg.
type Renderer struct {
	baseURL      string
	client       *http.Client
	breaker      circuitbreaker.CircuitBreaker
	logger       corelog.Logger
	slots        chan struct{}
	previewSlots chan struct{}
	maxBodyBytes int64
	convertURL   string
}

// New validates cfg and returns a Gotenberg-backed renderer.
//
// httpClient may be nil; a dedicated net/http.Client with Timeout is then
// created. The shared outbound infrastructure client is intentionally not
// required so Gotenberg timeouts stay isolated from other HTTP integrations.
func New(
	cfg Config,
	breaker circuitbreaker.CircuitBreaker,
	logger corelog.Logger,
	httpClient *http.Client,
) (*Renderer, error) {
	const op = "gotenberg.New"

	baseURL, timeout, maxConcurrent, maxBodyBytes, err := cfg.resolve()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	if breaker == nil {
		return nil, fmt.Errorf("%s: circuit breaker is required", op)
	}

	if logger == nil {
		return nil, fmt.Errorf("%s: logger is required", op)
	}

	client := httpClient
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}

	return &Renderer{
		baseURL:      baseURL,
		client:       client,
		breaker:      breaker,
		logger:       logger,
		slots:        make(chan struct{}, maxConcurrent),
		previewSlots: make(chan struct{}, 1),
		maxBodyBytes: maxBodyBytes,
		convertURL:   baseURL + convertPath,
	}, nil
}

// RenderHTML renders html into PDF bytes via Gotenberg Chromium convert/html.
func (r *Renderer) RenderHTML(ctx context.Context, html string) ([]byte, error) {
	return r.renderHTML(ctx, html, false)
}

// RenderPreviewHTML stamps every page with a sandboxed footer that the
// template cannot style. Preview carries its own local slot and breaker key.
func (r *Renderer) RenderPreviewHTML(ctx context.Context, html string) ([]byte, error) {
	return r.renderHTML(ctx, html, true)
}

func (r *Renderer) renderHTML(ctx context.Context, html string, preview bool) ([]byte, error) {
	const op = "gotenberg.Renderer.renderHTML"

	slots, circuit, footer := r.slots, circuitName, footerDocument()
	if preview {
		slots, circuit, footer = r.previewSlots, previewCircuitName, previewFooterDocument()
	}

	if strings.TrimSpace(html) == "" {
		return nil, fmt.Errorf("%s: %w", op, corepdf.ErrEmptyHTML)
	}

	if err := validateAuthoredAssets(html); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	document := prepareDocument(html)
	if int64(len(document)) > r.maxBodyBytes {
		return nil, fmt.Errorf("%s: html exceeds max body bytes %d", op, r.maxBodyBytes)
	}

	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()

	case <-ctx.Done():
		return nil, fmt.Errorf("%s: wait for render slot: %w", op, ctx.Err())
	}

	var pdf []byte

	err := r.breaker.Execute(ctx, circuit, func(ctx context.Context) error {
		body, contentType, err := r.buildMultipart(document, footer)
		if err != nil {
			return fmt.Errorf("%s: build multipart: %w", op, err)
		}

		if int64(body.Len()) > r.maxBodyBytes {
			return fmt.Errorf("%s: multipart request exceeds max body bytes %d", op, r.maxBodyBytes)
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.convertURL, body)
		if err != nil {
			return fmt.Errorf("%s: create request: %w", op, err)
		}

		req.Header.Set("Content-Type", contentType)
		// Do not log HTML/body; only transport metadata belongs in logs.
		req.Header.Set("Gotenberg-Trace", requestTrace(ctx))

		resp, err := r.client.Do(req)
		if err != nil {
			return fmt.Errorf("%s: do request: %w", op, err)
		}

		defer resp.Body.Close()

		payload, err := io.ReadAll(io.LimitReader(resp.Body, r.maxBodyBytes+1))
		if err != nil {
			return fmt.Errorf("%s: read response: %w", op, err)
		}

		if int64(len(payload)) > r.maxBodyBytes {
			return fmt.Errorf("%s: response exceeds max body bytes %d", op, r.maxBodyBytes)
		}

		if resp.StatusCode != http.StatusOK {
			r.logger.With(
				"status_code", resp.StatusCode,
				"content_length", len(payload),
			).Warn(corelog.Msg("gotenberg convert failed"))

			return fmt.Errorf("%s: unexpected status %d", op, resp.StatusCode)
		}

		if !hasPDFEnvelope(payload) {
			return fmt.Errorf("%s: response is not a PDF or is incomplete", op)
		}

		pdf = payload

		return nil
	})
	if err != nil {
		return nil, err
	}

	return pdf, nil
}

// hasPDFEnvelope rejects a truncated transport response even if its magic
// header survived. It does not replace a full PDF parser or signature verifier.
func hasPDFEnvelope(data []byte) bool {
	if !bytes.HasPrefix(data, []byte(pdfMagic)) {
		return false
	}

	end := bytes.TrimRight(data, " \r\n\t\f")
	if !bytes.HasSuffix(end, []byte("%%EOF")) {
		return false
	}

	beforeTrailer := end[:len(end)-len("%%EOF")]
	i := bytes.LastIndex(beforeTrailer, []byte("startxref"))
	if i < len(pdfMagic) || len(beforeTrailer)-i > 80 {
		return false
	}

	offset, err := strconv.ParseUint(string(bytes.TrimSpace(beforeTrailer[i+len("startxref"):])), 10, 64)
	return err == nil && offset > 0 && offset < uint64(i)
}

func (r *Renderer) buildMultipart(document, footer string) (*bytes.Buffer, string, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	err := writeFilePart(writer, "files", "index.html", "text/html; charset=utf-8", []byte(document))
	if err != nil {
		return nil, "", err
	}

	err = writeFilePart(writer, "files", regularFontFile, "font/ttf", fonts.Regular())
	if err != nil {
		return nil, "", err
	}

	err = writeFilePart(writer, "files", boldFontFile, "font/ttf", fonts.Bold())
	if err != nil {
		return nil, "", err
	}

	err = writeFilePart(writer, "files", footerFile, "text/html; charset=utf-8", []byte(footer))
	if err != nil {
		return nil, "", err
	}

	fields := map[string]string{
		"paperWidth":                  "8.27",
		"paperHeight":                 "11.7",
		"marginTop":                   "0.6",
		"marginBottom":                "0.7",
		"marginLeft":                  "0.55",
		"marginRight":                 "0.55",
		"printBackground":             "true",
		"preferCssPageSize":           "true",
		"failOnResourceLoadingFailed": "true",
		"skipNetworkIdleEvent":        "true",
		"skipNetworkAlmostIdleEvent":  "true",
	}
	for name, value := range fields {
		err = writer.WriteField(name, value)
		if err != nil {
			return nil, "", err
		}
	}

	err = writer.Close()
	if err != nil {
		return nil, "", err
	}

	return &body, writer.FormDataContentType(), nil
}

func writeFilePart(
	writer *multipart.Writer,
	fieldName string,
	filename string,
	_ string,
	content []byte,
) error {
	part, err := writer.CreateFormFile(fieldName, filename)
	if err != nil {
		return err
	}

	_, err = part.Write(content)

	return err
}

func requestTrace(ctx context.Context) string {
	if deadline, ok := ctx.Deadline(); ok {
		return fmt.Sprintf("bnpl-%d", deadline.UnixNano())
	}

	return fmt.Sprintf("bnpl-%d", time.Now().UnixNano())
}

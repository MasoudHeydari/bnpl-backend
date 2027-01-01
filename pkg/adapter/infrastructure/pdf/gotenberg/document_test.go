package gotenberg

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrepareDocumentInjectsPolicyAndFonts(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"head":      `<html><head><title>x</title></head><body>سلام</body></html>`,
		"html only": `<html><body>سلام</body></html>`,
		"fragment":  `<p>سلام</p>`,
	}

	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			out := prepareDocument(input, false)

			require.Contains(t, out, "Content-Security-Policy")
			require.Contains(t, out, "default-src 'none'")
			require.Contains(t, out, regularFontFile)
			require.Contains(t, out, boldFontFile)
			require.Contains(t, out, "سلام")
			require.NotContains(t, out, "http://")
			require.NotContains(t, out, "https://")
			require.NotContains(t, out, "data:font")
		})
	}
}

func TestPageMarginUsesDocumentFacesAndOwnsPreviewNotice(t *testing.T) {
	t.Parallel()

	preview := prepareDocument("<p>متن آزمایشی</p>", true)
	document := prepareDocument("<p>متن آزمایشی</p>", false)

	require.Contains(t, preview, `dir="rtl"`)
	require.Contains(t, preview, "@bottom-center")
	require.Contains(t, preview, "counter(page)")
	require.Contains(t, preview, "counter(pages)")
	require.Contains(t, preview, "NOT FOR SIGNING")
	require.NotContains(t, document, "NOT FOR SIGNING")
}

func TestAuthoredStyleCannotOverrideTypefaceOrPageMargin(t *testing.T) {
	t.Parallel()

	for _, html := range []string{
		`<style>@page{@bottom-center{content:none}}</style>`,
		`<style>@pa/**/ge{@bottom-center{content:none}}</style>`,
		`<style>@\70 age{@bottom-center{content:none}}</style>`,
		`<p style="font-family: serif !important">متن</p>`,
		`<style>p{font: italic 16px monospace}</style>`,
		`<svg><text font-family="serif">متن</text></svg>`,
	} {
		require.ErrorIs(t, validateAuthoredAssets(html), errUnsupportedDocumentAsset, html)
	}

	require.NoError(t, validateAuthoredAssets(`<style>p{font-weight:700;font-size:16px;page-break-after:always}</style><p>متن</p>`))
}

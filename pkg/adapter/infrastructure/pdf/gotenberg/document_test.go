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

			out := prepareDocument(input)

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

func TestFooterDocumentIsRTL(t *testing.T) {
	t.Parallel()

	out := footerDocument()

	require.Contains(t, out, `dir="rtl"`)
	require.Contains(t, out, "pageNumber")
	require.Contains(t, out, "totalPages")
	require.NotContains(t, out, "http://")
}

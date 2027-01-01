package gotenberg

import (
	"bytes"
	"errors"
	"strings"

	"rsc.io/pdf"
)

var errUnexpectedPDFFont = errors.New("PDF contains a non-Vazirmatn or unverifiable font")

// Verify the converter's output rather than relying on CSS inheritance:
// Chromium may silently substitute a different font for unsupported glyphs.
func verifyVazirmatnPDF(data []byte) (err error) {
	// Malformed converter responses may cause the PDF reader to panic. Do not
	// expose diagnostic text which could contain rendered document content.
	defer func() {
		if recover() != nil {
			err = errUnexpectedPDFFont
		}
	}()

	reader, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return errUnexpectedPDFFont
	}

	n := reader.NumPage()
	if n < 1 || n > 2048 {
		return errUnexpectedPDFFont
	}

	budget := 32768
	for page := 1; page <= n; page++ {
		resources := reader.Page(page).Resources()
		if !checkFontResources(resources, 0, &budget) || len(resources.Key("Font").Keys()) == 0 {
			return errUnexpectedPDFFont
		}
	}

	return nil
}

func checkFontResources(resources pdf.Value, depth int, budget *int) bool {
	if depth > 16 || *budget < 1 {
		return false
	}

	*budget--
	fonts := resources.Key("Font")
	for _, key := range fonts.Keys() {
		if !isEmbeddedVazirmatn(fonts.Key(key)) {
			return false
		}
	}

	// SVG and other markup can introduce form XObjects with their own fonts.
	// Raster images do not contain PDF text resources.
	forms := resources.Key("XObject")
	for _, key := range forms.Keys() {
		form := forms.Key(key)
		switch form.Key("Subtype").Name() {
		case "Image":

		case "Form":
			if own := form.Key("Resources"); !own.IsNull() && !checkFontResources(own, depth+1, budget) {
				return false
			}

		default:
			return false
		}
	}

	return true
}

func isEmbeddedVazirmatn(font pdf.Value) bool {
	desc := font.Key("FontDescriptor")
	name := font.Key("BaseFont").Name()
	switch font.Key("Subtype").Name() {
	case "Type3":
		// Chromium embeds these glyph outlines inside the PDF.
		return isVazirmatnName(desc.Key("FontName").Name()) && len(font.Key("CharProcs").Keys()) > 0

	case "Type0":
		// Composite TrueType fonts put the font program on the descendant.
		children := font.Key("DescendantFonts")
		if children.Len() != 1 || !isVazirmatnName(name) {
			return false
		}

		desc = children.Index(0).Key("FontDescriptor")

	case "TrueType":
		if !isVazirmatnName(name) {
			return false
		}

	default:
		return false
	}

	return isVazirmatnName(desc.Key("FontName").Name()) &&
		(!desc.Key("FontFile2").IsNull() || !desc.Key("FontFile3").IsNull())
}

func isVazirmatnName(name string) bool {
	if prefix, suffix, found := strings.Cut(name, "+"); found {
		if len(prefix) != 6 {
			return false
		}

		for i := range prefix {
			if prefix[i] < 'A' || prefix[i] > 'Z' {
				return false
			}
		}

		name = suffix
	}

	return name == "Vazirmatn-Regular" || name == "Vazirmatn-Bold"
}

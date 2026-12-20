package gotenberg

import (
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

var (
	errUnsupportedDocumentAsset = errors.New("external or unsupported document asset")
	assetCSS                    = regexp.MustCompile(`(?i)@import|url[[:space:]]*\(`)
	reservedCSS                 = regexp.MustCompile(`(?i)@(?:page|font-face)\b|(?:^|[;{])[[:space:]]*font(?:-family)?[[:space:]]*:`)
	cssComment                  = regexp.MustCompile(`(?s)/\*.*?\*/`)
)

// validateAuthoredAssets rejects references to resources not uploaded by BNPL
// before rendering. Chromium still receives its own deny-by-default CSP.
func validateAuthoredAssets(source string) error {
	z := html.NewTokenizer(strings.NewReader(source))
	inStyle := false
	for {
		switch z.Next() {
		case html.ErrorToken:
			if errors.Is(z.Err(), io.EOF) {
				return nil
			}

			return errUnsupportedDocumentAsset

		case html.TextToken:
			if inStyle && !validAuthoredCSS(string(z.Text())) {
				return errUnsupportedDocumentAsset
			}

		case html.EndTagToken:
			name, _ := z.TagName()
			if string(name) == "style" {
				inStyle = false
			}

		case html.StartTagToken, html.SelfClosingTagToken:
			name, more := z.TagName()
			tag := string(name)
			if tag == "style" {
				inStyle = true
			}

			switch tag {
			case "base", "iframe", "embed", "object", "script", "link", "form":
				return errUnsupportedDocumentAsset
			}

			for more {
				key, value, hasMore := z.TagAttr()
				if !validAuthoredAttr(tag, string(key), string(value)) {
					return errUnsupportedDocumentAsset
				}

				more = hasMore
			}
		}
	}
}

func validAuthoredAttr(tag, key, value string) bool {
	switch key {
	case "style":
		return validAuthoredCSS(value)

	case "face", "font-family", "http-equiv", "srcset", "poster", "background":
		return false

	case "href", "xlink:href":
		if tag == "a" {
			u, err := url.Parse(strings.TrimSpace(value))
			return err == nil && (u.Scheme == "" || u.Scheme == "https" || u.Scheme == "http" || u.Scheme == "mailto")
		}

		return strings.HasPrefix(strings.TrimSpace(value), "#")

	case "src":
		// Only inert bitmap data images supplied in the document are valid.
		if tag != "img" {
			return false
		}

		v := strings.ToLower(strings.TrimSpace(value))
		for _, prefix := range []string{"data:image/png;base64,", "data:image/jpeg;base64,", "data:image/webp;base64,"} {
			if strings.HasPrefix(v, prefix) {
				return true
			}
		}

		return false
	}

	return true
}

// Keep page margin rules (including the preview notice) and typeface selection
// under the BNPL renderer. Escaped CSS is not supported in authored templates.
func validAuthoredCSS(value string) bool {
	canonical := cssComment.ReplaceAllString(value, "")
	return !strings.Contains(canonical, "\\") && !assetCSS.MatchString(canonical) && !reservedCSS.MatchString(canonical)
}

package gotenberg

import (
	"regexp"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf/fonts"
)

// contentSecurityPolicy blocks scripts and every network or file fetch; only
// inline styles and same-directory font/image assets uploaded with the request
// are allowed.
const contentSecurityPolicy = "default-src 'none'; style-src 'unsafe-inline'; " +
	"font-src 'self'; img-src 'self' data:"

const (
	regularFontFile = "Vazirmatn-Regular.ttf"
	boldFontFile    = "Vazirmatn-Bold.ttf"
	previewNotice   = "پیش‌نمایش آزمایشی؛ فاقد اعتبار حقوقی / PREVIEW ONLY - NOT FOR SIGNING"
)

var (
	headOpenPattern = regexp.MustCompile(`(?is)<head(\s[^>]*)?>`)
	htmlOpenPattern = regexp.MustCompile(`(?is)<html(\s[^>]*)?>`)
)

// baseStyle uses document-local faces for body and Chromium page margin boxes.
// A separately rendered footer cannot use the uploaded font faces.
func baseStyle(preview bool) string {
	var b strings.Builder

	b.WriteString("@font-face{font-family:'" + fonts.FamilyName + "';font-weight:400;font-style:normal;")
	b.WriteString("src:url('" + regularFontFile + "') format('truetype');}")
	b.WriteString("@font-face{font-family:'" + fonts.FamilyName + "';font-weight:700;font-style:normal;")
	b.WriteString("src:url('" + boldFontFile + "') format('truetype');}")
	b.WriteString("@page{size:A4;margin:18mm 16mm 22mm 16mm;")
	b.WriteString("@bottom-center{content:")
	if preview {
		b.WriteString("'" + previewNotice + " | ' ")
	}

	b.WriteString("counter(page) ' / ' counter(pages);font-family:'" + fonts.FamilyName + "';")
	b.WriteString("font-weight:400;font-size:10px;color:#555;direction:ltr;}}")
	b.WriteString("*,*::before,*::after,*::marker{font-family:'" + fonts.FamilyName + "' !important;}")
	b.WriteString("html,body{-webkit-print-color-adjust:exact;print-color-adjust:exact;}")
	b.WriteString("table{border-collapse:collapse;width:100%;}")
	b.WriteString("thead{display:table-header-group;}")
	b.WriteString("tfoot{display:table-footer-group;}")
	b.WriteString("tr,img{page-break-inside:avoid;}")

	return b.String()
}

// prepareDocument injects the security policy and base style into html.
func prepareDocument(html string, preview bool) string {
	injection := `<meta http-equiv="Content-Security-Policy" content="` + contentSecurityPolicy + `">` +
		`<meta charset="utf-8"><style>` + baseStyle(preview) + `</style>`

	if loc := headOpenPattern.FindStringIndex(html); loc != nil {
		return html[:loc[1]] + injection + html[loc[1]:]
	}

	if loc := htmlOpenPattern.FindStringIndex(html); loc != nil {
		return html[:loc[1]] + "<head>" + injection + "</head>" + html[loc[1]:]
	}

	return "<!doctype html><html lang=\"fa\" dir=\"rtl\"><head>" + injection +
		"</head><body>" + html + "</body></html>"
}

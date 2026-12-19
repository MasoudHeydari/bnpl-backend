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
	footerFile      = "footer.html"
)

var (
	headOpenPattern = regexp.MustCompile(`(?is)<head(\s[^>]*)?>`)
	htmlOpenPattern = regexp.MustCompile(`(?is)<html(\s[^>]*)?>`)
)

// baseStyle gives documents A4 pages, Vazirmatn via uploaded sibling fonts, and
// table behavior that keeps long tables readable across pages. Template styles
// come later and may override these defaults.
func baseStyle() string {
	var b strings.Builder

	b.WriteString("@font-face{font-family:'" + fonts.FamilyName + "';font-weight:400;font-style:normal;")
	b.WriteString("src:url('" + regularFontFile + "') format('truetype');}")
	b.WriteString("@font-face{font-family:'" + fonts.FamilyName + "';font-weight:700;font-style:normal;")
	b.WriteString("src:url('" + boldFontFile + "') format('truetype');}")
	b.WriteString("@page{size:A4;margin:18mm 16mm 22mm 16mm;}")
	b.WriteString("html,body{font-family:'" + fonts.FamilyName + "',sans-serif;")
	b.WriteString("-webkit-print-color-adjust:exact;print-color-adjust:exact;}")
	b.WriteString("table{border-collapse:collapse;width:100%;}")
	b.WriteString("thead{display:table-header-group;}")
	b.WriteString("tfoot{display:table-footer-group;}")
	b.WriteString("tr,img{page-break-inside:avoid;}")

	return b.String()
}

// prepareDocument injects the security policy and base style into html.
func prepareDocument(html string) string {
	injection := `<meta http-equiv="Content-Security-Policy" content="` + contentSecurityPolicy + `">` +
		`<meta charset="utf-8"><style>` + baseStyle() + `</style>`

	if loc := headOpenPattern.FindStringIndex(html); loc != nil {
		return html[:loc[1]] + injection + html[loc[1]:]
	}

	if loc := htmlOpenPattern.FindStringIndex(html); loc != nil {
		return html[:loc[1]] + "<head>" + injection + "</head>" + html[loc[1]:]
	}

	return "<!doctype html><html lang=\"fa\" dir=\"rtl\"><head>" + injection +
		"</head><body>" + html + "</body></html>"
}

// footerDocument is a minimal RTL footer with page numbers. It relies on the
// Vazirmatn font installed in the Gotenberg image because footer contexts cannot
// load uploaded sibling assets.
func footerDocument() string {
	return `<!doctype html><html lang="fa" dir="rtl"><head><meta charset="utf-8">` +
		`<style>body{font-family:'` + fonts.FamilyName + `',sans-serif;font-size:10px;` +
		`width:100%;text-align:center;color:#555;margin:0;padding:0 16px;}` +
		`</style></head><body>` +
		`<span class="pageNumber"></span> / <span class="totalPages"></span>` +
		`</body></html>`
}

func previewFooterDocument() string {
	const notice = `<strong>پیش‌نمایش آزمایشی؛ فاقد اعتبار حقوقی / PREVIEW ONLY - NOT FOR SIGNING</strong><br>`
	return strings.Replace(footerDocument(), `<span class="pageNumber">`, notice+`<span class="pageNumber">`, 1)
}

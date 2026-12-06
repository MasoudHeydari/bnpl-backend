// Package pdf documents the adapter-side PDF rendering implementations.
//
// Concrete renderers implement pkg/core/pdf.Renderer:
//
//   - gotenberg converts self-contained HTML to PDF through an external
//     Gotenberg Chromium service (production and development).
//
// Offline Vazirmatn fonts live in the fonts subpackage and are uploaded with
// every convert request. Chromium is never installed in the BNPL runtime image.
package pdf

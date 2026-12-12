// Package pdf documents the adapter-side PDF rendering implementations.
//
// Concrete renderers implement pkg/core/pdf.Renderer. Selection happens only in
// infrastructure wiring via the provider field:
//
//   - noop refuses RenderHTML with core/pdf.ErrUnavailable (development/tests)
//   - gotenberg converts self-contained HTML through an external Gotenberg
//     Chromium service
//
// Offline Vazirmatn fonts live in the fonts subpackage and are uploaded with
// every Gotenberg convert request. Chromium is never installed in the BNPL
// runtime image. Core and use cases must not branch on the selected provider.
package pdf

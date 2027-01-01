// Package pdf defines the core abstraction for rendering documents to PDF.
//
// Domain and application code depend on Renderer instead of a concrete PDF
// engine. Implementations live in adapters (for example a headless-browser
// HTML to PDF renderer); this package intentionally imports no PDF library.
package pdf

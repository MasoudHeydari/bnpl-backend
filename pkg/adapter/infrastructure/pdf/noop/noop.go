// Package noop provides a PDF renderer that refuses to render.
//
// It satisfies wiring when development runs without Gotenberg. RenderHTML
// returns core/pdf.ErrUnavailable so agreement generation fails closed instead
// of inventing a document.
package noop

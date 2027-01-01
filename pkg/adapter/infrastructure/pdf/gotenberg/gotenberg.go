// Package gotenberg implements core/pdf.Renderer by calling a Gotenberg
// Chromium convert endpoint over HTTP.
//
// The adapter uploads a self-contained index.html plus offline Vazirmatn font
// assets as multipart/form-data. It never asks Gotenberg to fetch remote URLs.
// Core use cases depend only on pdf.Renderer; they never import this package.
package gotenberg

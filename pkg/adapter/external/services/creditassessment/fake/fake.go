//go:build development

// Package fake serves fixture-backed credit signals in development builds.
// It does not evaluate policies, grant credit, or write BNPL data.
package fake

// Package decisionrs previously exposed HTTP resources for governed checkout
// decisions. Phase 5 removed the direct POS Decision API; Partner Checkout
// Session is the only supported origination path. The package remains as an
// empty registration hook for composition-root compatibility.
package decisionrs

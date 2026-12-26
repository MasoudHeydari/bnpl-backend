// Package merchantcommission defines the managed merchant commission rate
// policy family.
//
// Evaluators are pure and deterministic: they receive purchase facts
// explicitly and must not query databases, publish messages, call external
// services, read application configuration, or call time.Now.
package merchantcommission

// Package customerfinancingfee defines the managed customer financing fee
// policy family.
//
// Evaluators are pure and deterministic: they receive installment facts
// explicitly and must not query databases, publish messages, call external
// services, read application configuration, or call time.Now.
package customerfinancingfee

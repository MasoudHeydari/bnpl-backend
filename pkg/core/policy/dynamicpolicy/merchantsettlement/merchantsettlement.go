// Package merchantsettlement defines the managed merchant settlement schedule
// policy family.
//
// Evaluators are pure and deterministic: they receive an activation instant
// explicitly and must not query databases, publish messages, call external
// services, read application configuration, or call time.Now.
package merchantsettlement

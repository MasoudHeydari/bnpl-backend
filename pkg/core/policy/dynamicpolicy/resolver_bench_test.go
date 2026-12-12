package dynamicpolicy

import (
	"encoding/json"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
)

// These benchmarks measure only the in-memory evaluator: compiled predicates
// over an already loaded Snapshot. They exclude PostgreSQL, the family lock,
// JSON decoding of rows and compileRows. The documented target is a p99 below
// 5ms for the largest admitted snapshot (1000 candidates per scope); each
// benchmark also reports its own p50/p99 so the target can be checked.

const (
	benchFirstFamily   = "bench_first"
	benchCollectFamily = "bench_collect"

	// benchLatencySamples is the number of individually timed calls used to
	// derive p50/p99 after the throughput loop has finished.
	benchLatencySamples = 20_000
)

func benchRegistry(b *testing.B) *Registry {
	b.Helper()

	fields := map[string]condition.Kind{
		"amount":      condition.Integer,
		"currency":    condition.String,
		"credit_kind": condition.String,
	}
	validate := func(raw json.RawMessage) error {
		var v map[string]any

		return json.Unmarshal(raw, &v)
	}

	registry, err := NewRegistry(
		Family{
			Code:             benchFirstFamily,
			SchemaVersion:    1,
			EvaluatorVersion: "v1",
			Schema:           json.RawMessage(`{"type":"object"}`),
			Scopes:           []string{"global", "credit_owner"},
			Fields:           fields,
			Composition:      CompositionFirstMatch,
			Validate:         validate,
		},
		Family{
			Code:             benchCollectFamily,
			SchemaVersion:    1,
			EvaluatorVersion: "v1",
			Schema:           json.RawMessage(`{"type":"object"}`),
			Scopes:           []string{"global", "credit_owner"},
			Fields:           fields,
			Composition:      CompositionCollectMatches,
			Validate:         validate,
		},
	)
	if err != nil {
		b.Fatal(err)
	}

	return registry
}

// benchExpression is a representative admin condition: a conjunction of an
// integer comparison, a membership test and a negation (6 nodes).
func benchExpression(minAmount int) *condition.Expression {
	return &condition.Expression{All: []condition.Expression{
		{Field: "amount", Operator: "gte", Value: json.RawMessage(fmt.Sprint(minAmount))},
		{Any: []condition.Expression{
			{Field: "currency", Operator: "eq", Value: json.RawMessage(`"IRR"`)},
			{Field: "currency", Operator: "in", Value: json.RawMessage(`["USD","EUR"]`)},
		}},
		{Not: &condition.Expression{Field: "credit_kind", Operator: "eq", Value: json.RawMessage(`"blocked"`)}},
	}}
}

// benchSnapshot builds perScope candidates in each of the global and owner
// scopes. Roughly one candidate in five has a threshold the facts satisfy, so a
// match is found but most conditions are evaluated.
func benchSnapshot(b *testing.B, registry *Registry, family string, perScope int, now time.Time) *Snapshot {
	b.Helper()

	var candidates []Candidate

	for scopeIndex, scope := range []Scope{{Type: "global", ID: "*"}, {Type: "credit_owner", ID: "owner-1"}} {
		for i := range perScope {
			threshold := 1_000_000 // does not match
			if i%5 == 0 {
				threshold = 100 // matches amount=5_000
			}

			candidates = append(candidates, Candidate{
				AssignmentID: fmt.Sprintf("%s-%s-%d", family, scope.Type, i),
				PolicyID:     "policy",
				Version:      "1",
				Family:       family,
				Scope:        scope.Type,
				SubjectID:    scope.ID,
				// Distinct across scopes so first_match is never an ambiguity.
				Priority:         i*2 + scopeIndex,
				ValidFrom:        now.Add(-time.Hour),
				SchemaVersion:    1,
				EvaluatorVersion: "v1",
				Configuration:    json.RawMessage(`{"limit":10}`),
				Conditions:       benchExpression(threshold),
			})
		}
	}

	snapshot, err := NewSnapshot(registry, candidates)
	if err != nil {
		b.Fatal(err)
	}

	return snapshot
}

func benchFacts() map[string]condition.Value {
	return map[string]condition.Value{
		"amount":      condition.IntegerValue(5_000),
		"currency":    condition.StringValue("IRR"),
		"credit_kind": condition.StringValue("pay_in_installments"),
	}
}

// reportLatency times call individually after the throughput loop and reports
// p50/p99 in nanoseconds. It is separate from the loop so per-call clock reads
// do not inflate ns/op.
func reportLatency(b *testing.B, call func() error) {
	b.Helper()
	b.StopTimer()

	samples := make([]int64, benchLatencySamples)

	for i := range samples {
		start := time.Now()
		if err := call(); err != nil {
			b.Fatal(err)
		}

		samples[i] = time.Since(start).Nanoseconds()
	}

	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })

	b.ReportMetric(float64(samples[len(samples)/2]), "p50-ns")
	b.ReportMetric(float64(samples[len(samples)*99/100]), "p99-ns")
	b.ReportMetric(float64(samples[len(samples)-1]), "max-ns")
}

func BenchmarkResolveFirstMatch(b *testing.B) {
	registry := benchRegistry(b)
	family, _ := registry.Family(benchFirstFamily)
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	facts := benchFacts()
	scopes := []Scope{{Type: "global", ID: "*"}, {Type: "credit_owner", ID: "owner-1"}}

	for _, perScope := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("candidates_per_scope=%d", perScope), func(b *testing.B) {
			snapshot := benchSnapshot(b, registry, benchFirstFamily, perScope, now)
			call := func() error {
				_, err := snapshot.ResolveFamily(family, scopes, facts, now)

				return err
			}

			b.ReportAllocs()
			b.ResetTimer()

			for range b.N {
				if err := call(); err != nil {
					b.Fatal(err)
				}
			}

			reportLatency(b, call)
		})
	}
}

func BenchmarkSelectCollectMatches(b *testing.B) {
	registry := benchRegistry(b)
	family, _ := registry.Family(benchCollectFamily)
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	facts := benchFacts()
	scopes := []Scope{{Type: "global", ID: "*"}, {Type: "credit_owner", ID: "owner-1"}}

	for _, perScope := range []int{10, 100, 1000} {
		b.Run(fmt.Sprintf("candidates_per_scope=%d", perScope), func(b *testing.B) {
			snapshot := benchSnapshot(b, registry, benchCollectFamily, perScope, now)
			call := func() error {
				selection, err := snapshot.Select(family, scopes, facts, now)
				if err != nil {
					return err
				}

				if len(selection.Selected) == 0 {
					return ErrNotConfigured
				}

				return nil
			}

			b.ReportAllocs()
			b.ResetTimer()

			for range b.N {
				if err := call(); err != nil {
					b.Fatal(err)
				}
			}

			reportLatency(b, call)
		})
	}
}

func BenchmarkConditionMatch(b *testing.B) {
	fields := map[string]condition.Kind{
		"amount":      condition.Integer,
		"currency":    condition.String,
		"credit_kind": condition.String,
	}

	predicate, err := condition.Compile(benchExpression(100), fields)
	if err != nil {
		b.Fatal(err)
	}

	facts := benchFacts()
	call := func() error {
		ok, e := predicate.Match(facts)
		if e != nil {
			return e
		}

		if !ok {
			return ErrNotConfigured
		}

		return nil
	}

	b.ReportAllocs()
	b.ResetTimer()

	for range b.N {
		if err := call(); err != nil {
			b.Fatal(err)
		}
	}

	reportLatency(b, call)
}

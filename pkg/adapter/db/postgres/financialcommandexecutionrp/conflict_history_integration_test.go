//go:build development && integration

package financialcommandexecutionrp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	conflictObservationA = `{"generation":1,"detected_at":"2026-12-26T08:00:00Z","reason":"different_financial_result","result":{"id":"a","items":[1,2]},"evidence":{"amount":100,"facts":["x","y"]}}`
	conflictObservationB = `{"generation":2,"detected_at":"2026-12-26T08:00:01Z","reason":"different_financial_result","result":{"id":"b"}}`
	conflictObservationC = `{"generation":3,"detected_at":"2026-12-26T08:00:02Z","reason":"different_financial_result","result":{"id":"c"}}`
	conflictObservationD = `{"generation":3,"detected_at":"2026-12-26T08:00:03Z","reason":"different_financial_result","result":{"id":"d"}}`
	conflictObservationE = `{"generation":3,"detected_at":"2026-12-26T08:00:04Z","reason":"different_financial_result","result":{"id":"e"}}`
)

func conflictHistoryJSON(observations ...string) string {
	return "[" + strings.Join(observations, ",") + "]"
}

func rawExecutionUpdate(ctx context.Context, pool *postgres.Pool, statement string, args ...any) error {
	return pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, err := postgres.MustTx(tx).Exec(ctx, statement, args...)
			return err
		})
	})
}

// Exercise the database guard directly using the restricted runtime role.
// Do not use the repository to build updates: it already appends correctly.
func TestFinancialConflictHistoryAppendOnlyPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	store := financialcommandexecutionrp.New()
	now := time.Now().UTC()
	original := conflictHistoryJSON(conflictObservationA, conflictObservationB, conflictObservationC, conflictObservationA)
	withOne := conflictHistoryJSON(conflictObservationA, conflictObservationB, conflictObservationC, conflictObservationA, conflictObservationD)
	withTwo := conflictHistoryJSON(conflictObservationA, conflictObservationB, conflictObservationC, conflictObservationA, conflictObservationD, conflictObservationE)
	setHistory := "UPDATE financial_command_executions SET conflict_evidence=$2::jsonb WHERE command_id=$1"

	seed := func(t *testing.T) uuid.UUID {
		t.Helper()

		id := uuid.New()
		ensureExecution(t, ctx, pool, store, id, "merchant_entitlement.record", map[string]string{"source_id": uuid.NewString()}, now)
		for i := 0; i < 3; i++ {
			claimExecution(t, ctx, pool, store, id, now.Add(time.Duration(i)*time.Second), time.Second)
		}

		return id
	}
	id := seed(t)
	require.Empty(t, loadExecution(t, ctx, pool, store, id).ConflictEvidence)
	require.NoError(t, rawExecutionUpdate(ctx, pool, setHistory, id, conflictHistoryJSON(conflictObservationA)))
	require.NoError(t, rawExecutionUpdate(ctx, pool, setHistory, id, conflictHistoryJSON(conflictObservationA, conflictObservationB)))
	require.NoError(t, rawExecutionUpdate(ctx, pool, setHistory, id, original))
	// JSON object keys may be reordered without changing their JSONB values.
	keyOrderEquivalent := conflictHistoryJSON(conflictObservationA, `{"result":{"id":"b"},"reason":"different_financial_result","detected_at":"2026-12-26T08:00:01Z","generation":2}`, conflictObservationC, conflictObservationA)
	require.NoError(t, rawExecutionUpdate(ctx, pool, setHistory, id, keyOrderEquivalent))

	replaceA := func(old, new string) string {
		modifiedA := strings.Replace(conflictObservationA, old, new, 1)
		return conflictHistoryJSON(modifiedA, conflictObservationB, conflictObservationC, conflictObservationA)
	}
	tests := []struct {
		name string
		next any
	}{
		{"remove_first", conflictHistoryJSON(conflictObservationB, conflictObservationC, conflictObservationA)},
		{"remove_middle", conflictHistoryJSON(conflictObservationA, conflictObservationC, conflictObservationA)},
		{"remove_duplicate", conflictHistoryJSON(conflictObservationA, conflictObservationB, conflictObservationC)},
		{"remove_all", "[]"},
		{"null", nil},
		{"reorder", conflictHistoryJSON(conflictObservationB, conflictObservationA, conflictObservationC, conflictObservationA)},
		{"reverse", conflictHistoryJSON(conflictObservationA, conflictObservationC, conflictObservationB, conflictObservationA)},
		{"insert_middle", conflictHistoryJSON(conflictObservationA, conflictObservationD, conflictObservationB, conflictObservationC, conflictObservationA)},
		{"generation", replaceA(`"generation":1`, `"generation":9`)},
		{"detected_at", replaceA("2026-12-26T08:00:00Z", "2026-12-26T08:00:09Z")},
		{"reason", replaceA("different_financial_result", "observation_after_conflict")},
		{"result", replaceA(`"id":"a"`, `"id":"z"`)},
		{"evidence", replaceA(`"amount":100`, `"amount":101`)},
		{"extra_field", replaceA(`"generation":1`, `"generation":1,"extra":"unexpected"`)},
		{"missing_field", replaceA(`"generation":1,`, "")},
		{"nested_array_order", replaceA("[1,2]", "[2,1]")},
		{"nested_array_insert", replaceA("[1,2]", "[1,2,3]")},
		{"nested_object_field", replaceA(`"amount":100`, `"amount":100,"currency":"IRR"`)},
		{"malformed_object", "{}"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			candidateID := seed(t)
			require.NoError(t, rawExecutionUpdate(ctx, pool, setHistory, candidateID, original))
			err := rawExecutionUpdate(ctx, pool, setHistory, candidateID, tc.next)
			require.ErrorContains(t, err, "23514")
			require.JSONEq(t, original, string(loadExecution(t, ctx, pool, store, candidateID).ConflictEvidence))
		})
	}
	require.NoError(t, rawExecutionUpdate(ctx, pool, setHistory, id, withOne))
	require.NoError(t, rawExecutionUpdate(ctx, pool, setHistory, id, withTwo))
	require.NoError(t, rawExecutionUpdate(ctx, pool, setHistory, id, withTwo))
	require.ErrorContains(t, rawExecutionUpdate(ctx, pool, "UPDATE financial_command_executions SET generation=generation+1 WHERE command_id=$1", id), "23514")
	require.JSONEq(t, withTwo, string(loadExecution(t, ctx, pool, store, id).ConflictEvidence))
}

func TestFinancialCompletedEvidenceImmutablePostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	store := financialcommandexecutionrp.New()
	now := time.Now().UTC()
	evidence := json.RawMessage(`{"nested":{"items":[1,2]},"amount":100}`)
	result := json.RawMessage(`{"id":"11fab439-fc79-5ec2-b55f-2fd36f7030b8"}`)
	seed := func(t *testing.T) (uuid.UUID, claimedLease) {
		t.Helper()

		id := uuid.New()
		ensureExecution(t, ctx, pool, store, id, "merchant_entitlement.record", map[string]string{"source_id": uuid.NewString()}, now)
		owner := claimExecution(t, ctx, pool, store, id, now, time.Second)
		require.NoError(t, observeExecution(ctx, pool, store, id, owner, result, evidence, now))

		// Adding independent new keys must not change existing evidence.
		require.NoError(t, rawExecutionUpdate(ctx, pool, "UPDATE financial_command_executions SET evidence=evidence||'{\"currency\":\"IRR\"}'::jsonb WHERE command_id=$1", id))
		return id, owner
	}
	for _, changed := range []string{
		`{"nested":{"items":[2,1]},"amount":100,"currency":"IRR"}`,
		`{"nested":{"items":[1,2,3]},"amount":100,"currency":"IRR"}`,
		`{"nested":{"items":[1,2],"extra":true},"amount":100,"currency":"IRR"}`,
	} {
		t.Run(changed, func(t *testing.T) {
			id, _ := seed(t)
			err := rawExecutionUpdate(ctx, pool, "UPDATE financial_command_executions SET evidence=$2::jsonb WHERE command_id=$1", id, changed)
			require.ErrorContains(t, err, "23514")
		})
	}
	id, owner := seed(t)
	err := observeExecution(ctx, pool, store, id, owner, json.RawMessage(`{"id":"2ed6911e-ce0e-5b19-a9c8-4798961ae506"}`), nil, now)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	require.ErrorContains(t, rawExecutionUpdate(ctx, pool, "UPDATE financial_command_executions SET result='{\"id\":\"new\"}'::jsonb WHERE command_id=$1", id), "23514")
	require.ErrorContains(t, rawExecutionUpdate(ctx, pool, "UPDATE financial_command_executions SET dispatch_tokens='{}'::jsonb WHERE command_id=$1", id), "23514")
	require.ErrorContains(t, rawExecutionUpdate(ctx, pool, "UPDATE financial_command_executions SET dispatch_tokens=jsonb_build_object('1',gen_random_uuid()) WHERE command_id=$1", id), "23514")
	require.JSONEq(t, string(result), string(loadExecution(t, ctx, pool, store, id).Result))
}

func TestFinancialConflictHistoryConcurrentObservationPostgreSQL(t *testing.T) {
	ctx, pool := runtimePool(t)
	second := secondRuntimePool(t, ctx)
	store := financialcommandexecutionrp.New()
	id := uuid.New()
	now := time.Now().UTC()
	ensureExecution(t, ctx, pool, store, id, "merchant_entitlement.record", map[string]string{"source_id": uuid.NewString()}, now)
	first := claimExecution(t, ctx, pool, store, id, now, time.Second)
	another := claimExecution(t, ctx, second, store, id, now.Add(time.Second), time.Second)
	winner := claimExecution(t, ctx, pool, store, id, now.Add(2*time.Second), time.Second)
	success := json.RawMessage(`{"id":"11fab439-fc79-5ec2-b55f-2fd36f7030b8"}`)
	require.NoError(t, observeExecution(ctx, pool, store, id, winner, success, nil, now.Add(2*time.Second)))

	barrier := make(chan struct{})
	ready := make(chan struct{}, 2)
	done := make(chan error, 2)
	for _, worker := range []struct {
		connection *postgres.Pool
		owner      claimedLease
		result     string
	}{
		{pool, first, "2ed6911e-ce0e-5b19-a9c8-4798961ae506"},
		{second, another, "3380f1e4-ed8c-5a43-b897-64f33c7f9dd2"},
	} {
		go func() {
			ready <- struct{}{}
			<-barrier
			result := json.RawMessage(fmt.Sprintf(`{"id":%q}`, worker.result))
			done <- observeExecution(ctx, worker.connection, store, id, worker.owner, result, nil, now.Add(3*time.Second))
		}()
	}
	<-ready
	<-ready
	close(barrier)
	for i := 0; i < 2; i++ {
		require.True(t, cerr.IsCode(<-done, cerr.CodeConflict))
	}

	// New connections and repository instance exercise durable history
	// independently of the two processing workers' in-memory state.
	restartedPool := secondRuntimePool(t, ctx)
	restartedStore := financialcommandexecutionrp.New()
	row := loadExecution(t, ctx, restartedPool, restartedStore, id)
	require.JSONEq(t, string(success), string(row.Result))
	var observations []struct {
		Generation int64             `json:"generation"`
		Result     map[string]string `json:"result"`
	}
	require.NoError(t, json.Unmarshal(row.ConflictEvidence, &observations))
	require.Len(t, observations, 2)
	require.ElementsMatch(t, []int64{first.generation, another.generation}, []int64{observations[0].Generation, observations[1].Generation})
	require.ElementsMatch(t, []string{"2ed6911e-ce0e-5b19-a9c8-4798961ae506", "3380f1e4-ed8c-5a43-b897-64f33c7f9dd2"}, []string{observations[0].Result["id"], observations[1].Result["id"]})
	err := observeExecution(ctx, restartedPool, restartedStore, id, first, json.RawMessage(`{"id":"2ed6911e-ce0e-5b19-a9c8-4798961ae506"}`), nil, now.Add(4*time.Second))
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	require.JSONEq(t, string(row.ConflictEvidence), string(loadExecution(t, ctx, restartedPool, restartedStore, id).ConflictEvidence))
}

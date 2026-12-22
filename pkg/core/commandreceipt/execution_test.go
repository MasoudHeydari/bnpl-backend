package commandreceipt

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type memoryPool struct {
	store *MemoryExecutions
}

func (p memoryPool) Conn(ctx context.Context, handler repo.ConnHandler) error {
	return handler(ctx, memoryConn{store: p.store})
}

func (memoryPool) Close() error { return nil }

type memoryConn struct {
	repo.Conn
	store *MemoryExecutions
}

func (c memoryConn) Tx(ctx context.Context, handler repo.TxHandler) error {
	if c.store == nil {
		return handler(ctx, memoryTx{})
	}

	snapshot := c.store.snapshot()
	err := handler(ctx, memoryTx{})
	if err != nil {
		c.store.restore(snapshot)
	}

	return err
}

type memoryTx struct{ repo.Tx }

func TestRunExclusiveSerializesConcurrentSend(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	var sends atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	req := ExecutionRequest{
		CommandID: uuid.New(), Operation: "merchant_entitlement.record",
		Intent: map[string]any{"source_id": "contract-1"}, Policy: ReplayExactIdempotent, Now: time.Unix(100, 0).UTC(),
	}

	var wg sync.WaitGroup
	results := make([]string, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			out, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
				if sends.Add(1) == 1 {
					close(started)
					<-release
				}

				return "ent-1", nil
			})
			results[i] = out
			errs[i] = err
		}(i)
	}

	<-started
	close(release)
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	require.Equal(t, "ent-1", results[0])
	require.Equal(t, "ent-1", results[1])
	require.EqualValues(t, 1, sends.Load())
}

func TestRunExclusiveReplaysPersistedResult(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	req := ExecutionRequest{
		CommandID: uuid.New(), Operation: "merchant_entitlement.record",
		Intent: map[string]string{"source_id": "contract-1"}, Policy: ReplayExactIdempotent, Now: time.Unix(100, 0).UTC(),
	}
	first, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (map[string]string, error) {
		return map[string]string{"id": "ent-1"}, nil
	})
	require.NoError(t, err)

	second, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (map[string]string, error) {
		t.Fatal("persisted result must not resend")
		return nil, nil
	})
	require.NoError(t, err)
	require.Equal(t, first, second)
}

func TestRunExclusiveRejectsChangedFingerprint(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	id := uuid.New()
	_, err := RunExclusive(context.Background(), memoryPool{store: store}, store, ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record",
		Intent: map[string]string{"destination": "a"}, Policy: ReplayExactIdempotent, Now: time.Unix(100, 0).UTC(),
	}, func(context.Context) (string, error) { return "ent-1", nil })
	require.NoError(t, err)

	_, err = RunExclusive(context.Background(), memoryPool{store: store}, store, ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record",
		Intent: map[string]string{"destination": "b"}, Policy: ReplayExactIdempotent, Now: time.Unix(100, 0).UTC(),
	}, func(context.Context) (string, error) { return "ent-2", nil })
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)
}

func TestRunExclusiveSettlementTimeoutStaysUnresolved(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	var sends atomic.Int32
	req := ExecutionRequest{
		CommandID: uuid.New(), Operation: "point_settlement.request",
		Intent: map[string]string{"request_id": "r1"}, Policy: NeverReplayAmbiguous, Now: time.Unix(100, 0).UTC(),
	}
	_, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		sends.Add(1)
		return "", context.DeadlineExceeded
	})
	require.ErrorIs(t, err, context.DeadlineExceeded)

	_, err = RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		sends.Add(1)
		return "accepted", nil
	})
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
	require.EqualValues(t, 1, sends.Load())
}

func TestRunExclusiveExactRetryAfterTimeout(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	var sends atomic.Int32
	req := ExecutionRequest{
		CommandID: uuid.New(), Operation: "merchant_entitlement.record",
		Intent: map[string]string{"source_id": "contract-1"}, Policy: ReplayExactIdempotent, Now: time.Unix(100, 0).UTC(),
	}
	_, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		sends.Add(1)
		return "", context.DeadlineExceeded
	})
	require.ErrorIs(t, err, context.DeadlineExceeded)

	got, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		sends.Add(1)
		return "ent-1", nil
	})
	require.NoError(t, err)
	require.Equal(t, "ent-1", got)
	require.EqualValues(t, 2, sends.Load())
}

func TestRunExclusiveLeaseExpiryAllowsExactReplay(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	id := uuid.New()
	now := time.Unix(100, 0).UTC()
	req := ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record",
		Intent: map[string]string{"source_id": "contract-1"}, Policy: ReplayExactIdempotent,
		Now: now, Lease: time.Second,
	}
	fingerprint, err := Fingerprint(req.Intent)
	require.NoError(t, err)
	_, err = store.Ensure(context.Background(), memoryTx{}, repo.FinancialCommandExecution{
		CommandID: id, Operation: req.Operation, Fingerprint: fingerprint,
		ImmutableInput: []byte(`{"source_id":"contract-1"}`), CreatedAt: now,
	})
	require.NoError(t, err)
	claimed, owned, err := store.Claim(context.Background(), memoryTx{}, id, uuid.New(), now, time.Second)
	require.NoError(t, err)
	require.True(t, owned)
	require.NoError(t, store.MarkDispatching(context.Background(), memoryTx{}, id, claimed.Generation, *claimed.LeaseToken, now))

	req.Now = now.Add(2 * time.Second)
	got, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		return "ent-1", nil
	})
	require.NoError(t, err)
	require.Equal(t, "ent-1", got)
}

func TestRunExclusiveStaleWorkerCannotReleaseNewLease(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	id := uuid.New()
	now := time.Unix(100, 0).UTC()
	fingerprint, err := Fingerprint(map[string]string{"source_id": "contract-1"})
	require.NoError(t, err)
	_, err = store.Ensure(context.Background(), memoryTx{}, repo.FinancialCommandExecution{
		CommandID: id, Operation: "merchant_entitlement.record", Fingerprint: fingerprint,
		ImmutableInput: []byte(`{"source_id":"contract-1"}`), CreatedAt: now,
	})
	require.NoError(t, err)
	workerA, owned, err := store.Claim(context.Background(), memoryTx{}, id, uuid.New(), now, time.Second)
	require.NoError(t, err)
	require.True(t, owned)
	require.NoError(t, store.MarkDispatching(context.Background(), memoryTx{}, id, workerA.Generation, *workerA.LeaseToken, now))

	later := now.Add(2 * time.Second)
	workerB, owned, err := store.Claim(context.Background(), memoryTx{}, id, uuid.New(), later, time.Second)
	require.NoError(t, err)
	require.True(t, owned)
	require.NoError(t, store.MarkDispatching(context.Background(), memoryTx{}, id, workerB.Generation, *workerB.LeaseToken, later))

	err = store.ReleaseLease(context.Background(), memoryTx{}, id, workerA.Generation, *workerA.LeaseToken, later)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	token := *workerA.LeaseToken
	err = store.MarkUnresolved(context.Background(), memoryTx{}, id, workerA.Generation, &token, later)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	stored, err := store.Lock(context.Background(), memoryTx{}, id)
	require.NoError(t, err)
	require.Equal(t, workerB.Generation, stored.Generation)
	require.Equal(t, *workerB.LeaseToken, *stored.LeaseToken)
	require.Equal(t, repo.FinancialCommandDispatching, stored.Status)
}

func TestRunExclusiveStaleWorkerCannotOverwrite(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	id := uuid.New()
	now := time.Unix(100, 0).UTC()
	fingerprint, err := Fingerprint(map[string]string{"source_id": "contract-1"})
	require.NoError(t, err)
	_, err = store.Ensure(context.Background(), memoryTx{}, repo.FinancialCommandExecution{
		CommandID: id, Operation: "merchant_entitlement.record", Fingerprint: fingerprint,
		ImmutableInput: []byte(`{"source_id":"contract-1"}`), CreatedAt: now,
	})
	require.NoError(t, err)
	require.NoError(t, store.MarkSucceeded(context.Background(), memoryTx{}, id, []byte(`{"id":"ent-1"}`), now))

	err = store.MarkSucceeded(context.Background(), memoryTx{}, id, []byte(`{"id":"ent-2"}`), now)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
}

func TestRunExclusiveLateSuccessAfterUnresolvedIsPreserved(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	id := uuid.New()
	now := time.Unix(100, 0).UTC()
	req := ExecutionRequest{
		CommandID: id, Operation: "point_settlement.request",
		Intent: map[string]string{"request_id": "r1"}, Policy: NeverReplayAmbiguous, Now: now,
	}
	_, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (map[string]string, error) {
		return nil, context.DeadlineExceeded
	})
	require.ErrorIs(t, err, context.DeadlineExceeded)

	require.NoError(t, store.MarkSucceeded(context.Background(), memoryTx{}, id, []byte(`{"id":"accepted"}`), now.Add(time.Second)))
	got, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (map[string]string, error) {
		t.Fatal("late authoritative success must replay without resending")
		return nil, nil
	})
	require.NoError(t, err)
	require.Equal(t, "accepted", got["id"])
}

func TestRunExclusiveExpiredDispatchingPersistsUnresolved(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	id := uuid.New()
	now := time.Unix(100, 0).UTC()
	req := ExecutionRequest{
		CommandID: id, Operation: "point_settlement.request",
		Intent: map[string]string{"request_id": "r1"}, Policy: NeverReplayAmbiguous,
		Now: now, Lease: time.Second,
	}
	fingerprint, err := Fingerprint(req.Intent)
	require.NoError(t, err)
	_, err = store.Ensure(context.Background(), memoryTx{}, repo.FinancialCommandExecution{
		CommandID: id, Operation: req.Operation, Fingerprint: fingerprint,
		ImmutableInput: []byte(`{"request_id":"r1"}`), CreatedAt: now,
	})
	require.NoError(t, err)
	claimed, owned, err := store.Claim(context.Background(), memoryTx{}, id, uuid.New(), now, time.Second)
	require.NoError(t, err)
	require.True(t, owned)
	require.NoError(t, store.MarkDispatching(context.Background(), memoryTx{}, id, claimed.Generation, *claimed.LeaseToken, now))

	req.Now = now.Add(2 * time.Second)
	_, err = RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		t.Fatal("expired ambiguous dispatch must not resend")
		return "", nil
	})
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)

	stored, err := store.Lock(context.Background(), memoryTx{}, id)
	require.NoError(t, err)
	require.Equal(t, repo.FinancialCommandUnresolved, stored.Status)

	_, err = RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		t.Fatal("unresolved settlement must stay unresolved")
		return "", nil
	})
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
	stored, err = store.Lock(context.Background(), memoryTx{}, id)
	require.NoError(t, err)
	require.Equal(t, repo.FinancialCommandUnresolved, stored.Status)
}

func TestRunExclusiveDifferentCommandsDoNotSerialize(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	var started sync.WaitGroup
	started.Add(2)
	release := make(chan struct{})
	run := func(id uuid.UUID) {
		_, err := RunExclusive(context.Background(), memoryPool{store: store}, store, ExecutionRequest{
			CommandID: id, Operation: "merchant_entitlement.record",
			Intent: map[string]string{"source_id": id.String()}, Policy: ReplayExactIdempotent, Now: time.Unix(100, 0).UTC(),
		}, func(context.Context) (string, error) {
			started.Done()
			<-release
			return "ok", nil
		})
		require.NoError(t, err)
	}

	go run(uuid.New())
	go run(uuid.New())
	started.Wait()
	close(release)
}

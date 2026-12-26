package commandreceipt

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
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
		Intent: map[string]any{"source_id": "contract-1"}, Policy: ReplayExactIdempotent, Clock: adapterclock.NewFixed(time.Unix(100, 0).UTC(), time.UTC),
	}

	done := make(chan error, 1)
	go func() {
		got, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
			sends.Add(1)
			close(started)
			<-release
			return "11fab439-fc79-5ec2-b55f-2fd36f7030b8", nil
		})
		if err == nil && got != "11fab439-fc79-5ec2-b55f-2fd36f7030b8" {
			t.Error("incorrect result")
		}
		done <- err
	}()
	<-started
	_, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		t.Error("active lease must not resend")
		return "", nil
	})
	require.ErrorIs(t, err, ErrExecutionInProgress)
	close(release)
	require.NoError(t, <-done)
	require.EqualValues(t, 1, sends.Load())
}

func TestRunExclusiveReplaysPersistedResult(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	req := ExecutionRequest{
		CommandID: uuid.New(), Operation: "merchant_entitlement.record",
		Intent: map[string]string{"source_id": "contract-1"}, Policy: ReplayExactIdempotent, Clock: adapterclock.NewFixed(time.Unix(100, 0).UTC(), time.UTC),
	}
	first, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (map[string]string, error) {
		return map[string]string{"id": "11fab439-fc79-5ec2-b55f-2fd36f7030b8"}, nil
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
		Intent: map[string]string{"destination": "a"}, Policy: ReplayExactIdempotent, Clock: adapterclock.NewFixed(time.Unix(100, 0).UTC(), time.UTC),
	}, func(context.Context) (string, error) { return "11fab439-fc79-5ec2-b55f-2fd36f7030b8", nil })
	require.NoError(t, err)

	_, err = RunExclusive(context.Background(), memoryPool{store: store}, store, ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record",
		Intent: map[string]string{"destination": "b"}, Policy: ReplayExactIdempotent, Clock: adapterclock.NewFixed(time.Unix(100, 0).UTC(), time.UTC),
	}, func(context.Context) (string, error) { return "2ed6911e-ce0e-5b19-a9c8-4798961ae506", nil })
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)
}

func TestRunExclusiveSettlementTimeoutStaysUnresolved(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	var sends atomic.Int32
	req := ExecutionRequest{
		CommandID: uuid.New(), Operation: "point_settlement.request",
		Intent: map[string]string{"request_id": "r1"}, Policy: NeverReplayAmbiguous, Clock: adapterclock.NewFixed(time.Unix(100, 0).UTC(), time.UTC),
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
		Intent: map[string]string{"source_id": "contract-1"}, Policy: ReplayExactIdempotent, Clock: adapterclock.NewFixed(time.Unix(100, 0).UTC(), time.UTC),
	}
	_, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		sends.Add(1)
		return "", context.DeadlineExceeded
	})
	require.ErrorIs(t, err, context.DeadlineExceeded)

	got, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		sends.Add(1)
		return "11fab439-fc79-5ec2-b55f-2fd36f7030b8", nil
	})
	require.NoError(t, err)
	require.Equal(t, "11fab439-fc79-5ec2-b55f-2fd36f7030b8", got)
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
		Clock: adapterclock.NewFixed(now, time.UTC), Lease: time.Second,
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

	req.Clock = adapterclock.NewFixed(now.Add(2*time.Second), time.UTC)
	got, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		return "11fab439-fc79-5ec2-b55f-2fd36f7030b8", nil
	})
	require.NoError(t, err)
	require.Equal(t, "11fab439-fc79-5ec2-b55f-2fd36f7030b8", got)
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
	token := uuid.New()
	row, owned, err := store.Claim(context.Background(), memoryTx{}, id, token, now, time.Second)
	require.NoError(t, err)
	require.True(t, owned)
	require.NoError(t, store.MarkDispatching(context.Background(), memoryTx{}, id, row.Generation, token, now))
	observation := repo.FinancialCommandObservation{CommandID: id, Operation: row.Operation, Fingerprint: fingerprint, Generation: row.Generation, LeaseToken: token, Result: []byte(`{"id":"11fab439-fc79-5ec2-b55f-2fd36f7030b8"}`)}
	conflict, err := store.ReconcileAuthoritativeResult(context.Background(), memoryTx{}, observation, now)
	require.NoError(t, err)
	require.False(t, conflict)

	observation.Result = []byte(`{"id":"2ed6911e-ce0e-5b19-a9c8-4798961ae506"}`)
	conflict, err = store.ReconcileAuthoritativeResult(context.Background(), memoryTx{}, observation, now)
	require.NoError(t, err)
	require.True(t, conflict)
	stored, err := store.Lock(context.Background(), memoryTx{}, id)
	require.NoError(t, err)
	require.NotEmpty(t, stored.ConflictEvidence)
	require.JSONEq(t, `{"id":"11fab439-fc79-5ec2-b55f-2fd36f7030b8"}`, string(stored.Result))
}

func TestRunExclusiveLateSuccessAfterUnresolvedIsPreserved(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	id := uuid.New()
	now := time.Unix(100, 0).UTC()
	req := ExecutionRequest{
		CommandID: id, Operation: "point_settlement.request",
		Intent: map[string]string{"request_id": "r1"}, Policy: NeverReplayAmbiguous, Clock: adapterclock.NewFixed(now, time.UTC),
	}
	_, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (map[string]string, error) {
		return nil, context.DeadlineExceeded
	})
	require.ErrorIs(t, err, context.DeadlineExceeded)

	row, err := store.Lock(context.Background(), memoryTx{}, id)
	require.NoError(t, err)
	var tokens map[string]uuid.UUID
	require.NoError(t, json.Unmarshal(row.DispatchTokens, &tokens))
	conflict, err := store.ReconcileAuthoritativeResult(context.Background(), memoryTx{}, repo.FinancialCommandObservation{
		CommandID: id, Operation: row.Operation, Fingerprint: row.Fingerprint, Generation: row.Generation,
		LeaseToken: tokens["1"], Result: []byte(`{"id":"accepted"}`),
	}, now.Add(time.Second))
	require.NoError(t, err)
	require.False(t, conflict)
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
		Clock: adapterclock.NewFixed(now, time.UTC), Lease: time.Second,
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

	req.Clock = adapterclock.NewFixed(now.Add(2*time.Second), time.UTC)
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
			Intent: map[string]string{"source_id": id.String()}, Policy: ReplayExactIdempotent, Clock: adapterclock.NewFixed(time.Unix(100, 0).UTC(), time.UTC),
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

type manualClock struct {
	mu  sync.Mutex
	now time.Time
}

func newManualClock(now time.Time) *manualClock {
	return &manualClock{now: now.UTC()}
}

func (c *manualClock) fixed() adapterclock.Fixed {
	c.mu.Lock()
	defer c.mu.Unlock()
	return adapterclock.NewFixed(c.now, time.UTC)
}

func (c *manualClock) Now() time.Time { return c.fixed().Now() }

func (c *manualClock) Today() time.Time { return c.fixed().Today() }

func (c *manualClock) BusinessLocation() *time.Location { return c.fixed().BusinessLocation() }

func (c *manualClock) Add(t time.Time, d time.Duration) time.Time { return c.fixed().Add(t, d) }

func (c *manualClock) AddDate(t time.Time, years, months, days int) time.Time {
	return c.fixed().AddDate(t, years, months, days)
}

func (c *manualClock) StartOfDay(t time.Time) time.Time { return c.fixed().StartOfDay(t) }

func (c *manualClock) EndOfDay(t time.Time) time.Time { return c.fixed().EndOfDay(t) }

func (c *manualClock) IsToday(t time.Time) bool { return c.fixed().IsToday(t) }

func (c *manualClock) DaysBetween(a, b time.Time) int { return c.fixed().DaysBetween(a, b) }

func (c *manualClock) IsAfter(a, b time.Time) bool { return c.fixed().IsAfter(a, b) }

func (c *manualClock) IsBefore(a, b time.Time) bool { return c.fixed().IsBefore(a, b) }

func (c *manualClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

var _ clock.Clock = (*manualClock)(nil)

func TestRunExclusiveRetryClaimsAfterClockAdvance(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	id := uuid.New()
	now := time.Unix(100, 0).UTC()
	clk := newManualClock(now)
	req := ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record",
		Intent: map[string]string{"source_id": "contract-1"}, Policy: ReplayExactIdempotent,
		Clock: clk, Lease: 2 * time.Second,
	}
	fingerprint, err := Fingerprint(req.Intent)
	require.NoError(t, err)
	_, err = store.Ensure(context.Background(), memoryTx{}, repo.FinancialCommandExecution{
		CommandID: id, Operation: req.Operation, Fingerprint: fingerprint,
		ImmutableInput: []byte(`{"source_id":"contract-1"}`), CreatedAt: now,
	})
	require.NoError(t, err)
	claimed, owned, err := store.Claim(context.Background(), memoryTx{}, id, uuid.New(), now, 2*time.Second)
	require.NoError(t, err)
	require.True(t, owned)
	require.NoError(t, store.MarkDispatching(context.Background(), memoryTx{}, id, claimed.Generation, *claimed.LeaseToken, now))

	var sends atomic.Int32
	send := func(context.Context) (string, error) {
		sends.Add(1)
		return "11fab439-fc79-5ec2-b55f-2fd36f7030b8", nil
	}
	_, err = RunExclusive(context.Background(), memoryPool{store: store}, store, req, send)
	require.ErrorIs(t, err, ErrExecutionInProgress)
	require.EqualValues(t, 0, sends.Load())
	clk.Advance(3 * time.Second)
	got, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, send)
	require.NoError(t, err)
	require.Equal(t, "11fab439-fc79-5ec2-b55f-2fd36f7030b8", got)
	require.EqualValues(t, 1, sends.Load())

	stored, err := store.Lock(context.Background(), memoryTx{}, id)
	require.NoError(t, err)
	require.True(t, stored.CreatedAt.Equal(now))
}

func TestRunExclusiveActiveLeaseIsNotStolen(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	id := uuid.New()
	now := time.Unix(100, 0).UTC()
	clk := adapterclock.NewFixed(now, time.UTC)
	req := ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record",
		Intent: map[string]string{"source_id": "contract-1"}, Policy: ReplayExactIdempotent,
		Clock: clk, Lease: 300 * time.Millisecond,
	}
	fingerprint, err := Fingerprint(req.Intent)
	require.NoError(t, err)
	_, err = store.Ensure(context.Background(), memoryTx{}, repo.FinancialCommandExecution{
		CommandID: id, Operation: req.Operation, Fingerprint: fingerprint,
		ImmutableInput: []byte(`{"source_id":"contract-1"}`), CreatedAt: now,
	})
	require.NoError(t, err)
	claimed, owned, err := store.Claim(context.Background(), memoryTx{}, id, uuid.New(), now, 30*time.Second)
	require.NoError(t, err)
	require.True(t, owned)
	require.NoError(t, store.MarkDispatching(context.Background(), memoryTx{}, id, claimed.Generation, *claimed.LeaseToken, now))

	_, err = RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		t.Fatal("active lease must not be stolen")
		return "", nil
	})
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "%v", err)
	stored, err := store.Lock(context.Background(), memoryTx{}, id)
	require.NoError(t, err)
	require.Equal(t, claimed.Generation, stored.Generation)
	require.Equal(t, *claimed.LeaseToken, *stored.LeaseToken)
}

func TestRunExclusiveCompletionUsesFreshClock(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	now := time.Unix(100, 0).UTC()
	clk := newManualClock(now)
	req := ExecutionRequest{
		CommandID: uuid.New(), Operation: "merchant_entitlement.record",
		Intent: map[string]string{"source_id": "contract-1"}, Policy: ReplayExactIdempotent,
		Clock: clk, Lease: time.Second,
	}
	_, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		clk.Advance(5 * time.Second)
		return "11fab439-fc79-5ec2-b55f-2fd36f7030b8", nil
	})
	require.NoError(t, err)

	stored, err := store.Lock(context.Background(), memoryTx{}, req.CommandID)
	require.NoError(t, err)
	require.True(t, stored.CreatedAt.Equal(now))
	require.True(t, stored.UpdatedAt.Equal(now.Add(5*time.Second)))
}

func TestRunExclusiveCanceledCallerDoesNotClaim(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	id := uuid.New()
	now := time.Unix(100, 0).UTC()
	req := ExecutionRequest{
		CommandID: id, Operation: "merchant_entitlement.record",
		Intent: map[string]string{"source_id": "contract-1"}, Policy: ReplayExactIdempotent,
		Clock: adapterclock.NewFixed(now, time.UTC), Lease: 300 * time.Millisecond,
	}
	fingerprint, err := Fingerprint(req.Intent)
	require.NoError(t, err)
	_, err = store.Ensure(context.Background(), memoryTx{}, repo.FinancialCommandExecution{
		CommandID: id, Operation: req.Operation, Fingerprint: fingerprint,
		ImmutableInput: []byte(`{"source_id":"contract-1"}`), CreatedAt: now,
	})
	require.NoError(t, err)
	claimed, owned, err := store.Claim(context.Background(), memoryTx{}, id, uuid.New(), now, 30*time.Second)
	require.NoError(t, err)
	require.True(t, owned)
	require.NoError(t, store.MarkDispatching(context.Background(), memoryTx{}, id, claimed.Generation, *claimed.LeaseToken, now))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = RunExclusive(ctx, memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		t.Error("canceled caller must not send")
		return "", nil
	})
	require.ErrorIs(t, err, context.Canceled)
}

func TestRunExclusiveRetryMarksExpiredAmbiguousUnresolved(t *testing.T) {
	t.Parallel()

	store := NewMemoryExecutions()
	id := uuid.New()
	now := time.Unix(100, 0).UTC()
	clk := newManualClock(now)
	req := ExecutionRequest{
		CommandID: id, Operation: "point_settlement.request",
		Intent: map[string]string{"request_id": "r1"}, Policy: NeverReplayAmbiguous,
		Clock: clk, Lease: 2 * time.Second,
	}
	fingerprint, err := Fingerprint(req.Intent)
	require.NoError(t, err)
	_, err = store.Ensure(context.Background(), memoryTx{}, repo.FinancialCommandExecution{
		CommandID: id, Operation: req.Operation, Fingerprint: fingerprint,
		ImmutableInput: []byte(`{"request_id":"r1"}`), CreatedAt: now,
	})
	require.NoError(t, err)
	claimed, owned, err := store.Claim(context.Background(), memoryTx{}, id, uuid.New(), now, 2*time.Second)
	require.NoError(t, err)
	require.True(t, owned)
	require.NoError(t, store.MarkDispatching(context.Background(), memoryTx{}, id, claimed.Generation, *claimed.LeaseToken, now))

	send := func(context.Context) (string, error) {
		t.Error("ambiguous dispatch must not resend")
		return "", nil
	}
	_, err = RunExclusive(context.Background(), memoryPool{store: store}, store, req, send)
	require.ErrorIs(t, err, ErrExecutionInProgress)
	clk.Advance(3 * time.Second)
	_, err = RunExclusive(context.Background(), memoryPool{store: store}, store, req, send)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable))
	stored, err := store.Lock(context.Background(), memoryTx{}, id)
	require.NoError(t, err)
	require.Equal(t, repo.FinancialCommandUnresolved, stored.Status)
	require.True(t, stored.CreatedAt.Equal(now))
}

func TestRunExclusiveRejectsDifferentOperationAfterSuccess(t *testing.T) {
	t.Parallel()
	store := NewMemoryExecutions()
	req := ExecutionRequest{CommandID: uuid.New(), Operation: "operation-a", Intent: map[string]string{"source": "contract-1"}, Clock: adapterclock.NewFixed(time.Unix(100, 0).UTC(), time.UTC)}
	_, err := RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) { return "first", nil })
	require.NoError(t, err)
	req.Operation = "operation-b"
	_, err = RunExclusive(context.Background(), memoryPool{store: store}, store, req, func(context.Context) (string, error) {
		t.Fatal("different operation must not execute")
		return "", nil
	})
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)
}

func TestExecutionResultsEqualPreservesFinancialEvidence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, left, right string
		equal             bool
	}{
		{"large integer equal", `{"minor":9007199254740992}`, `{"minor":9007199254740992}`, true},
		{"large integer different", `{"minor":9007199254740992}`, `{"minor":9007199254740993}`, false},
		{"key order", `{"id":"E1","minor":9007199254740992}`, `{"minor": 9007199254740992, "id":"E1"}`, true},
		{"different evidence", `{"id":"E1"}`, `{"id":"E2"}`, false},
		{"missing evidence", `{"id":"E1"}`, `{"id":"E1","at":"T1"}`, false},
		{"array order", `[1,2]`, `[2,1]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.equal, executionResultsEqual([]byte(tc.left), []byte(tc.right)))
		})
	}
}

type countingExecutions struct {
	*MemoryExecutions
	ensures atomic.Int32
	claims  atomic.Int32
	locks   atomic.Int32
}

func (s *countingExecutions) Ensure(ctx context.Context, tx repo.Tx, row repo.FinancialCommandExecution) (repo.FinancialCommandExecution, error) {
	s.ensures.Add(1)
	return s.MemoryExecutions.Ensure(ctx, tx, row)
}

func (s *countingExecutions) Lock(ctx context.Context, tx repo.Tx, id uuid.UUID) (repo.FinancialCommandExecution, error) {
	s.locks.Add(1)
	return s.MemoryExecutions.Lock(ctx, tx, id)
}

func (s *countingExecutions) Claim(ctx context.Context, tx repo.Tx, id uuid.UUID, token uuid.UUID, now time.Time, lease time.Duration) (repo.FinancialCommandExecution, bool, error) {
	s.claims.Add(1)
	return s.MemoryExecutions.Claim(ctx, tx, id, token, now, lease)
}

func TestRunExclusiveActiveLeaseHasBoundedStoreCalls(t *testing.T) {
	for _, lease := range []time.Duration{30 * time.Second, 5 * time.Minute} {
		t.Run(lease.String(), func(t *testing.T) {
			memory := NewMemoryExecutions()
			store := &countingExecutions{MemoryExecutions: memory}
			now := time.Unix(100, 0).UTC()
			req := ExecutionRequest{CommandID: uuid.New(), Operation: "merchant_entitlement.record", Intent: map[string]string{"source": "contract"}, Clock: adapterclock.NewFixed(now, time.UTC), Lease: lease}
			fingerprint, err := Fingerprint(req.Intent)
			require.NoError(t, err)
			_, err = memory.Ensure(t.Context(), memoryTx{}, repo.FinancialCommandExecution{CommandID: req.CommandID, Operation: req.Operation, Fingerprint: fingerprint, CreatedAt: now})
			require.NoError(t, err)
			_, owned, err := memory.Claim(t.Context(), memoryTx{}, req.CommandID, uuid.New(), now, lease)
			require.NoError(t, err)
			require.True(t, owned)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			_, err = RunExclusive(ctx, memoryPool{store: memory}, store, req, func(context.Context) (string, error) {
				t.Fatal("active lease must not send")
				return "", nil
			})
			require.ErrorIs(t, err, ErrExecutionInProgress)
			require.EqualValues(t, 1, store.ensures.Load())
			require.Zero(t, store.claims.Load())
			require.Zero(t, store.locks.Load())
		})
	}
}

func TestRunExclusiveConflictingEvidenceCannotBeReplayed(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := NewMemoryExecutions()
	clock := adapterclock.NewFixed(time.Unix(1000, 0), time.UTC)
	req := ExecutionRequest{CommandID: uuid.New(), Operation: "merchant_entitlement.record", Intent: map[string]string{"source_id": "contract"}, Clock: clock}
	pool := memoryPool{store: store}
	partial := errors.New("recognition missing")
	evidence := func(result map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range result {
			out[k] = v
		}
		return out
	}
	_, err := RunExclusiveWithEvidence(ctx, pool, store, req, func(context.Context) (map[string]string, error) {
		return map[string]string{"id": "22ff28fd-d189-5a3b-89c7-2f3d471b37e3"}, partial
	}, evidence)
	require.ErrorIs(t, err, partial)
	_, err = RunExclusiveWithEvidence(ctx, pool, store, req, func(context.Context) (map[string]string, error) {
		return map[string]string{"id": "e6660b19-3d88-500f-bd4e-e958ea0aad79", "recognized_at": "t1"}, nil
	}, evidence)
	require.ErrorIs(t, err, ErrFinancialEvidenceConflict)
	_, err = RunExclusiveWithEvidence(ctx, pool, store, req, func(context.Context) (map[string]string, error) {
		t.Error("conflicting command must not be sent again")
		return map[string]string{"id": "22ff28fd-d189-5a3b-89c7-2f3d471b37e3", "recognized_at": "t1"}, nil
	}, evidence)
	require.ErrorIs(t, err, ErrFinancialEvidenceConflict)
	row, err := store.Lock(ctx, memoryTx{}, req.CommandID)
	require.NoError(t, err)
	require.Empty(t, row.Result)
	require.True(t, row.HasFinancialConflict())
	require.Contains(t, string(row.ConflictEvidence), "detected_at")
	require.Contains(t, string(row.ConflictEvidence), "different_financial_evidence")
}

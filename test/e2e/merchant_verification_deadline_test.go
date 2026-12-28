//go:build e2e

package e2e_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	coreclock "github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/event/checkoutlifecycle"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

// Only the injected business clock is controllable. Before activation the
// existing harness clock supplies the normal fixture and checkout timeline.
type verificationDeadlineClock struct {
	coreclock.Clock
	override atomic.Pointer[time.Time]
}

func (c *verificationDeadlineClock) Now() time.Time {
	if at := c.override.Load(); at != nil {
		return *at
	}

	return c.Clock.Now()
}

func (c *verificationDeadlineClock) set(at time.Time) {
	c.override.Store(&at)
}

func newVerificationDeadlineFixture(t *testing.T, pool repo.Pool) (*confirmSagaHarness, *verificationDeadlineClock, model.CheckoutSession, checkoutsessionuc.VerifyByMerchantInput) {
	t.Helper()
	resetDatabase(t)
	external := newExternalCustomer(t)
	clock := &verificationDeadlineClock{}
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{
		externalCustomerID: external,
		pool:               pool,
		checkoutClock: func(base coreclock.Clock) coreclock.Clock {
			clock.Clock = base
			return clock
		},
	})
	seed := seedMerchantFundingCheckout(t, h, external)
	_, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	require.NoError(t, err)
	session := h.querySession(seed.Session.ID)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, session.Status)
	require.NotNil(t, session.VerificationDeadlineAt)
	require.NotNil(t, session.MerchantTerminalID)
	input := checkoutsessionuc.VerifyByMerchantInput{
		CheckoutSessionToken: session.PublicToken,
		ExternalMerchantID:   seed.ExternalMerchantID,
		MerchantOutletID:     session.MerchantOutletID,
		MerchantOrderID:      session.MerchantOrderID,
		TerminalID:           *session.MerchantTerminalID,
	}

	return h, clock, session, input
}

func TestE2E_MerchantVerificationDeadlineAfterRowLock(t *testing.T) {
	h, clock, session, input := newVerificationDeadlineFixture(t, nil)
	deadline := *session.VerificationDeadlineAt

	ctx, cancel := context.WithTimeout(h.ctx, 30*time.Second)
	defer cancel()
	controller, err := testDB.Acquire(ctx)
	require.NoError(t, err)
	defer controller.Release()
	tx, err := controller.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(context.Background())
	var pid int32
	require.NoError(t, tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid))
	var locked model.CheckoutSessionID
	require.NoError(t, tx.QueryRow(ctx, "SELECT id FROM bnpl.checkout_sessions WHERE id=$1 FOR UPDATE", session.ID).Scan(&locked))
	require.Equal(t, session.ID, locked)

	clock.set(deadline.Add(-time.Second))
	done := make(chan struct{})
	var resultErr error
	go func() {
		defer close(done)
		_, resultErr = h.CheckoutSession.VerifyByMerchant(ctx, input)
	}()
	// Discover an actual blocked backend, never assume a sleep proves waiting.
	require.NotZero(t, waitOTPResultBlockedBackend(t, pid, done))
	clock.set(deadline.Add(10 * time.Second))
	require.NoError(t, tx.Commit(ctx))
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("Verify did not finish")
	}
	stored := h.querySession(session.ID)
	t.Logf("deadline=%s current=%s status=%s verified_at=%v err=%v", deadline, clock.Now(), stored.Status, stored.MerchantVerifiedAt, resultErr)
	var public *cerr.Error
	require.ErrorAs(t, resultErr, &public)
	require.Equal(t, cerr.CodeConflict, public.Code)
	require.Equal(t, cerr.MessageKey("error.checkout_verification_deadline_passed"), public.MessageKey)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, stored.Status)
	require.Nil(t, stored.MerchantVerifiedAt)
	require.Zero(t, h.countOutboxEvents(checkoutlifecycle.EventTypeCompleted, session.PublicToken.String()))
}

func TestE2E_MerchantVerificationDeadlineMatrix(t *testing.T) {
	for _, offset := range []time.Duration{-time.Second, 0, time.Second} {
		t.Run(offset.String(), func(t *testing.T) {
			h, clock, session, input := newVerificationDeadlineFixture(t, nil)
			at := session.VerificationDeadlineAt.Add(offset)
			clock.set(at)
			result, err := h.CheckoutSession.VerifyByMerchant(h.ctx, input)
			stored := h.querySession(session.ID)
			if offset >= 0 {
				var public *cerr.Error
				require.ErrorAs(t, err, &public)
				require.Equal(t, cerr.MessageKey("error.checkout_verification_deadline_passed"), public.MessageKey)
				require.Equal(t, model.VerifyPendingCheckoutSessionStatus, stored.Status)
				require.Nil(t, stored.MerchantVerifiedAt)
				require.Zero(t, h.countOutboxEvents(checkoutlifecycle.EventTypeCompleted, session.PublicToken.String()))
				return
			}

			require.NoError(t, err)
			require.Equal(t, model.CompletedCheckoutSessionStatus, stored.Status)
			require.NotNil(t, stored.MerchantVerifiedAt)
			require.True(t, at.Equal(*stored.MerchantVerifiedAt))
			require.True(t, at.Equal(result.VerifiedAt))
			clock.set(session.VerificationDeadlineAt.Add(time.Minute))
			replay, err := h.CheckoutSession.VerifyByMerchant(h.ctx, input)
			require.NoError(t, err)
			require.Equal(t, result, replay)
			require.Equal(t, 1, h.countOutboxEvents(checkoutlifecycle.EventTypeCompleted, session.PublicToken.String()))
			require.Equal(t, stored.MerchantVerifiedAt, h.querySession(session.ID).MerchantVerifiedAt)
		})
	}
}

type verificationConnectionObserver struct {
	repo.Pool
	entered chan struct{}
	armed   atomic.Bool
}

func (p *verificationConnectionObserver) Conn(ctx context.Context, handler repo.ConnHandler) error {
	if p.armed.CompareAndSwap(true, false) {
		close(p.entered)
	}

	return p.Pool.Conn(ctx, handler)
}

func TestE2E_MerchantVerificationDeadlineAfterConnectionWait(t *testing.T) {
	cfg := testDB.Config()
	cfg.MaxConns = 1
	cfg.MinConns = 0
	limited, err := pgxpool.NewWithConfig(context.Background(), cfg)
	require.NoError(t, err)
	defer limited.Close()
	observer := &verificationConnectionObserver{Pool: &postgres.Pool{Pool: limited}, entered: make(chan struct{})}
	h, clock, session, input := newVerificationDeadlineFixture(t, observer)
	ctx, cancel := context.WithTimeout(h.ctx, 30*time.Second)
	defer cancel()
	held, err := limited.Acquire(ctx)
	require.NoError(t, err)
	defer func() {
		if held != nil {
			held.Release()
		}
	}()
	require.EqualValues(t, 1, limited.Stat().AcquiredConns())

	deadline := *session.VerificationDeadlineAt
	clock.set(deadline.Add(-time.Second))
	observer.armed.Store(true)
	done := make(chan error, 1)
	go func() {
		_, err := h.CheckoutSession.VerifyByMerchant(ctx, input)
		done <- err
	}()
	select {
	case <-observer.entered:
	case <-ctx.Done():
		t.Fatal("Verify never asked for a connection")
	}
	clock.set(deadline.Add(time.Second))
	held.Release()
	held = nil
	select {
	case err := <-done:
		var public *cerr.Error
		require.ErrorAs(t, err, &public)
		require.Equal(t, cerr.MessageKey("error.checkout_verification_deadline_passed"), public.MessageKey)
	case <-ctx.Done():
		t.Fatal("Verify did not finish")
	}
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, h.querySession(session.ID).Status)
	require.Zero(t, h.countOutboxEvents(checkoutlifecycle.EventTypeCompleted, session.PublicToken.String()))
}

func TestE2E_MerchantVerificationConcurrentReplayAndExpiry(t *testing.T) {
	for _, expireFirst := range []bool{false, true} {
		name := "verify_wins"
		if expireFirst {
			name = "expiration_wins"
		}

		t.Run(name, func(t *testing.T) {
			h, clock, session, input := newVerificationDeadlineFixture(t, nil)
			deadline := *session.VerificationDeadlineAt
			const completed = "NEW.status = 'completed'"
			predicate := completed
			if expireFirst {
				predicate = "NEW.status = 'cancellation_pending'"
			}
			gate := newOTPResultSQLGate(t, "checkout_sessions", "status", predicate, 91329)
			ctx, cancel := context.WithTimeout(h.ctx, 30*time.Second)
			defer cancel()
			type verifyResult struct {
				output checkoutsessionuc.VerifyByMerchantOutput
				err    error
			}
			verify := func(result chan<- verifyResult) {
				out, err := h.CheckoutSession.VerifyByMerchant(ctx, input)
				result <- verifyResult{out, err}
			}
			first := make(chan verifyResult, 1)
			second := make(chan verifyResult, 1)
			expired := make(chan error, 1)

			if expireFirst {
				clock.set(deadline.Add(time.Second))
				go func() {
					_, err := h.CheckoutSession.ExpirePendingMerchantVerifications(ctx)
					expired <- err
				}()
			} else {
				clock.set(deadline.Add(-time.Second))
				go verify(first)
			}
			writerPID := gate.waiterPID()
			require.NotZero(t, writerPID)
			clock.set(deadline.Add(2 * time.Second))
			go verify(second)
			require.NotZero(t, waitOTPResultBlockedBackend(t, writerPID, nil))
			if !expireFirst {
				sweep, err := h.CheckoutSession.ExpirePendingMerchantVerifications(ctx)
				require.NoError(t, err)
				require.Zero(t, sweep.Expired, "expiry must skip a locked, accepted Verify")
			}

			gate.release()
			got := <-second
			stored := h.querySession(session.ID)
			if expireFirst {
				require.NoError(t, <-expired)
				require.True(t, cerr.IsCode(got.err, cerr.CodeConflict), "%v", got.err)
				require.Equal(t, model.CancellationPendingCheckoutSessionStatus, stored.Status)
				require.Nil(t, stored.MerchantVerifiedAt)
				require.Equal(t, 1, h.countOutboxEvents(checkoutlifecycle.EventTypeCancellationPending, session.PublicToken.String()))
				require.Zero(t, h.countOutboxEvents(checkoutlifecycle.EventTypeCompleted, session.PublicToken.String()))
				return
			}

			accepted := <-first
			require.NoError(t, accepted.err)
			require.NoError(t, got.err)
			require.Equal(t, accepted.output, got.output)
			require.True(t, accepted.output.VerifiedAt.Equal(deadline.Add(-time.Second)))
			require.Equal(t, model.CompletedCheckoutSessionStatus, stored.Status)
			require.NotNil(t, stored.MerchantVerifiedAt)
			require.True(t, stored.MerchantVerifiedAt.Equal(accepted.output.VerifiedAt))
			require.Equal(t, 1, h.countOutboxEvents(checkoutlifecycle.EventTypeCompleted, session.PublicToken.String()))
			require.Zero(t, h.countOutboxEvents(checkoutlifecycle.EventTypeCancellationPending, session.PublicToken.String()))
		})
	}
}

func TestE2E_MerchantVerificationOwnershipGuards(t *testing.T) {
	h, clock, session, input := newVerificationDeadlineFixture(t, nil)
	clock.set(session.VerificationDeadlineAt.Add(-time.Second))
	for _, tc := range []struct {
		name   string
		mutate func(*checkoutsessionuc.VerifyByMerchantInput)
		code   cerr.Code
	}{
		{"wrong_merchant", func(in *checkoutsessionuc.VerifyByMerchantInput) {
			in.ExternalMerchantID = model.ExternalMerchantID(uuid.New())
		}, cerr.CodeResourceNotFound},
		{"wrong_outlet", func(in *checkoutsessionuc.VerifyByMerchantInput) {
			in.MerchantOutletID = model.MerchantOutletID(uuid.New())
		}, cerr.CodeResourceNotFound},
		{"wrong_order", func(in *checkoutsessionuc.VerifyByMerchantInput) { in.MerchantOrderID = "another-order" }, cerr.CodeConflict},
		{"missing_terminal", func(in *checkoutsessionuc.VerifyByMerchantInput) { in.TerminalID = model.MerchantTerminalID{} }, cerr.CodeInvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := input
			tc.mutate(&in)
			_, err := h.CheckoutSession.VerifyByMerchant(h.ctx, in)
			require.True(t, cerr.IsCode(err, tc.code), "%v", err)
			require.Equal(t, model.VerifyPendingCheckoutSessionStatus, h.querySession(session.ID).Status)
			require.Zero(t, h.countOutboxEvents(checkoutlifecycle.EventTypeCompleted, session.PublicToken.String()))
		})
	}
}

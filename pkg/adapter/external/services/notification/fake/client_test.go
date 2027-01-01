//go:build development

package fake

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/notification"
)

func TestSubmitConcurrentReplayDoesNotDuplicateOrRestoreMessage(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	client, err := New(adapterclock.NewFixed(now, time.UTC), Accepted)
	require.NoError(t, err)
	const callers = 24

	type result struct {
		output notification.SubmitOutput
		err    error
	}

	ctx := context.Background()
	input := submission(now)
	outcomes := make(chan result, callers)
	var wg sync.WaitGroup

	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()

			request := input
			request.CorrelationID = fmt.Sprintf("trace-%d", i)
			output, err := client.Submit(ctx, request)
			outcomes <- result{output: output, err: err}
		}()
	}

	wg.Wait()
	close(outcomes)

	var id string
	fresh := 0
	for result := range outcomes {
		require.NoError(t, result.err)
		if id == "" {
			id = result.output.RequestID
		}

		require.Equal(t, id, result.output.RequestID)
		if !result.output.Duplicate {
			fresh++
		}
	}

	require.Equal(t, 1, fresh)
	require.NotEmpty(t, id)

	input.Variables["code"] = "654321"
	_, err = client.Submit(ctx, input)
	require.True(t, cerr.IsCode(err, cerr.CodeInternalError), "%v", err)
	require.False(t, notification.IsRejected(err), "collision must not free OTP issuance")
	require.NotContains(t, err.Error(), input.Variables["code"])

	message, ok := client.TakeForRecipient(input.Recipient, input.TemplateID)
	require.True(t, ok)
	require.Equal(t, "123456", message.Variables["code"])
	message.Variables["code"] = "changed"
	replay, err := client.Submit(ctx, submission(now))
	require.NoError(t, err)
	require.Equal(t, notification.SubmitOutput{RequestID: id, Duplicate: true}, replay)
	_, ok = client.Take(id)
	require.False(t, ok)
}

func TestSubmitRejectsExpiredAndProtectsUnavailableOutcome(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	clock := adapterclock.NewFixed(now, time.UTC)
	ctx := context.Background()
	input := submission(now)

	for _, outcome := range []Outcome{"", Rejected} {
		client, err := New(clock, outcome)
		require.NoError(t, err)
		_, err = client.Submit(ctx, input)
		require.True(t, notification.IsRejected(err))
	}

	unavailable, err := New(clock, Unavailable)
	require.NoError(t, err)
	_, err = unavailable.Submit(ctx, input)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
	require.False(t, notification.IsRejected(err))

	accepted, err := New(clock, Accepted)
	require.NoError(t, err)
	input.ExpiresAt = now
	_, err = accepted.Submit(ctx, input)
	require.True(t, notification.IsRejected(err))

	input.CorrelationID = ""
	_, err = accepted.Submit(ctx, input)
	require.True(t, notification.IsRejected(err))
	_, err = New(clock, "unrecognized")
	require.Error(t, err)
	_, err = New(nil, Accepted)
	require.Error(t, err)
}

func TestTakePurgesExpiredPlaintextAndCloseDisablesClient(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	clk := &adapterclock.Fixed{Time: now, Location: time.UTC}
	client, err := New(clk, Accepted)
	require.NoError(t, err)
	ctx := context.Background()
	input := submission(now)

	original, err := client.Submit(ctx, input)
	require.NoError(t, err)
	clk.Time = input.ExpiresAt
	_, ok := client.Take(original.RequestID)
	require.False(t, ok)
	require.Empty(t, client.inbox)

	replayed, err := client.Submit(ctx, input)
	require.NoError(t, err)
	require.Equal(t, notification.SubmitOutput{RequestID: original.RequestID, Duplicate: true}, replayed)
	require.NoError(t, client.Close())
	require.NoError(t, client.Close())
	require.Empty(t, client.receipts)

	input.ExpiresAt = clk.Time.Add(time.Minute)
	_, err = client.Submit(ctx, input)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
}

func submission(now time.Time) notification.SubmitInput {
	return notification.SubmitInput{
		TemplateID:     "synthetic-otp-template",
		Recipient:      "+12025550110",
		Variables:      map[string]string{"code": "123456"},
		IdempotencyKey: "test-request",
		CorrelationID:  "test-trace",
		ExpiresAt:      now.Add(time.Minute),
	}
}

//go:build development

package fake

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/notification"
)

func TestConfiguredNotificationUsesWireRulesAndLocalReceipts(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	client, err := NewFromFile("../../../../../../configs/fakes/notification.yaml", adapterclock.NewFixed(now, time.UTC))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	ctx := context.Background()

	input := submission(now)
	out, err := client.Submit(ctx, input)
	require.NoError(t, err)
	require.NotEmpty(t, out.RequestID)
	require.NotEqual(t, "simulated-acceptance", out.RequestID)
	require.False(t, out.Duplicate)

	otp, ok := client.TakeOTP(input.Recipient, input.TemplateID)
	require.True(t, ok)
	require.Equal(t, input.Variables["code"], otp)

	replay, err := client.Submit(ctx, input)
	require.NoError(t, err)
	require.Equal(t, notification.SubmitOutput{RequestID: out.RequestID, Duplicate: true}, replay)
	_, ok = client.Take(out.RequestID)
	require.False(t, ok)

	input.IdempotencyKey = "another-request"
	second, err := client.Submit(ctx, input)
	require.NoError(t, err)
	require.NotEqual(t, out.RequestID, second.RequestID)
	require.False(t, second.Duplicate)

	input.TemplateID = "bnpl.synthetic_rejected.v1"
	input.IdempotencyKey = "rejected-request"
	_, err = client.Submit(ctx, input)
	require.Error(t, err)
	require.True(t, notification.IsRejected(err), "%v", err)
	require.NotContains(t, err.Error(), "Synthetic template rejection")
	_, ok = client.TakeOTP(input.Recipient, input.TemplateID)
	require.False(t, ok)

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = client.Submit(canceled, input)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
}

func TestConfiguredNotificationRejectsMissingDescriptorMethod(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "notification.yaml")
	config := []byte(strings.TrimSpace(`
version: 1
services:
  parstis.notification.submission.v1.NotificationSubmission:
    methods:
      Typo:
        otherwise:
          error:
            code: UNAVAILABLE
            message: synthetic
`))
	require.NoError(t, os.WriteFile(path, config, 0o600))
	_, err := NewFromFile(path, adapterclock.NewFixed(time.Now(), time.UTC))
	require.ErrorContains(t, err, "missing method")
}

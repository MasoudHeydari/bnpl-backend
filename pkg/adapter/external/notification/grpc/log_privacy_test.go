package grpc

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	notificationv1 "github.com/parstis/bnpl-backend/gen/proto/notification/submission/v1"
	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	adapterslog "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/slog"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extnotification "github.com/parstis/bnpl-backend/pkg/core/external/notification"
	corelog "github.com/parstis/bnpl-backend/pkg/core/log"
)

func TestSubmitPreservesWireValuesWithoutLoggingSensitivePayload(t *testing.T) {
	t.Parallel()

	const (
		code      = "493862"
		recipient = "+12025550132"
		key       = "synthetic-otp-idempotency"
	)

	var logs bytes.Buffer
	logger := adapterslog.New(&logs, nil, slog.LevelDebug, corelog.JSONFormat, false)
	upstream := &fakeNotificationService{
		resp: &notificationv1.SubmitNotificationResponse{
			RequestId: "synthetic-request",
			Status:    notificationv1.SubmissionStatus_SUBMISSION_STATUS_ACCEPTED,
		},
	}
	client, err := newClient(upstream, time.Second, cbnoop.New(), logger)
	require.NoError(t, err)

	input := extnotification.SubmitInput{
		TemplateID:     "synthetic-otp-template",
		Recipient:      recipient,
		IdempotencyKey: key,
		CorrelationID:  "synthetic-trace",
		ExpiresAt:      time.Unix(1_800_000_000, 0).UTC(),
		Variables:      map[string]string{"code": code},
	}
	ctx := context.Background()
	_, err = client.Submit(ctx, input)
	require.NoError(t, err)
	require.NotNil(t, upstream.req)
	require.True(t, upstream.req.GetVariables()["code"] == code, "OTP must reach the authorized wire request")
	require.Equal(t, recipient, upstream.req.GetRecipient())
	require.Equal(t, key, upstream.req.GetIdempotencyKey())

	upstream.resp = nil
	upstream.err = status.Error(codes.Unavailable, fmt.Sprintf("recipient %s code=%s key=%s", recipient, code, key))
	_, err = client.Submit(ctx, input)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))

	record := logs.String()
	require.True(t, strings.Contains(record, "external service unavailable"), "sanitized dependency warning is required")
	for _, text := range []string{fmt.Sprintf("%q", code), "code=" + code, recipient, key, "otp_code"} {
		require.False(t, strings.Contains(record, text), "application log contained sensitive notification data")
	}
}

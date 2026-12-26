//go:build development

package fake

import (
	"context"
	"fmt"

	notificationv1 "github.com/parstis/bnpl-backend/gen/proto/notification/submission/v1"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/fakereply"
	notificationgrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/notification/grpc"
	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	coreclock "github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/notification"
)

// NewFromFile validates the actual NotificationSubmission descriptor at startup
// and uses the same wire and error mapping as the live adapter. The configured
// response decides acceptance only. A fresh request ID and duplicate status
// come from the local receipt store, not from shared static reply fields.
func NewFromFile(path string, clk coreclock.Clock) (*Client, error) {
	const op = "fake.NewFromFile"

	descriptor := notificationv1.File_notification_submission_v1_notification_proto.Services().ByName("NotificationSubmission")
	conn, err := fakereply.Load(path, descriptor)
	if err != nil {
		return nil, fmt.Errorf("%s: load notification replies: %w", op, err)
	}

	adapter, err := notificationgrpc.New(conn, 0, cbnoop.New(), lognoop.New())
	if err != nil {
		return nil, fmt.Errorf("%s: build notification reply mapper: %w", op, err)
	}

	return newClient(clk, func(ctx context.Context, input notification.SubmitInput) error {
		_, err := adapter.Submit(ctx, input)
		return err
	})
}

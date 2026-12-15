package noop

import (
	"context"

	extnotification "github.com/parstis/bnpl-backend/pkg/core/external/notification"
)

var _ extnotification.Submitter = (*Client)(nil)

// Client does not simulate or claim to perform Notification operations.
type Client struct{}

// New constructs a disabled Notification client.
func New() *Client {
	return &Client{}
}

// Submit fails closed while the integration is disabled.
func (c *Client) Submit(
	_ context.Context,
	_ extnotification.SubmitInput,
) (extnotification.SubmitOutput, error) {
	return extnotification.SubmitOutput{}, extnotification.ErrRejected
}

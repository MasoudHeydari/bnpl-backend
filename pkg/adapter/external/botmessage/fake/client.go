//go:build development

package fake

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"

	adapterbotmessage "github.com/parstis/bnpl-backend/pkg/adapter/external/botmessage"
	"github.com/parstis/bnpl-backend/pkg/core/external/botmessage"
)

const (
	// IntegrationID routes messages exclusively to the process-local adapter.
	IntegrationID adapterbotmessage.IntegrationID = "fake"

	queueCapacity = 128
)

var _ adapterbotmessage.Integration = (*Client)(nil)

// OutboundMessage pairs a captured send with its assigned external reference.
type OutboundMessage struct {
	Input  botmessage.SendInput
	Result botmessage.SendResult
}

// Client provides process-local bot inputs and output observation. It never
// contacts a provider or writes message text to a log.
type Client struct {
	inbound chan botmessage.IncomingMessage

	mu       sync.Mutex
	outbound []OutboundMessage
	sequence uint64
}

// New creates a bounded local bot fixture.
func New() *Client {
	return &Client{
		inbound: make(chan botmessage.IncomingMessage, queueCapacity),
	}
}

// ID returns the stable synthetic transport routing identifier.
func (c *Client) ID() adapterbotmessage.IntegrationID {
	return IntegrationID
}

// Send captures one message for process-local tests without external delivery.
func (c *Client) Send(ctx context.Context, input botmessage.SendInput) (botmessage.SendResult, error) {
	const op = "fake.Client.Send"

	if err := ctx.Err(); err != nil {
		return botmessage.SendResult{}, botmessage.RetryableError(err)
	}

	if !validDestination(input.Destination) || strings.TrimSpace(input.Text) == "" {
		return botmessage.SendResult{}, botmessage.PermanentError(
			fmt.Errorf("%s: valid fake destination and message text are required", op),
		)
	}

	input.Destination.IntegrationID = string(IntegrationID)

	c.mu.Lock()
	defer c.mu.Unlock()

	if len(c.outbound) >= queueCapacity {
		return botmessage.SendResult{}, botmessage.RetryableError(
			fmt.Errorf("%s: fake bot outbox is full", op),
		)
	}

	c.sequence++
	result := botmessage.SendResult{
		ExternalMessageID: "fake-" + strconv.FormatUint(c.sequence, 10),
	}
	c.outbound = append(c.outbound, OutboundMessage{Input: input, Result: result})

	return result, nil
}

// Inject queues one normalized provider delivery for the supplied fake instance.
func (c *Client) Inject(ctx context.Context, message botmessage.IncomingMessage) error {
	const op = "fake.Client.Inject"

	if err := ctx.Err(); err != nil {
		return err
	}

	if (message.IntegrationID != "" && message.IntegrationID != string(IntegrationID)) ||
		!validDestination(message.Conversation) || strings.TrimSpace(message.ExternalEventID) == "" ||
		strings.TrimSpace(message.ExternalMessageID) == "" || strings.TrimSpace(message.Sender.ID) == "" ||
		strings.TrimSpace(message.Text) == "" || message.OccurredAt.IsZero() {
		return botmessage.PermanentError(fmt.Errorf("%s: invalid fake inbound message", op))
	}

	message.IntegrationID = string(IntegrationID)
	message.Conversation.IntegrationID = string(IntegrationID)

	select {
	case <-ctx.Done():
		return ctx.Err()

	case c.inbound <- message:
		return nil

	default:
		return botmessage.RetryableError(fmt.Errorf("%s: fake bot inbox is full", op))
	}
}

// DrainOutbound returns queued messages exactly once.
func (c *Client) DrainOutbound() []OutboundMessage {
	c.mu.Lock()
	defer c.mu.Unlock()

	sent := c.outbound
	c.outbound = nil

	return sent
}

// Run drives the regular incoming handler and maps replies onto the same
// conversation. The existing manager owns listener startup and cancellation.
func (c *Client) Run(ctx context.Context, handler botmessage.IncomingMessageHandler) error {
	const op = "fake.Client.Run"

	if handler == nil {
		return fmt.Errorf("%s: incoming handler is required", op)
	}

	for {
		select {
		case <-ctx.Done():
			return nil

		case message := <-c.inbound:
			select {
			case <-ctx.Done():
				return nil

			default:
			}

			err := c.handle(ctx, handler, message)
			if err != nil {
				return fmt.Errorf("%s: process fake message: %w", op, err)
			}
		}
	}
}

func (c *Client) handle(
	ctx context.Context,
	handler botmessage.IncomingMessageHandler,
	message botmessage.IncomingMessage,
) error {
	const op = "fake.Client.handle"

	result, err := handler.Handle(ctx, message)
	if err != nil {
		return fmt.Errorf("%s: handle inbound message: %w", op, err)
	}

	for _, reply := range result.Replies {
		input := botmessage.SendInput{Destination: message.Conversation, Text: reply.Text}
		if reply.ReplyToIncomingMessage {
			input.ReplyToExternalMessageID = message.ExternalMessageID
		}

		_, err := c.Send(ctx, input)
		if err != nil {
			return fmt.Errorf("%s: capture reply: %w", op, err)
		}
	}

	return nil
}

func validDestination(destination botmessage.Destination) bool {
	if (destination.IntegrationID != "" && destination.IntegrationID != string(IntegrationID)) ||
		strings.TrimSpace(destination.Address) == "" {
		return false
	}

	switch destination.Kind {
	case "", botmessage.PrivateChatDestination, botmessage.GroupDestination, botmessage.ChannelDestination:
		return true

	default:
		return false
	}
}

//go:build development

package fake

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	adapterbotmessage "github.com/parstis/bnpl-backend/pkg/adapter/external/botmessage"
	"github.com/parstis/bnpl-backend/pkg/core/external/botmessage"
)

type handlerFunc func(context.Context, botmessage.IncomingMessage) (botmessage.HandleResult, error)

func (f handlerFunc) Handle(ctx context.Context, message botmessage.IncomingMessage) (botmessage.HandleResult, error) {
	return f(ctx, message)
}

func TestManagerRoutesOutboundAndDispatchesInjectedInbound(t *testing.T) {
	t.Parallel()

	client := New()
	manager, err := adapterbotmessage.NewManager(client)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	destination := botmessage.Destination{
		Address: "synthetic-conversation",
		Kind:    botmessage.PrivateChatDestination,
	}
	sent, err := manager.Send(ctx, botmessage.SendInput{Destination: destination, Text: "notice"})
	require.NoError(t, err)
	outbound := client.DrainOutbound()
	require.Len(t, outbound, 1)
	require.Equal(t, sent, outbound[0].Result)
	require.Equal(t, string(IntegrationID), outbound[0].Input.Destination.IntegrationID)
	require.Empty(t, client.DrainOutbound())

	incoming := make(chan botmessage.IncomingMessage, 1)
	stopped := make(chan error, 1)
	handler := handlerFunc(func(_ context.Context, message botmessage.IncomingMessage) (botmessage.HandleResult, error) {
		incoming <- message

		return botmessage.HandleResult{Replies: []botmessage.Reply{
			{Text: "response", ReplyToIncomingMessage: true},
		}}, nil
	})
	go func() { stopped <- manager.Run(ctx, handler) }()

	err = client.Inject(ctx, botmessage.IncomingMessage{
		ExternalEventID:   "synthetic-event",
		ExternalMessageID: "synthetic-message",
		Conversation:      destination,
		Sender:            botmessage.Participant{ID: "synthetic-participant"},
		Text:              "hello",
		OccurredAt:        time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)

	select {
	case message := <-incoming:
		require.Equal(t, "synthetic-event", message.ExternalEventID)
		require.Equal(t, string(IntegrationID), message.IntegrationID)
		require.Equal(t, string(IntegrationID), message.Conversation.IntegrationID)

	case <-time.After(time.Second):
		t.Fatal("fake listener did not dispatch the inbound message")
	}

	require.Eventually(t, func() bool {
		outbound = client.DrainOutbound()

		return len(outbound) == 1
	}, time.Second, time.Millisecond)
	require.Equal(t, "response", outbound[0].Input.Text)
	require.Equal(t, "synthetic-message", outbound[0].Input.ReplyToExternalMessageID)
	require.Equal(t, destination.Address, outbound[0].Input.Destination.Address)
	require.NotEqual(t, sent, outbound[0].Result)

	cancel()

	select {
	case err := <-stopped:
		require.NoError(t, err)

	case <-time.After(time.Second):
		t.Fatal("manager did not shut down after cancellation")
	}
}

func TestFakeBotRejectsOtherDestinationsAndBoundsOutbox(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	client := New()
	input := botmessage.SendInput{
		Destination: botmessage.Destination{Address: "test", Kind: botmessage.PrivateChatDestination},
		Text:        "test",
	}
	other := input
	other.Destination.IntegrationID = "telegram"
	_, err := client.Send(ctx, other)
	require.ErrorIs(t, err, botmessage.ErrPermanentFailure)
	require.Empty(t, client.DrainOutbound())

	for range queueCapacity {
		_, err := client.Send(ctx, input)
		require.NoError(t, err)
	}

	_, err = client.Send(ctx, input)
	require.ErrorIs(t, err, botmessage.ErrRetryableFailure)
	require.Len(t, client.DrainOutbound(), queueCapacity)
	_, err = client.Send(ctx, input)
	require.NoError(t, err)
}

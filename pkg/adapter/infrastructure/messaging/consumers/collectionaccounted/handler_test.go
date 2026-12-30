package collectionaccounted

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestDecodeCollectionAccountedNotification(t *testing.T) {
	payload := eventPayload{SnapshotID: uuid.New(), SnapshotRevision: 1, PaymentIntentID: uuid.New(), PaymentAttemptID: uuid.New(), JournalEntryID: uuid.New(), AmountMinor: 123, Currency: model.IRRCurrency}
	data, err := json.Marshal(payload)
	require.NoError(t, err)
	eventID := uuid.New()
	msg := messaging.Message{Headers: map[string][]byte{"x-event-type": []byte(EventType), "x-event-id": []byte(eventID.String())}, Value: data}
	in, relevant, err := decode(msg)
	require.NoError(t, err)
	require.True(t, relevant)
	require.Equal(t, eventID, in.EventID)
	require.Equal(t, payload.SnapshotID, in.SnapshotID)
	require.EqualValues(t, 123, in.AmountMinor)
	for _, name := range []string{"x-event-id", "x-event-type"} {
		t.Run("missing-"+name, func(t *testing.T) {
			broken := messaging.Message{Headers: map[string][]byte{"x-event-type": []byte(EventType), "x-event-id": []byte(eventID.String())}, Value: data}
			delete(broken.Headers, name)
			_, _, err := decode(broken)
			require.Error(t, err)
		})
	}
	for _, data := range [][]byte{[]byte(`{"snapshot_id":"not-a-uuid"}`), []byte(`{}`), []byte(`{`)} {
		msg.Value = data
		_, _, err := decode(msg)
		require.Error(t, err)
	}
	msg.Headers["x-event-type"] = []byte("financial.unrelated.v1")
	_, relevant, err = decode(msg)
	require.NoError(t, err)
	require.False(t, relevant)
}

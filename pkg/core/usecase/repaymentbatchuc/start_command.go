package repaymentbatchuc

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// startCommand is the exact previously authorized FC first Start payload.
// Recovery can replay it without relying on a caller or changing provider URLs.
type startCommand struct {
	CollectionID string                   `json:"collection_id"`
	Revision     int64                    `json:"revision"`
	Key          string                   `json:"key"`
	Provider     string                   `json:"provider"`
	URLs         extcollection.ReturnURLs `json:"urls"`
}

func (c startCommand) encode() ([]byte, string, error) {
	if c.CollectionID == "" || c.Revision < 1 || c.Key == "" || len(c.Key) > 256 ||
		c.Provider == "" || !c.URLs.IsComplete() {
		return nil, "", fmt.Errorf("incomplete collection start command")
	}
	body, err := json.Marshal(c)
	if err != nil {
		return nil, "", err
	}
	digest := sha256.Sum256(body)
	return body, "sha256:" + hex.EncodeToString(digest[:]), nil
}

func startCommandFromRow(row repo.RepaymentBatchRow) (startCommand, error) {
	var command startCommand
	if row.StartIdempotencyKey == nil || row.StartFingerprint == nil || row.FinancialCollectionPaymentID == nil ||
		json.Unmarshal(row.StartRequest, &command) != nil {
		return command, fmt.Errorf("collection start command is not durably bound")
	}
	_, fingerprint, err := command.encode()
	if err != nil || fingerprint != *row.StartFingerprint || command.Key != *row.StartIdempotencyKey ||
		command.CollectionID != *row.FinancialCollectionPaymentID || command.Revision != row.SnapshotRevision {
		return command, fmt.Errorf("persisted collection start identity mismatch")
	}
	return command, nil
}

// startFailureReason records the adapter's transport-neutral classification,
// never its diagnostic text. Even definite rejection is not proof that a
// previously dispatched command left no remote intent.
func startFailureReason(err error) *string {
	return collectionCommandFailureReason("start_", err)
}

func collectionCommandFailureClass(err error) extcheckout.FailureClass {
	class := extcheckout.FailureClassAmbiguous
	var classified *extcheckout.ClassifiedFailure
	if errors.As(err, &classified) {
		class = classified.Class
	}
	return class
}

func collectionCommandFailureReason(prefix string, err error) *string {
	reason := prefix + string(collectionCommandFailureClass(err))
	return &reason
}

func startNeedsExplicitRetry(reason *string) bool {
	return collectionCommandNeedsExplicitRetry("start_", reason)
}

func collectionCommandNeedsExplicitRetry(prefix string, reason *string) bool {
	if reason == nil || !strings.HasPrefix(*reason, prefix) {
		return false
	}
	return extcheckout.FailureClass(strings.TrimPrefix(*reason, prefix)).RequiresOperationalIntervention()
}

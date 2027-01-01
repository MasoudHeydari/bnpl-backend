package repaymentbatchuc

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// createCommand references the immutable economic snapshot by digest and
// binds all provider settings before the initial FC call.
type createCommand struct {
	BatchID        uuid.UUID                `json:"batch_id"`
	Key            string                   `json:"key"`
	SnapshotSHA256 string                   `json:"snapshot_sha256"`
	Provider       string                   `json:"provider"`
	URLs           extcollection.ReturnURLs `json:"urls"`
}

func newCreateCommand(input extcollection.CreateInput) (createCommand, error) {
	if err := input.Validate(); err != nil {
		return createCommand{}, err
	}
	payload, err := input.Plan.CanonicalSnapshot()
	if err != nil {
		return createCommand{}, err
	}
	digest := sha256.Sum256(payload)
	return createCommand{BatchID: input.Plan.ID, Key: input.IdempotencyKey, SnapshotSHA256: hex.EncodeToString(digest[:]), Provider: input.ProviderCode, URLs: input.URLs}, nil
}

func (c createCommand) encode() ([]byte, string, error) {
	if c.BatchID == uuid.Nil || c.Key == "" || len(c.Key) > 256 || len(c.SnapshotSHA256) != 64 || c.Provider == "" || !c.URLs.IsComplete() {
		return nil, "", fmt.Errorf("incomplete collection create command")
	}
	body, err := json.Marshal(c)
	if err != nil {
		return nil, "", err
	}
	digest := sha256.Sum256(body)
	return body, "sha256:" + hex.EncodeToString(digest[:]), nil
}

func createCommandFromRow(row repo.RepaymentBatchRow) (createCommand, error) {
	var command createCommand
	if json.Unmarshal(row.CreateRequest, &command) != nil {
		return command, fmt.Errorf("collection create command is not durably bound")
	}
	plan, err := planFromRow(row)
	if err != nil {
		return command, err
	}
	expected, err := newCreateCommand(extcollection.CreateInput{Plan: plan, IdempotencyKey: row.IdempotencyKey, ProviderCode: command.Provider, URLs: command.URLs})
	if err != nil {
		return command, err
	}
	_, fingerprint, err := command.encode()
	if err != nil || command != expected || fingerprint != row.CreateFingerprint {
		return command, fmt.Errorf("persisted collection create identity mismatch")
	}
	return command, nil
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

func collectionCommandNeedsExplicitRetry(prefix string, reason *string) bool {
	if reason == nil || !strings.HasPrefix(*reason, prefix) {
		return false
	}
	return extcheckout.FailureClass(strings.TrimPrefix(*reason, prefix)).RequiresOperationalIntervention()
}

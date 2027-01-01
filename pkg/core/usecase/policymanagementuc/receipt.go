package policymanagementuc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// withReceipt makes a successful command and its original response atomic.
// A receipt is not a Decision. A failed operation rolls back both records.
func withReceipt[T any](ctx context.Context, q repo.ManagedPolicyTx, operation string, id, actor, target uuid.UUID, input any, output *T, run func() error) error {
	if id == uuid.Nil {
		return cerr.InvalidArgument(fmt.Errorf("command_id required"))
	}
	raw, err := json.Marshal(struct {
		Actor, Target uuid.UUID
		Input         any
	}{actor, target, input})
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(canonical(raw)))
	fingerprint := hex.EncodeToString(sum[:])
	if err = q.LockCommand(ctx, operation, id); err != nil {
		return err
	}
	receipt, err := q.GetCommandReceipt(ctx, operation, id)
	if err == nil {
		if receipt.Fingerprint != fingerprint {
			return cerr.IdempotencyConflict(fmt.Errorf("policy command id already used"))
		}
		return json.Unmarshal(receipt.Response, output)
	}
	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return err
	}
	if err = run(); err != nil {
		return err
	}
	response, err := json.Marshal(output)
	if err != nil {
		return err
	}
	return q.InsertCommandReceipt(ctx, operation, id, actor, target, fingerprint, response)
}

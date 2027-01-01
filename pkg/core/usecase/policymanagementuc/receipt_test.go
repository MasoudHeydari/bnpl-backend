package policymanagementuc

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type receiptStore struct {
	repo.ManagedPolicyTx
	receipt *model.PolicyCommandReceipt
}

func (s *receiptStore) LockCommand(context.Context, string, uuid.UUID) error { return nil }
func (s *receiptStore) GetCommandReceipt(context.Context, string, uuid.UUID) (model.PolicyCommandReceipt, error) {
	if s.receipt == nil {
		return model.PolicyCommandReceipt{}, cerr.ResourceNotFound(fmt.Errorf("not found"))
	}
	return *s.receipt, nil
}
func (s *receiptStore) InsertCommandReceipt(_ context.Context, _ string, _, _, _ uuid.UUID, fp string, raw json.RawMessage) error {
	s.receipt = &model.PolicyCommandReceipt{Fingerprint: fp, Response: append(json.RawMessage(nil), raw...)}
	return nil
}

func TestReceiptReplaysOriginalResponse(t *testing.T) {
	q := &receiptStore{}
	id, actor, target := uuid.New(), uuid.New(), uuid.New()
	calls := 0
	var out int
	run := func() error { calls++; out = 7; return nil }
	for i := 0; i < 2; i++ {
		out = 0
		if err := withReceipt(context.Background(), q, "test", id, actor, target, "same", &out, run); err != nil || out != 7 {
			t.Fatalf("unexpected replay: %d %v", out, err)
		}
	}
	if calls != 1 {
		t.Fatalf("ran %d times", calls)
	}
	if err := withReceipt(context.Background(), q, "test", id, actor, target, "changed", &out, run); err == nil {
		t.Fatal("accepted changed request")
	}
	if calls != 1 {
		t.Fatal("conflicting request executed")
	}
}

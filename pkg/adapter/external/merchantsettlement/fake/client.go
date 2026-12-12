package fake

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
)

// Client is a concurrency-safe in-memory settlement executor for tests.
type Client struct {
	mu       sync.Mutex
	byKey    map[string]record
	Succeed  bool
	FailCode string
}

type record struct {
	instructionID string
	attemptID     string
	status        merchantsettlement.Status
	net           int64
	currency      string
	settledAt     *time.Time
	occurredAt    *time.Time
	execute       merchantsettlement.ExecuteInput
}

var _ merchantsettlement.Client = (*Client)(nil)

// New returns a fake that marks Execute as succeeded by default.
func New() *Client {
	return &Client{
		byKey:   make(map[string]record),
		Succeed: true,
	}
}

// Execute accepts or fails based on Succeed; retries reuse the same ids.
func (c *Client) Execute(_ context.Context, input merchantsettlement.ExecuteInput) (merchantsettlement.ExecuteResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if input.IdempotencyKey == "" {
		return merchantsettlement.ExecuteResult{}, fmt.Errorf("fake merchant settlement: idempotency key required")
	}

	if existing, ok := c.byKey[input.IdempotencyKey]; ok {
		return merchantsettlement.ExecuteResult{
			InstructionID:          existing.instructionID,
			AttemptID:              existing.attemptID,
			ReusedIdempotentResult: true,
			Accepted:               true,
		}, nil
	}

	instructionID := uuid.NewString()
	attemptID := uuid.NewString()
	status := merchantsettlement.StatusAccepted
	now := time.Now().UTC()
	var settledAt *time.Time

	if c.Succeed {
		status = merchantsettlement.StatusSucceeded
		settledAt = &now
	} else {
		status = merchantsettlement.StatusFailed
	}

	c.byKey[input.IdempotencyKey] = record{
		instructionID: instructionID,
		attemptID:     attemptID,
		status:        status,
		net:           input.NetAmountMinor,
		currency:      input.Currency,
		settledAt:     settledAt,
		occurredAt:    &now,
		execute:       input,
	}

	return merchantsettlement.ExecuteResult{
		InstructionID: instructionID,
		AttemptID:     attemptID,
		Accepted:      true,
	}, nil
}

// GetStatus returns the stored authoritative status.
func (c *Client) GetStatus(_ context.Context, input merchantsettlement.GetStatusInput) (merchantsettlement.GetStatusResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for key, rec := range c.byKey {
		if (input.IdempotencyKey != "" && key == input.IdempotencyKey) ||
			(input.InstructionID != "" && rec.instructionID == input.InstructionID) {
			return merchantsettlement.GetStatusResult{
				InstructionID:          rec.instructionID,
				AttemptID:              rec.attemptID,
				Status:                 rec.status,
				FailureCode:            c.FailCode,
				SettledAt:              rec.settledAt,
				NetAmountMinor:         rec.net,
				Currency:               rec.currency,
				IdempotencyKey:         rec.execute.IdempotencyKey,
				SourceType:             rec.execute.SourceType,
				SourceID:               rec.execute.SourceID,
				ExternalMerchantID:     rec.execute.ExternalMerchantID,
				MerchantEntitlementID:  rec.execute.MerchantEntitlementID,
				OccurredAt:             rec.occurredAt,
				DefinitivelyNotSettled: rec.status == merchantsettlement.StatusFailed,
			}, nil
		}
	}

	return merchantsettlement.GetStatusResult{Status: merchantsettlement.StatusUnknown}, nil
}

// Adjust acknowledges recovery instructions idempotently.
func (c *Client) Adjust(_ context.Context, input merchantsettlement.AdjustInput) (merchantsettlement.AdjustResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if input.IdempotencyKey == "" {
		return merchantsettlement.AdjustResult{}, fmt.Errorf("fake merchant settlement: adjust idempotency key required")
	}

	if existing, ok := c.byKey["adjust:"+input.IdempotencyKey]; ok {
		return merchantsettlement.AdjustResult{
			AdjustmentID:           existing.instructionID,
			ReusedIdempotentResult: true,
			Accepted:               true,
		}, nil
	}

	id := uuid.NewString()
	c.byKey["adjust:"+input.IdempotencyKey] = record{
		instructionID: id,
		status:        merchantsettlement.StatusAccepted,
		net:           input.RecoverableAmountMinor,
		currency:      input.Currency,
	}

	return merchantsettlement.AdjustResult{AdjustmentID: id, Accepted: true}, nil
}

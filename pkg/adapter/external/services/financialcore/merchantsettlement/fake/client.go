//go:build development

package fake

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	settlementv1 "github.com/parstis/bnpl-backend/gen/proto/financial/merchantsettlement/v1"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/fakereply"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fakerules"
	settlementgrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/merchantsettlement/grpc"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
)

// Client is a concurrency-safe in-memory settlement executor for tests.
type Client struct {
	validator       EntitlementValidator
	executedSources map[settlementSource]string
	payouts         map[string]int64
	mu              sync.Mutex
	clock           clock.Clock
	outcome         merchantsettlement.Status
	rules           *fakereply.Conn
	byKey           map[string]record
	byID            map[string]string
	recoveries      map[string]recovery
	recoveriesByID  map[string]string
}

type settlementSource struct {
	typ string
	id  string
}

type legacyEntitlementValidator struct{}

func (legacyEntitlementValidator) ValidateSettlementEntitlement(_, _, _ string, _ int64) error {
	return nil
}

type record struct {
	instructionID string
	attemptID     string
	status        merchantsettlement.Status
	occurredAt    time.Time
	input         merchantsettlement.ExecuteInput
}

type recovery struct {
	id         string
	ref        string
	occurredAt time.Time
	status     merchantsettlement.Status
	input      merchantsettlement.AdjustInput
}

var (
	_ merchantsettlement.Client               = (*Client)(nil)
	_ merchantsettlement.RecoveryStatusClient = (*Client)(nil)
)

// New returns the historical test fake that marks Execute as succeeded.
func New() *Client {
	return &Client{
		validator:       legacyEntitlementValidator{},
		executedSources: make(map[settlementSource]string),
		payouts:         make(map[string]int64),
		clock:           adapterclock.NewSystem(time.UTC, time.UTC),
		outcome:         merchantsettlement.StatusSucceeded,
		byKey:           make(map[string]record),
		byID:            make(map[string]string),
		recoveries:      make(map[string]recovery),
		recoveriesByID:  make(map[string]string),
	}
}

// Execute acknowledges one settlement instruction and rejects conflicting replays.
func (c *Client) Execute(ctx context.Context, input merchantsettlement.ExecuteInput) (merchantsettlement.ExecuteResult, error) {
	const op = "fake.Client.Execute"

	if err := ctx.Err(); err != nil {
		return merchantsettlement.ExecuteResult{}, err
	}

	if strings.TrimSpace(input.IdempotencyKey) == "" || input.SourceType == "" || input.SourceID == "" ||
		input.ExternalMerchantID == "" || input.Currency == "" || input.MerchantEntitlementID == "" ||
		input.NetAmountMinor <= 0 || input.DueAt.IsZero() {
		return merchantsettlement.ExecuteResult{}, fmt.Errorf("%s: incomplete settlement instruction", op)
	}

	if input.SourceVersion != nil {
		version := *input.SourceVersion
		input.SourceVersion = &version
	}

	input.DueAt = input.DueAt.UTC()
	c.mu.Lock()
	defer c.mu.Unlock()

	if existing, ok := c.byKey[input.IdempotencyKey]; ok {
		if !sameExecute(existing.input, input) {
			return merchantsettlement.ExecuteResult{}, merchantsettlement.ErrPayloadConflict
		}

		return merchantsettlement.ExecuteResult{
			InstructionID:          existing.instructionID,
			AttemptID:              existing.attemptID,
			ReusedIdempotentResult: true,
			Accepted:               true,
		}, nil
	}

	outcome, err := fakerules.Select(ctx, c.rules, settlementv1.MerchantSettlementService_ExecuteMerchantSettlement_FullMethodName,
		settlementgrpc.ExecuteRequest(input), string(c.outcome))
	if err != nil {
		return merchantsettlement.ExecuteResult{}, settlementgrpc.MapError(op, err)
	}

	source := settlementSource{input.SourceType, input.SourceID}
	if _, exists := c.executedSources[source]; exists {
		return merchantsettlement.ExecuteResult{}, merchantsettlement.ErrPayloadConflict
	}

	committed := c.payouts[input.MerchantEntitlementID]
	if input.NetAmountMinor > math.MaxInt64-committed {
		return merchantsettlement.ExecuteResult{}, merchantsettlement.ErrPayloadConflict
	}

	payoutTotal := committed + input.NetAmountMinor
	err = c.validator.ValidateSettlementEntitlement(
		input.ExternalMerchantID,
		input.MerchantEntitlementID,
		input.Currency,
		payoutTotal,
	)
	if err != nil {
		return merchantsettlement.ExecuteResult{}, fmt.Errorf("%s: validate payout authority: %w", op, err)
	}

	status := merchantsettlement.Status(outcome)
	if status == merchantsettlement.StatusAccepted || status == merchantsettlement.StatusSucceeded {
		c.payouts[input.MerchantEntitlementID] = payoutTotal
	}

	c.executedSources[source] = input.IdempotencyKey
	entry := record{
		instructionID: uuid.NewString(),
		attemptID:     uuid.NewString(),
		status:        status,
		occurredAt:    c.clock.Now().UTC(),
		input:         input,
	}
	c.byKey[input.IdempotencyKey] = entry
	c.byID[entry.instructionID] = input.IdempotencyKey

	return merchantsettlement.ExecuteResult{
		InstructionID: entry.instructionID,
		AttemptID:     entry.attemptID,
		Accepted:      true,
	}, nil
}

func sameExecute(left, right merchantsettlement.ExecuteInput) bool {
	if (left.SourceVersion == nil) != (right.SourceVersion == nil) {
		return false
	}

	if left.SourceVersion != nil && *left.SourceVersion != *right.SourceVersion {
		return false
	}

	left.SourceVersion = nil
	right.SourceVersion = nil

	return left == right
}

// GetStatus returns the exact stored reference without fabricating absence authority.
func (c *Client) GetStatus(ctx context.Context, input merchantsettlement.GetStatusInput) (merchantsettlement.GetStatusResult, error) {
	const op = "fake.Client.GetStatus"

	if err := ctx.Err(); err != nil {
		return merchantsettlement.GetStatusResult{}, err
	}

	if _, err := fakerules.Select(ctx, c.rules, settlementv1.MerchantSettlementService_GetMerchantSettlement_FullMethodName,
		settlementgrpc.GetStatusRequest(input), ""); err != nil {
		return merchantsettlement.GetStatusResult{}, settlementgrpc.MapError(op, err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	key := input.IdempotencyKey
	if key == "" {
		key = c.byID[input.InstructionID]
	}

	rec, ok := c.byKey[key]
	if !ok || (input.InstructionID != "" && input.InstructionID != rec.instructionID) {
		return merchantsettlement.GetStatusResult{Status: merchantsettlement.StatusUnknown}, nil
	}

	result := merchantsettlement.GetStatusResult{
		InstructionID:          rec.instructionID,
		AttemptID:              rec.attemptID,
		Status:                 rec.status,
		NetAmountMinor:         rec.input.NetAmountMinor,
		Currency:               rec.input.Currency,
		IdempotencyKey:         rec.input.IdempotencyKey,
		SourceType:             rec.input.SourceType,
		SourceID:               rec.input.SourceID,
		ExternalMerchantID:     rec.input.ExternalMerchantID,
		MerchantEntitlementID:  rec.input.MerchantEntitlementID,
		OccurredAt:             &rec.occurredAt,
		DispatchRetryAuthority: merchantsettlement.DispatchRetryExactReplay,
	}
	switch rec.status {
	case merchantsettlement.StatusSucceeded:
		settledAt := rec.occurredAt
		result.SettledAt = &settledAt

	case merchantsettlement.StatusFailed, merchantsettlement.StatusCanceled:
		result.FailureCode = string(rec.status)
		result.DefinitivelyNotSettled = true
	}

	return result, nil
}

// Adjust acknowledges the exact recovery request without conflating payout IDs.
func (c *Client) Adjust(ctx context.Context, input merchantsettlement.AdjustInput) (merchantsettlement.AdjustResult, error) {
	const op = "fake.Client.Adjust"

	if err := ctx.Err(); err != nil {
		return merchantsettlement.AdjustResult{}, err
	}

	if strings.TrimSpace(input.IdempotencyKey) == "" || input.SourceType == "" || input.SourceID == "" ||
		input.ExternalMerchantID == "" || input.Currency == "" || input.MerchantEntitlementID == "" ||
		input.RecoverableAmountMinor <= 0 || input.ReasonCode == "" {
		return merchantsettlement.AdjustResult{}, fmt.Errorf("%s: incomplete settlement adjustment", op)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if existing, ok := c.recoveries[input.IdempotencyKey]; ok {
		if existing.input != input {
			return merchantsettlement.AdjustResult{}, merchantsettlement.ErrPayloadConflict
		}

		return merchantsettlement.AdjustResult{
			AdjustmentID:           existing.id,
			ReusedIdempotentResult: true,
			Accepted:               true,
		}, nil
	}

	outcome, err := fakerules.Select(ctx, c.rules, settlementv1.MerchantSettlementService_AdjustMerchantSettlement_FullMethodName,
		settlementgrpc.AdjustRequest(input), string(c.outcome))
	if err != nil {
		return merchantsettlement.AdjustResult{}, settlementgrpc.MapError(op, err)
	}

	err = c.validator.ValidateSettlementEntitlement(
		input.ExternalMerchantID,
		input.MerchantEntitlementID,
		input.Currency,
		input.RecoverableAmountMinor,
	)
	if err != nil {
		return merchantsettlement.AdjustResult{}, fmt.Errorf("%s: validate recovery authority: %w", op, err)
	}

	entry := recovery{
		id:         uuid.NewString(),
		ref:        uuid.NewString(),
		occurredAt: c.clock.Now().UTC(),
		status:     merchantsettlement.Status(outcome),
		input:      input,
	}
	c.recoveries[input.IdempotencyKey] = entry
	c.recoveriesByID[entry.id] = input.IdempotencyKey

	return merchantsettlement.AdjustResult{AdjustmentID: entry.id, Accepted: true}, nil
}

// GetRecoveryStatus reads the original recovery and never dispatches another command.
func (c *Client) GetRecoveryStatus(
	ctx context.Context,
	input merchantsettlement.GetRecoveryStatusInput,
) (merchantsettlement.GetRecoveryStatusResult, error) {
	if err := ctx.Err(); err != nil {
		return merchantsettlement.GetRecoveryStatusResult{}, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	key := input.IdempotencyKey
	if key == "" {
		key = c.recoveriesByID[input.AdjustmentID]
	}

	entry, ok := c.recoveries[key]
	if !ok || (input.AdjustmentID != "" && input.AdjustmentID != entry.id) {
		return merchantsettlement.GetRecoveryStatusResult{Status: merchantsettlement.StatusUnknown}, nil
	}

	result := merchantsettlement.GetRecoveryStatusResult{
		Status:                   entry.status,
		AdjustmentID:             entry.id,
		IdempotencyKey:           entry.input.IdempotencyKey,
		SourceType:               entry.input.SourceType,
		SourceID:                 entry.input.SourceID,
		ExternalMerchantID:       entry.input.ExternalMerchantID,
		MerchantEntitlementID:    entry.input.MerchantEntitlementID,
		Currency:                 entry.input.Currency,
		RecoverableAmountMinor:   entry.input.RecoverableAmountMinor,
		OccurredAt:               entry.occurredAt,
		DefinitivelyNotRecovered: entry.status == merchantsettlement.StatusFailed || entry.status == merchantsettlement.StatusCanceled,
	}
	if entry.status == merchantsettlement.StatusSucceeded {
		result.ResultRef = entry.ref
	}

	return result, nil
}

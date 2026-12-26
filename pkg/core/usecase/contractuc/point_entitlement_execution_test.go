package contractuc

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type entitlementExecPool struct{}

func (entitlementExecPool) Conn(ctx context.Context, handler repo.ConnHandler) error {
	return handler(ctx, entitlementExecConn{})
}

func (entitlementExecPool) Close() error { return nil }

type entitlementExecConn struct{ repo.Conn }

func (entitlementExecConn) Tx(ctx context.Context, handler repo.TxHandler) error {
	return handler(ctx, entitlementExecTx{})
}

type entitlementExecTx struct{ repo.Tx }

type entitlementExecStore struct {
	mu   sync.Mutex
	rows map[uuid.UUID]repo.FinancialCommandExecution
}

func newEntitlementExecStore() *entitlementExecStore {
	return &entitlementExecStore{rows: map[uuid.UUID]repo.FinancialCommandExecution{}}
}

func (s *entitlementExecStore) Ensure(_ context.Context, _ repo.Tx, row repo.FinancialCommandExecution) (repo.FinancialCommandExecution, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if stored, ok := s.rows[row.CommandID]; ok {
		if stored.Operation != row.Operation || stored.Fingerprint != row.Fingerprint {
			return repo.FinancialCommandExecution{}, cerr.IdempotencyConflict(fmt.Errorf("command_id was already used for a different command"))
		}

		return stored, nil
	}

	row.Status = repo.FinancialCommandPending
	row.UpdatedAt = row.CreatedAt
	s.rows[row.CommandID] = row
	return row, nil
}

func (s *entitlementExecStore) Lock(_ context.Context, _ repo.Tx, id uuid.UUID) (repo.FinancialCommandExecution, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	stored, ok := s.rows[id]
	if !ok {
		return repo.FinancialCommandExecution{}, cerr.ResourceNotFound(fmt.Errorf("financial command execution not found"))
	}

	return stored, nil
}

func (s *entitlementExecStore) Claim(
	_ context.Context,
	_ repo.Tx,
	id uuid.UUID,
	leaseToken uuid.UUID,
	now time.Time,
	lease time.Duration,
) (repo.FinancialCommandExecution, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	stored, ok := s.rows[id]
	if !ok {
		return repo.FinancialCommandExecution{}, false, cerr.ResourceNotFound(fmt.Errorf("financial command execution not found"))
	}

	if stored.Status == repo.FinancialCommandSucceeded {
		return stored, false, nil
	}

	if stored.LeaseUntil != nil && stored.LeaseUntil.After(now.UTC()) &&
		(stored.LeaseToken == nil || *stored.LeaseToken != leaseToken) {
		return stored, false, nil
	}

	until := now.UTC().Add(lease)
	token := leaseToken
	stored.Generation++
	stored.LeaseToken = &token
	stored.LeaseUntil = &until
	stored.UpdatedAt = now.UTC()
	s.rows[id] = stored
	return stored, true, nil
}

func (s *entitlementExecStore) MarkDispatching(
	_ context.Context,
	_ repo.Tx,
	id uuid.UUID,
	generation int64,
	leaseToken uuid.UUID,
	now time.Time,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	stored, ok := s.rows[id]
	if !ok || stored.Generation != generation || stored.LeaseToken == nil || *stored.LeaseToken != leaseToken {
		return cerr.Conflict(fmt.Errorf("execution ownership changed"))
	}

	tokens, err := repo.DispatchTokensWith(stored.DispatchTokens, generation, leaseToken)
	if err != nil {
		return err
	}
	stored.DispatchTokens = tokens
	stored.Status = repo.FinancialCommandDispatching
	stored.UpdatedAt = now.UTC()
	s.rows[id] = stored
	return nil
}

func (s *entitlementExecStore) ReconcileAuthoritativeResult(
	_ context.Context,
	_ repo.Tx,
	observation repo.FinancialCommandObservation,
	now time.Time,
) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	stored, ok := s.rows[observation.CommandID]
	if !ok {
		return false, cerr.ResourceNotFound(fmt.Errorf("financial command execution not found"))
	}
	next, conflict, err := repo.ReconcileFinancialCommandObservation(stored, observation, now)
	if err != nil {
		return false, err
	}
	s.rows[observation.CommandID] = next
	return conflict, nil
}

func (s *entitlementExecStore) MarkUnresolved(
	_ context.Context,
	_ repo.Tx,
	id uuid.UUID,
	generation int64,
	leaseToken *uuid.UUID,
	now time.Time,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	stored, ok := s.rows[id]
	if !ok {
		return cerr.ResourceNotFound(fmt.Errorf("financial command execution not found"))
	}

	if stored.Status == repo.FinancialCommandSucceeded {
		return nil
	}

	if leaseToken != nil {
		if stored.Generation != generation || stored.LeaseToken == nil || *stored.LeaseToken != *leaseToken {
			return cerr.Conflict(fmt.Errorf("execution ownership changed"))
		}
	} else if stored.Status != repo.FinancialCommandUnresolved {
		expired := stored.LeaseUntil == nil || !stored.LeaseUntil.After(now.UTC())
		if (stored.Status != repo.FinancialCommandPending && stored.Status != repo.FinancialCommandDispatching) || !expired {
			return cerr.Conflict(fmt.Errorf("execution ownership changed"))
		}
	}

	stored.Status = repo.FinancialCommandUnresolved
	stored.LeaseToken = nil
	stored.LeaseUntil = nil
	stored.UpdatedAt = now.UTC()
	s.rows[id] = stored
	return nil
}

func (s *entitlementExecStore) ReleaseLease(
	_ context.Context,
	_ repo.Tx,
	id uuid.UUID,
	generation int64,
	leaseToken uuid.UUID,
	now time.Time,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	stored, ok := s.rows[id]
	if !ok {
		return cerr.ResourceNotFound(fmt.Errorf("financial command execution not found"))
	}

	if stored.Status == repo.FinancialCommandSucceeded {
		return nil
	}

	if stored.Generation != generation || stored.LeaseToken == nil || *stored.LeaseToken != leaseToken {
		return cerr.Conflict(fmt.Errorf("execution ownership changed"))
	}

	stored.LeaseToken = nil
	stored.LeaseUntil = nil
	stored.UpdatedAt = now.UTC()
	s.rows[id] = stored
	return nil
}

func (s *entitlementExecStore) status(id uuid.UUID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rows[id].Status
}

func pointEntitlementFixture(t *testing.T, upfront bool) (
	*UseCase,
	*entitlementExecStore,
	model.Contract,
	extcheckoutpayment.RecordMerchantEntitlementInput,
	*mock.CheckoutPaymentClient,
) {
	t.Helper()

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	sessionID := model.CheckoutSessionID(uuid.New())
	contractRow := model.Contract{
		ID:                     model.ContractID(uuid.New()),
		PointCheckoutSessionID: &sessionID,
		CreatedAt:              now.Add(-time.Hour),
		Status:                 model.ActiveContractStatus,
	}
	destination := model.SettlementDestinationReference{
		ID: model.ExternalSettlementDestinationID(uuid.New()), Version: 2, ObservedAt: now,
	}
	input := extcheckoutpayment.RecordMerchantEntitlementInput{
		SourceType:                        "bnpl_contract",
		SourceID:                          contractRow.ID.String(),
		SourceVersion:                     financialSourceVersion(),
		ExternalMerchantID:                uuid.NewString(),
		ExternalCustomerID:                uuid.NewString(),
		Currency:                          string(model.IRRCurrency),
		CollectedCashAmountMinor:          0,
		ReceivableAmountMinor:             100,
		MerchantPayableAmountMinor:        100,
		MerchantTransactionFeeAmountMinor: 0,
		SettlementDestination:             &destination,
	}
	if upfront {
		input.CollectedCashAmountMinor = 20
		input.ReceivableAmountMinor = 80
		input.CollectedCashPaymentIntentID = "fc-intent-upfront"
	}

	store := newEntitlementExecStore()
	client := mock.NewCheckoutPaymentClient(t)
	uc := &UseCase{
		pool:                  entitlementExecPool{},
		checkoutPaymentClient: client,
		clock:                 adapterclock.NewFixed(now, time.UTC),
		financialExecutions:   store,
	}
	return uc, store, contractRow, input, client
}

func commandIDForContract(contractID model.ContractID) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.merchant-entitlement.v1:"+contractID.String()))
}

func TestPointEntitlementIncompleteRecognizedAtThenExactReplay(t *testing.T) {
	t.Parallel()

	uc, store, contractRow, input, client := pointEntitlementFixture(t, false)
	recognizedAt := contractRow.CreatedAt.Add(time.Minute)
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: "ent-complete"},
		nil,
	).Once()
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{
			MerchantEntitlementID:  "ent-complete",
			RecognizedAt:           recognizedAt,
			ReusedIdempotentResult: true,
		},
		nil,
	).Once()

	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.Error(t, err)
	require.NotEqual(t, repo.FinancialCommandSucceeded, store.status(commandIDForContract(contractRow.ID)))
	require.JSONEq(t, `{"merchant_entitlement_id":"ent-complete"}`, string(store.rows[commandIDForContract(contractRow.ID)].Evidence))

	got, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.NoError(t, err)
	require.Equal(t, "ent-complete", got.MerchantEntitlementID)
	require.True(t, recognizedAt.Equal(got.RecognizedAt))
	require.Equal(t, repo.FinancialCommandSucceeded, store.status(commandIDForContract(contractRow.ID)))
	replayed, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.NoError(t, err)
	require.Equal(t, got, replayed)
	raw := store.rows[commandIDForContract(contractRow.ID)].Result
	require.NotContains(t, string(raw), "ReusedIdempotentResult")
}

func TestPointEntitlementIncompleteIDThenExactReplay(t *testing.T) {
	t.Parallel()

	uc, store, contractRow, input, client := pointEntitlementFixture(t, true)
	recognizedAt := contractRow.CreatedAt.Add(2 * time.Minute)
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{RecognizedAt: recognizedAt},
		nil,
	).Once()
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{
			MerchantEntitlementID: "ent-upfront",
			RecognizedAt:          recognizedAt,
		},
		nil,
	).Once()

	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.Error(t, err)
	require.NotEqual(t, repo.FinancialCommandSucceeded, store.status(commandIDForContract(contractRow.ID)))

	got, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.NoError(t, err)
	require.Equal(t, "ent-upfront", got.MerchantEntitlementID)
}

func TestPointEntitlementRejectsRecognitionPredatingContract(t *testing.T) {
	t.Parallel()

	uc, store, contractRow, input, client := pointEntitlementFixture(t, false)
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{
			MerchantEntitlementID: "ent-early",
			RecognizedAt:          contractRow.CreatedAt.Add(-time.Second),
		},
		nil,
	).Once()

	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.Error(t, err)
	require.NotEqual(t, repo.FinancialCommandSucceeded, store.status(commandIDForContract(contractRow.ID)))
}

func TestPointEntitlementRejectsInvalidRecognitionTimestamp(t *testing.T) {
	t.Parallel()

	uc, _, contractRow, input, client := pointEntitlementFixture(t, false)
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{},
		extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassAmbiguous,
			fmt.Errorf("invalid recognition timestamp"),
		),
	).Once()

	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.Error(t, err)
}

func TestPointEntitlementPersistsValidResultOnceAndReplaysWithoutRPC(t *testing.T) {
	t.Parallel()

	uc, store, contractRow, input, client := pointEntitlementFixture(t, true)
	recognizedAt := contractRow.CreatedAt.Add(time.Minute)
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{
			MerchantEntitlementID: "ent-once",
			RecognizedAt:          recognizedAt,
		},
		nil,
	).Once()

	first, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.NoError(t, err)
	second, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.NoError(t, err)
	require.Equal(t, first, second)
	require.Equal(t, repo.FinancialCommandSucceeded, store.status(commandIDForContract(contractRow.ID)))
}

func TestPointEntitlementConcurrentRetryAfterIncompleteResponse(t *testing.T) {
	t.Parallel()

	uc, store, contractRow, input, client := pointEntitlementFixture(t, false)
	recognizedAt := contractRow.CreatedAt.Add(time.Minute)
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).RunAndReturn(
		func(context.Context, extcheckoutpayment.RecordMerchantEntitlementInput) (extcheckoutpayment.RecordMerchantEntitlementResult, error) {
			if calls.Add(1) == 1 {
				return extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: "ent-complete"}, nil
			}

			close(started)
			<-release
			return extcheckoutpayment.RecordMerchantEntitlementResult{
				MerchantEntitlementID:  "ent-complete",
				RecognizedAt:           recognizedAt,
				ReusedIdempotentResult: true,
			}, nil
		},
	).Twice()

	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.Error(t, err)
	done := make(chan error, 1)
	go func() {
		_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
		done <- err
	}()
	<-started
	_, err = uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	close(release)
	require.ErrorIs(t, err, commandreceipt.ErrExecutionInProgress)
	require.NoError(t, <-done)
	got, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.NoError(t, err)
	require.Equal(t, "ent-complete", got.MerchantEntitlementID)
	require.EqualValues(t, 2, calls.Load())
	require.Equal(t, repo.FinancialCommandSucceeded, store.status(commandIDForContract(contractRow.ID)))
}

func TestPointEntitlementRecoveryPreservesOriginalCommandIdentity(t *testing.T) {
	t.Parallel()

	uc, _, contractRow, input, client := pointEntitlementFixture(t, true)
	recognizedAt := contractRow.CreatedAt.Add(time.Minute)
	var seen []extcheckoutpayment.RecordMerchantEntitlementInput
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, testifymock.Anything).RunAndReturn(
		func(_ context.Context, in extcheckoutpayment.RecordMerchantEntitlementInput) (extcheckoutpayment.RecordMerchantEntitlementResult, error) {
			seen = append(seen, in)
			if len(seen) == 1 {
				return extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: "ent-stable"}, nil
			}

			return extcheckoutpayment.RecordMerchantEntitlementResult{
				MerchantEntitlementID: "ent-stable",
				RecognizedAt:          recognizedAt,
			}, nil
		},
	).Twice()

	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.Error(t, err)
	_, err = uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.NoError(t, err)
	require.Len(t, seen, 2)
	require.Equal(t, seen[0], seen[1])
	require.Equal(t, input.SourceID, seen[1].SourceID)
	require.Equal(t, input.CollectedCashAmountMinor, seen[1].CollectedCashAmountMinor)
	require.Equal(t, input.ReceivableAmountMinor, seen[1].ReceivableAmountMinor)
	require.Equal(t, input.MerchantPayableAmountMinor, seen[1].MerchantPayableAmountMinor)
	require.Equal(t, input.SettlementDestination, seen[1].SettlementDestination)
}

func TestPointEntitlementConflictingPartialEvidence(t *testing.T) {
	t.Parallel()
	uc, store, contractRow, input, client := pointEntitlementFixture(t, false)
	recognizedAt := contractRow.CreatedAt.Add(time.Minute)
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: "ent-original"}, nil,
	).Once()
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: "ent-conflict", RecognizedAt: recognizedAt}, nil,
	).Once()
	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.Error(t, err)
	_, err = uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input, true)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	row := store.rows[commandIDForContract(contractRow.ID)]
	require.NotEqual(t, repo.FinancialCommandSucceeded, row.Status)
	require.Empty(t, row.Result)
	require.JSONEq(t, `{"merchant_entitlement_id":"ent-original"}`, string(row.Evidence))
	require.Contains(t, string(row.ConflictEvidence), "ent-conflict")
}

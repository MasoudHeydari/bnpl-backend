package contractuc

import (
	"context"
	"encoding/json"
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

func (s *entitlementExecStore) ListRecoverableCheckoutSepExecutions(context.Context, repo.Tx, time.Time, int, int) ([]repo.FinancialCommandExecution, error) {
	return nil, fmt.Errorf("checkout command recovery requires the PostgreSQL attempt-attachment fixture")
}

func (s *entitlementExecStore) ReadCheckoutSepAdmissionExecutions(ctx context.Context, _ repo.Conn, predecessor model.PaymentAttemptID) ([]repo.FinancialCommandExecution, error) {
	return s.ListCheckoutSepAdmissionExecutions(ctx, nil, predecessor)
}

func (s *entitlementExecStore) ListCheckoutSepAdmissionExecutions(_ context.Context, _ repo.Tx, predecessor model.PaymentAttemptID) ([]repo.FinancialCommandExecution, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var rows []repo.FinancialCommandExecution
	for _, row := range s.rows {
		if row.Operation != commandreceipt.CheckoutSepRetryAdmissionOperation {
			continue
		}
		var intent commandreceipt.CheckoutSepRetryIntent
		if err := json.Unmarshal(row.ImmutableInput, &intent); err != nil {
			return nil, err
		}
		if intent.PredecessorID == predecessor {
			rows = append(rows, row)
		}
	}
	return rows, nil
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

type pointEntitlementFenceQueries struct {
	repo.CheckoutSessionTxQueryer
	*mock.CheckoutSessionPointTxQueryer
	lockErr error
}

func (q *pointEntitlementFenceQueries) LockPointRetrySource(_ context.Context, _ model.PointCheckoutFinancialConfirmation, allowProcessing bool) error {
	if !allowProcessing {
		return fmt.Errorf("expected confirmation processing fence")
	}
	return q.lockErr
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
		Status:                 model.PaymentPendingContractStatus,
		ExpiresAt:              now.Add(time.Hour),
		DecisionID:             model.DecisionID(uuid.New()),
		CustomerID:             model.CustomerID(uuid.New()),
		MerchantProfileID:      model.MerchantProfileID(uuid.New()),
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
	contractRepository := mock.NewContract(t)
	contractQuery := mock.NewContractTxQueryer(t)
	contractRepository.EXPECT().Tx(testifymock.Anything).Return(contractQuery).Maybe()
	contractQuery.EXPECT().LockByID(testifymock.Anything, contractRow.ID).Return(contractRow, nil).Maybe()
	sessionRepository := mock.NewCheckoutSession(t)
	sessionQuery := mock.NewCheckoutSessionPointTxQueryer(t)
	claim := model.PointCheckoutFinancialConfirmation{
		Source:             model.PointCheckoutSource{SessionID: sessionID, CustomerID: contractRow.CustomerID, MerchantProfileID: contractRow.MerchantProfileID},
		ContractID:         contractRow.ID,
		DecisionID:         contractRow.DecisionID,
		ActivationRevision: 1,
		ClaimedAt:          now,
		Destination:        destination,
	}
	sessionQuery.EXPECT().ReadPointFinancialConfirmationByContract(testifymock.Anything, contractRow.ID).Return(claim, nil).Maybe()
	sessionRepository.EXPECT().Tx(testifymock.Anything).Return(&pointEntitlementFenceQueries{CheckoutSessionPointTxQueryer: sessionQuery}).Maybe()
	uc := &UseCase{
		contract:              contractRepository,
		checkoutSession:       sessionRepository,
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
	recognizedAt := contractRow.CreatedAt.Add(time.Minute + 123*time.Nanosecond)
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.MustParse("11f382b1-46e6-54ba-9ad5-3bdfffe910e7"))},
		nil,
	).Once()
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{
			MerchantEntitlementID:  model.ExternalMerchantEntitlementID(uuid.MustParse("11f382b1-46e6-54ba-9ad5-3bdfffe910e7")),
			RecognizedAt:           recognizedAt,
			ReusedIdempotentResult: true,
		},
		nil,
	).Once()

	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.Error(t, err)
	require.NotEqual(t, repo.FinancialCommandSucceeded, store.status(commandIDForContract(contractRow.ID)))
	require.JSONEq(t, `{"merchant_entitlement_id":"11f382b1-46e6-54ba-9ad5-3bdfffe910e7"}`, string(store.rows[commandIDForContract(contractRow.ID)].Evidence))

	got, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.NoError(t, err)
	require.Equal(t, model.ExternalMerchantEntitlementID(uuid.MustParse("11f382b1-46e6-54ba-9ad5-3bdfffe910e7")), got.MerchantEntitlementID)
	require.True(t, recognizedAt.Equal(got.RecognizedAt))
	require.Equal(t, repo.FinancialCommandSucceeded, store.status(commandIDForContract(contractRow.ID)))
	replayed, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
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
			MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.MustParse("c062e5e2-3782-5efc-9cf9-1a1514d6a8cd")),
			RecognizedAt:          recognizedAt,
		},
		nil,
	).Once()

	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.Error(t, err)
	require.NotEqual(t, repo.FinancialCommandSucceeded, store.status(commandIDForContract(contractRow.ID)))
	require.Empty(t, store.rows[commandIDForContract(contractRow.ID)].Evidence)

	got, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.NoError(t, err)
	require.Equal(t, model.ExternalMerchantEntitlementID(uuid.MustParse("c062e5e2-3782-5efc-9cf9-1a1514d6a8cd")), got.MerchantEntitlementID)
}

func TestPointEntitlementRejectsRecognitionPredatingContract(t *testing.T) {
	t.Parallel()

	uc, store, contractRow, input, client := pointEntitlementFixture(t, false)
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{
			MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.MustParse("02c84cf8-a1e3-5ca1-a808-0fe22d2d0138")),
			RecognizedAt:          contractRow.CreatedAt.Add(-time.Second),
		},
		nil,
	).Once()

	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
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

	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.Error(t, err)
}

func TestPointEntitlementPersistsValidResultOnceAndReplaysWithoutRPC(t *testing.T) {
	t.Parallel()

	uc, store, contractRow, input, client := pointEntitlementFixture(t, true)
	recognizedAt := contractRow.CreatedAt.Add(time.Minute)
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{
			MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.MustParse("b37466c7-aaa0-5231-990a-7f49a85d25a8")),
			RecognizedAt:          recognizedAt,
		},
		nil,
	).Once()

	first, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.NoError(t, err)
	second, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.NoError(t, err)
	require.Equal(t, first, second)
	require.Equal(t, repo.FinancialCommandSucceeded, store.status(commandIDForContract(contractRow.ID)))
}

func TestNonPointEntitlementUsesDurableExecution(t *testing.T) {
	t.Parallel()
	for _, upfront := range []bool{false, true} {
		t.Run(fmt.Sprint("upfront_", upfront), func(t *testing.T) {
			uc, store, contractRow, input, client := pointEntitlementFixture(t, upfront)
			contractRow.PointCheckoutSessionID = nil
			valid := extcheckoutpayment.RecordMerchantEntitlementResult{
				MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.New()),
				RecognizedAt:          contractRow.CreatedAt.Add(time.Minute),
			}
			client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(valid, nil).Once()
			first, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
			require.NoError(t, err)
			require.Equal(t, valid, first)
			require.Equal(t, repo.FinancialCommandSucceeded, store.status(commandIDForContract(contractRow.ID)))
			replay, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
			require.NoError(t, err)
			require.Equal(t, first, replay)
		})
	}
}

func TestNonPointEntitlementMissingRecognitionPreservesPartialEvidence(t *testing.T) {
	t.Parallel()
	for _, upfront := range []bool{false, true} {
		t.Run(fmt.Sprint("upfront_", upfront), func(t *testing.T) {
			uc, store, contractRow, input, client := pointEntitlementFixture(t, upfront)
			contractRow.PointCheckoutSessionID = nil
			valid := extcheckoutpayment.RecordMerchantEntitlementResult{
				MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.New()),
				RecognizedAt:          contractRow.CreatedAt.Add(time.Minute),
			}
			partial := valid
			partial.RecognizedAt = time.Time{}
			client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(partial, nil).Once()
			client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(valid, nil).Once()
			_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
			require.Error(t, err)
			require.NotEqual(t, repo.FinancialCommandSucceeded, store.status(commandIDForContract(contractRow.ID)))
			changed := input
			changed.MerchantPayableAmountMinor++
			_, err = uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, changed)
			require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
			replay, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
			require.NoError(t, err)
			require.Equal(t, valid, replay)
		})
	}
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
				return extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.MustParse("11f382b1-46e6-54ba-9ad5-3bdfffe910e7"))}, nil
			}

			close(started)
			<-release
			return extcheckoutpayment.RecordMerchantEntitlementResult{
				MerchantEntitlementID:  model.ExternalMerchantEntitlementID(uuid.MustParse("11f382b1-46e6-54ba-9ad5-3bdfffe910e7")),
				RecognizedAt:           recognizedAt,
				ReusedIdempotentResult: true,
			}, nil
		},
	).Twice()

	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.Error(t, err)
	done := make(chan error, 1)
	go func() {
		_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
		done <- err
	}()
	<-started
	_, err = uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	close(release)
	require.ErrorIs(t, err, commandreceipt.ErrExecutionInProgress)
	require.NoError(t, <-done)
	got, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.NoError(t, err)
	require.Equal(t, model.ExternalMerchantEntitlementID(uuid.MustParse("11f382b1-46e6-54ba-9ad5-3bdfffe910e7")), got.MerchantEntitlementID)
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
				return extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.MustParse("5760fd3b-6212-5ce8-a2c8-4de14e52df6b"))}, nil
			}

			return extcheckoutpayment.RecordMerchantEntitlementResult{
				MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.MustParse("5760fd3b-6212-5ce8-a2c8-4de14e52df6b")),
				RecognizedAt:          recognizedAt,
			}, nil
		},
	).Twice()

	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.Error(t, err)
	_, err = uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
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
		extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.MustParse("d4afee15-f1b6-575d-8267-90f63e979af3"))}, nil,
	).Once()
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.MustParse("6fff56bc-b7a2-5809-8337-5c2d956c3a2b")), RecognizedAt: recognizedAt}, nil,
	).Once()
	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.Error(t, err)
	_, err = uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	row := store.rows[commandIDForContract(contractRow.ID)]
	require.NotEqual(t, repo.FinancialCommandSucceeded, row.Status)
	require.Empty(t, row.Result)
	require.JSONEq(t, `{"merchant_entitlement_id":"d4afee15-f1b6-575d-8267-90f63e979af3"}`, string(row.Evidence))
	require.Contains(t, string(row.ConflictEvidence), "6fff56bc-b7a2-5809-8337-5c2d956c3a2b")
}

func TestPointEntitlementInvalidWireResultThenExactReplay(t *testing.T) {
	t.Parallel()
	uc, store, contractRow, input, client := pointEntitlementFixture(t, true)
	recognizedAt := contractRow.CreatedAt.Add(time.Minute)
	id := model.ExternalMerchantEntitlementID(uuid.MustParse("44be8601-f795-4c07-945e-35a45c1aff3b"))
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{},
		extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassAmbiguous, fmt.Errorf("invalid entitlement UUID")),
	).Once()
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
		extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: id, RecognizedAt: recognizedAt},
		nil,
	).Once()

	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.Error(t, err)
	row := store.rows[commandIDForContract(contractRow.ID)]
	require.Empty(t, row.Evidence)
	require.Empty(t, row.Result)
	require.False(t, row.HasFinancialConflict())
	require.NotEqual(t, repo.FinancialCommandSucceeded, row.Status)

	got, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.NoError(t, err)
	require.Equal(t, id, got.MerchantEntitlementID)
	row = store.rows[commandIDForContract(contractRow.ID)]
	require.Equal(t, repo.FinancialCommandSucceeded, row.Status)
	require.False(t, row.HasFinancialConflict())
}

// seedBoundEntitlementExecution represents a recognition already committed by
// the shared execution path, before a fixture begins testing checkout replay.
func seedBoundEntitlementExecution(t *testing.T, uc *UseCase, contract model.Contract, recognizedAt time.Time) {
	t.Helper()
	id := merchantEntitlementCommandID(contract.ID)
	result, err := json.Marshal(commandreceipt.MerchantEntitlementEvidence{
		MerchantEntitlementID: *contract.FinancialMerchantEntitlementID,
		RecognizedAt:          recognizedAt,
	})
	require.NoError(t, err)
	input, err := json.Marshal(extcheckoutpayment.RecordMerchantEntitlementInput{
		SourceType: financialSourceType, SourceID: contract.ID.String(), SourceVersion: financialSourceVersion(),
	})
	require.NoError(t, err)
	store := uc.financialExecutions.(*entitlementExecStore)
	store.rows[id] = repo.FinancialCommandExecution{
		CommandID: id, Operation: merchantEntitlementOperation,
		Status: repo.FinancialCommandSucceeded, Result: result, ImmutableInput: input,
	}
}

func TestEntitlementRecognitionConflictingNanosecondsAreNotCollapsed(t *testing.T) {
	uc, _, contractRow, input, client := pointEntitlementFixture(t, false)
	id := model.ExternalMerchantEntitlementID(uuid.New())
	first := contractRow.CreatedAt.Add(time.Minute + 123*time.Nanosecond)
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: id, RecognizedAt: first}, context.DeadlineExceeded).Once()
	_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.Error(t, err)
	client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: id, RecognizedAt: first.Add(time.Nanosecond)}, nil).Once()
	_, err = uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
	require.ErrorIs(t, err, commandreceipt.ErrFinancialEvidenceConflict)
}

func (m *entitlementExecStore) ListCollectionSepExecutions(context.Context, repo.Tx, uuid.UUID) ([]repo.FinancialCommandExecution, error) {
	return nil, nil
}

func (m *entitlementExecStore) ListRecoverableCollectionSepExecutions(context.Context, repo.Tx, time.Time, int, int) ([]repo.FinancialCommandExecution, error) {
	return nil, nil
}

func TestPointEntitlementFirstDispatchSuspensionFence(t *testing.T) {
	t.Parallel()

	t.Run("new dispatch denied without FC call", func(t *testing.T) {
		uc, store, contractRow, input, _ := pointEntitlementFixture(t, false)
		queries := uc.checkoutSession.Tx(entitlementExecTx{}).(*pointEntitlementFenceQueries)
		queries.lockErr = cerr.Conflict(model.ErrAdministrativePointSuspension)

		_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
		require.True(t, cerr.IsCode(err, cerr.CodeConflict))
		row := store.rows[commandIDForContract(contractRow.ID)]
		require.Empty(t, row.DispatchTokens)
		require.Empty(t, row.Result)
	})

	t.Run("previously dispatched exact command recovers after suspension", func(t *testing.T) {
		uc, store, contractRow, input, client := pointEntitlementFixture(t, false)
		id := model.ExternalMerchantEntitlementID(uuid.New())
		at := contractRow.CreatedAt.Add(time.Minute)
		client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
			extcheckoutpayment.RecordMerchantEntitlementResult{}, context.DeadlineExceeded,
		).Once()
		_, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
		require.Error(t, err)
		require.NotEmpty(t, store.rows[commandIDForContract(contractRow.ID)].DispatchTokens)

		queries := uc.checkoutSession.Tx(entitlementExecTx{}).(*pointEntitlementFenceQueries)
		queries.lockErr = cerr.Conflict(model.ErrAdministrativePointSuspension)
		client.EXPECT().RecordMerchantEntitlement(testifymock.Anything, input).Return(
			extcheckoutpayment.RecordMerchantEntitlementResult{MerchantEntitlementID: id, RecognizedAt: at}, nil,
		).Once()
		result, err := uc.recordMerchantEntitlementWithFinancialCore(t.Context(), contractRow, input)
		require.NoError(t, err)
		require.Equal(t, id, result.MerchantEntitlementID)
		require.Equal(t, repo.FinancialCommandSucceeded, store.rows[commandIDForContract(contractRow.ID)].Status)
	})
}

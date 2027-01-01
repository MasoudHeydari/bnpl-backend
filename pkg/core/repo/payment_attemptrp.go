package repo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
)

// InstallmentPaymentHistoryRow is a read projection, not a PaymentAttempt.
// Collection IDs and settlement IDs refer only to durable local BNPL records.
type InstallmentPaymentHistoryRow struct {
	ID            uuid.UUID                         `db:"id"`
	RecordType    model.PaymentHistoryRecordType    `db:"record_type"`
	CollectionID  *uuid.UUID                        `db:"collection_id"`
	ReceiptID     *uuid.UUID                        `db:"receipt_id"`
	ContractID    model.ContractID                  `db:"contract_id"`
	InstallmentID model.InstallmentID               `db:"installment_id"`
	AmountMinor   uint64                            `db:"amount_minor"`
	Currency      model.Currency                    `db:"currency"`
	Purpose       model.FinancialCorePaymentPurpose `db:"purpose"`
	State         model.PaymentAttemptState         `db:"state"`
	CompletedAt   *time.Time                        `db:"completed_at"`
	CreatedAt     time.Time                         `db:"created_at"`
}

// PaymentAttemptQueryer defines read-only payment attempt and history operations.
type PaymentAttemptQueryer interface {
	// GetByContractIDAndPurposeWithItems returns the payment attempt for a contract purpose.
	GetByContractIDAndPurposeWithItems(
		ctx context.Context,
		contractID model.ContractID,
		purpose model.FinancialCorePaymentPurpose,
	) (model.PaymentAttempt, error)

	// HasCheckoutPositiveEvidence reports whether any attempt on the exact
	// stable checkout debt has positive or committed accounting evidence.
	HasCheckoutPositiveEvidence(ctx context.Context, id model.PaymentAttemptID) (bool, error)

	// GetByInstallmentIDAndIdempotencyKey returns a payment attempt by installment and key.
	GetByInstallmentIDAndIdempotencyKey(
		ctx context.Context,
		installmentID model.InstallmentID,
		idempotencyKey string,
	) (model.PaymentAttempt, error)

	// GetByFinancialPaymentIntentID returns a payment attempt by Financial Core intent id.
	GetByFinancialPaymentIntentID(
		ctx context.Context,
		financialPaymentIntentID string,
	) (model.PaymentAttempt, error)

	// ListFinalizedInstallmentPaymentsByCustomerID returns finalized installment
	// payment attempts and committed Collection allocations owned by the customer,
	// newest first (created_at DESC, id DESC). Pending Collection claims never
	// appear as successful history. No provider identifiers are exposed.
	ListFinalizedInstallmentPaymentsByCustomerID(
		ctx context.Context,
		customerID model.CustomerID,
		page pagination.KeysetRequest,
	) ([]InstallmentPaymentHistoryRow, error)

	// ListInstallmentIDsWithUnresolvedRepayment returns the subset of
	// installmentIDs owned by customerID that have an unresolved payment attempt
	// or an active Collection claim. Definitive payment failures do not block.
	//
	// An empty installmentIDs input returns an empty result. Ownership is
	// enforced by joining installments.customer_id so callers cannot observe
	// another customer's pending state.
	ListInstallmentIDsWithUnresolvedRepayment(
		ctx context.Context,
		customerID model.CustomerID,
		installmentIDs []model.InstallmentID,
	) ([]model.InstallmentID, error)
}

// PaymentAttemptConnQueryer exposes payment attempt operations on a connection.
type PaymentAttemptConnQueryer interface {
	// PaymentAttemptQueryer provides shared payment attempt query operations.
	PaymentAttemptQueryer
}

// PaymentAttemptTxQueryer exposes transaction-scoped payment attempt operations.
type PaymentAttemptTxQueryer interface {
	ListContractsWithBlockingAttempts(ctx context.Context, ids []model.ContractID) ([]model.ContractID, error)

	// PaymentAttemptQueryer provides shared payment attempt query operations.
	PaymentAttemptQueryer

	// GetByIDWithItems returns a payment attempt and its immutable item snapshot without locking.
	GetByIDWithItems(ctx context.Context, id model.PaymentAttemptID) (model.PaymentAttempt, error)

	// LockByID returns and locks a payment attempt row for update.
	LockByID(ctx context.Context, id model.PaymentAttemptID) (model.PaymentAttempt, error)

	// LockByIDWithItems returns and locks a payment attempt with its snapshotted items.
	LockByIDWithItems(ctx context.Context, id model.PaymentAttemptID) (model.PaymentAttempt, error)

	// GetByFinancialPaymentIntentIDWithItems returns a payment attempt and items by intent id.
	GetByFinancialPaymentIntentIDWithItems(
		ctx context.Context,
		financialPaymentIntentID string,
	) (model.PaymentAttempt, error)

	// GetByInstallmentIDAndIdempotencyKeyWithItems returns a payment attempt and items by idempotency key.
	GetByInstallmentIDAndIdempotencyKeyWithItems(
		ctx context.Context,
		installmentID model.InstallmentID,
		idempotencyKey string,
	) (model.PaymentAttempt, error)

	// Create stores a payment attempt row inside the current transaction.
	Create(
		ctx context.Context,
		contractID model.ContractID,
		installmentID model.InstallmentID,
		amountMinor uint64,
		currency model.Currency,
		state model.PaymentAttemptState,
		channel model.PaymentChannel,
		idempotencyKey string,
		requestFingerprint string,
		createdAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// CreateWithItems stores a payment attempt and its snapshotted obligation items atomically.
	CreateWithItems(
		ctx context.Context,
		contractID model.ContractID,
		installmentID model.InstallmentID,
		amountMinor uint64,
		currency model.Currency,
		state model.PaymentAttemptState,
		channel model.PaymentChannel,
		idempotencyKey string,
		requestFingerprint string,
		items []model.PaymentAttemptItem,
		createdAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// CreateCheckoutWithItems stores a checkout-first-installment attempt and request context.
	CreateCheckoutWithItems(
		ctx context.Context,
		contractID model.ContractID,
		installmentID model.InstallmentID,
		amountMinor uint64,
		currency model.Currency,
		channel model.PaymentChannel,
		idempotencyKey string,
		requestFingerprint string,
		tenantID string,
		contextID string,
		providerCode *string,
		successReturnURL string,
		failureReturnURL string,
		cancelReturnURL string,
		items []model.PaymentAttemptItem,
		retryOf *model.PaymentAttemptID,
		createdAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// CloseCheckoutSepPredecessor binds the authoritative admission to the
	// exact old attempt; the financial outcome and historical handles remain.
	CloseCheckoutSepPredecessor(
		ctx context.Context,
		id model.PaymentAttemptID,
		admissionCommandID uuid.UUID,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// CreateSepReplacementWithItems copies the exact closed predecessor's
	// economic snapshot and obligation under its one verified admission.
	CreateSepReplacementWithItems(
		ctx context.Context,
		predecessorID model.PaymentAttemptID,
		admissionCommandID uuid.UUID,
		idempotencyKey string,
		createdAt time.Time,
	) (model.PaymentAttempt, error)

	// BindCollectionObligationIfAbsent stores the prepared Financial Core collection obligation id without allowing a conflicting overwrite.
	BindCollectionObligationIfAbsent(
		ctx context.Context,
		id model.PaymentAttemptID,
		collectionObligationID string,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// BindFinancialRequestContextIfAbsent stores the Financial Core scope/provider/return-url context for retries and authoritative status lookups.
	BindFinancialRequestContextIfAbsent(
		ctx context.Context,
		id model.PaymentAttemptID,
		tenantID string,
		contextID string,
		providerCode *string,
		successReturnURL string,
		failureReturnURL string,
		cancelReturnURL string,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// MarkSubmitted persists Financial Core session identifiers and submitted state.
	MarkSubmitted(
		ctx context.Context,
		id model.PaymentAttemptID,
		financialPaymentIntentID string,
		financialPaymentSessionID string,
		paymentURL *string,
		financialPaymentExpiresAt *time.Time,
		submittedAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// MarkSucceeded transitions a submitted attempt to succeeded.
	MarkSucceeded(
		ctx context.Context,
		id model.PaymentAttemptID,
		financialPaymentAttemptID *string,
		financialPaidAt time.Time,
		appliedAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// EnrichFinancialPaymentIdentityIfAbsent fills missing Financial Core payment identity fields.
	EnrichFinancialPaymentIdentityIfAbsent(
		ctx context.Context,
		id model.PaymentAttemptID,
		financialPaymentIntentID string,
		financialPaymentSessionID *string,
		financialPaymentAttemptID *string,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// EnrichFinancialPaymentSessionIfAbsent fills missing Financial Core session metadata without changing state.
	EnrichFinancialPaymentSessionIfAbsent(
		ctx context.Context,
		id model.PaymentAttemptID,
		financialPaymentIntentID string,
		financialPaymentSessionID string,
		financialPaymentAttemptID *string,
		paymentURL string,
		financialPaymentExpiresAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// MarkFailed transitions a submitted attempt to failed.
	MarkFailed(
		ctx context.Context,
		id model.PaymentAttemptID,
		failureCode string,
		failedAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// MarkCanceled transitions a submitted attempt to canceled.
	MarkCanceled(
		ctx context.Context,
		id model.PaymentAttemptID,
		failureCode *string,
		canceledAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// MarkReconciliationRequired transitions an attempt to reconciliation_required.
	MarkReconciliationRequired(
		ctx context.Context,
		id model.PaymentAttemptID,
		reason model.PaymentReconciliationReason,
		financialPaymentAttemptID *string,
		financialPaidAt *time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// RecordCheckoutPositiveEvidence retains a trusted positive observation
	// without marking money accounted or any technical attempt resolved.
	RecordCheckoutPositiveEvidence(ctx context.Context, id model.PaymentAttemptID, observedAt time.Time) error

	// BindCheckoutAccountingReceipt records primary committed FC evidence on
	// the actual attempt without yet declaring an economic application.
	BindCheckoutAccountingReceipt(ctx context.Context, id model.PaymentAttemptID, receiptID uuid.UUID, accountedAt, updatedAt time.Time) (model.PaymentAttempt, error)

	// RecordTerminalCheckoutSuccessEvidence preserves the first authoritative paid
	// timestamp on an unsuccessful terminal checkout attempt for reconciliation.
	// It must never reopen the attempt or mark a payment as locally applied.
	RecordTerminalCheckoutSuccessEvidence(ctx context.Context, id model.PaymentAttemptID, paidAt, updatedAt time.Time) error

	// IncrementFinancialSessionCreateAttemptCount reserves one sync CreateCheckoutPayment
	// attempt while the payment attempt remains created and under the configured budget.
	IncrementFinancialSessionCreateAttemptCount(
		ctx context.Context,
		id model.PaymentAttemptID,
		maxAttempts int,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// ReserveCheckoutFinancialSessionCreate binds the exact checkout request
	// and reserves one legacy synchronous Create in the same write.
	ReserveCheckoutFinancialSessionCreate(
		ctx context.Context,
		id model.PaymentAttemptID,
		request json.RawMessage,
		maxAttempts int,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// ClaimExpiredSubmittedForReconciliation claims and transitions expired submitted attempts.
	ClaimExpiredSubmittedForReconciliation(
		ctx context.Context,
		now time.Time,
		expiryGrace time.Duration,
		reason model.PaymentReconciliationReason,
		requestedAt time.Time,
		nextReconciliationAt time.Time,
		updatedAt time.Time,
		limit int,
	) ([]model.PaymentAttempt, error)

	// ClaimDueReconciliationRequired claims due reconciliation_required attempts for retry.
	ClaimDueReconciliationRequired(
		ctx context.Context,
		now time.Time,
		claimLeaseUntil time.Time,
		updatedAt time.Time,
		limit int,
	) ([]model.PaymentAttempt, error)

	// RecordReconciliationRequest records a successfully queued reconciliation request
	// and advances retry metadata in the same transaction as the outbox insert.
	RecordReconciliationRequest(
		ctx context.Context,
		id model.PaymentAttemptID,
		previousAttemptCount int,
		requestedAt time.Time,
		nextReconciliationAt time.Time,
		lastError *string,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// MarkSubmittedFromReconciliationRequired transitions reconciliation_required to submitted.
	MarkSubmittedFromReconciliationRequired(
		ctx context.Context,
		id model.PaymentAttemptID,
		financialPaymentIntentID string,
		financialPaymentSessionID string,
		paymentURL *string,
		financialPaymentExpiresAt *time.Time,
		submittedAt time.Time,
		resolvedAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// MarkSucceededFromReconciliationRequired transitions reconciliation_required to succeeded.
	MarkSucceededFromReconciliationRequired(
		ctx context.Context,
		id model.PaymentAttemptID,
		financialPaymentAttemptID *string,
		financialPaidAt time.Time,
		appliedAt time.Time,
		resolvedAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// MarkFailedFromReconciliationRequired transitions reconciliation_required to failed.
	MarkFailedFromReconciliationRequired(
		ctx context.Context,
		id model.PaymentAttemptID,
		failureCode string,
		failedAt time.Time,
		resolvedAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// MarkCanceledFromReconciliationRequired transitions reconciliation_required to canceled.
	MarkCanceledFromReconciliationRequired(
		ctx context.Context,
		id model.PaymentAttemptID,
		failureCode *string,
		canceledAt time.Time,
		resolvedAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// MarkManualReviewRequired stops automatic reconciliation after retry exhaustion or a permanent local inconsistency.
	MarkManualReviewRequired(
		ctx context.Context,
		id model.PaymentAttemptID,
		lastError string,
		requiredAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// ScheduleReconciliationRetry updates retry metadata for reconciliation_required attempts.
	ScheduleReconciliationRetry(
		ctx context.Context,
		id model.PaymentAttemptID,
		nextReconciliationAt time.Time,
		lastError *string,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// ClearNextReconciliationAt stops ClaimDueReconciliationRequired from
	// reclaiming an attempt while leaving state and financial uncertainty intact.
	ClearNextReconciliationAt(
		ctx context.Context,
		id model.PaymentAttemptID,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// MarkCanceledFromCreated transitions created to canceled.
	MarkCanceledFromCreated(
		ctx context.Context,
		id model.PaymentAttemptID,
		failureCode string,
		canceledAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// CancelSessionCreationRetryExhausted locally cancels an installment
	// repayment PaymentAttempt after MaxFinancialSessionCreateAttempts failed
	// CreateCheckoutPayment invocations. financial_outcome_resolved stays false.
	// Does not invent FC cancellation and refuses to overwrite submitted/succeeded.
	CancelSessionCreationRetryExhausted(
		ctx context.Context,
		id model.PaymentAttemptID,
		expectedState model.PaymentAttemptState,
		canceledAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// ClearFinancialSessionCreateLease releases an owned creation reservation
	// after a synchronous CreateCheckoutPayment invocation returns without
	// submitting. Owner token must match.
	ClearFinancialSessionCreateLease(
		ctx context.Context,
		id model.PaymentAttemptID,
		leaseToken uuid.UUID,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// ResolveAuthoritativeCancellationOnLocalCancel marks a locally canceled,
	// financially unresolved attempt as authoritatively canceled by Financial Core
	// without inventing a new PaymentAttempt state.
	ResolveAuthoritativeCancellationOnLocalCancel(
		ctx context.Context,
		id model.PaymentAttemptID,
		failureCode *string,
		canceledAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// ClaimCandidatesForSessionCreationExpiration locks eligible installment
	// repayment attempts for local session-creation expiration. Callers must
	// revalidate domain eligibility and transition rules before MarkExpired
	// or CancelSessionCreationRetryExhausted.
	ClaimCandidatesForSessionCreationExpiration(
		ctx context.Context,
		now time.Time,
		safetyAfterLease time.Duration,
		limit int,
	) ([]model.PaymentAttempt, error)

	// MarkExpired transitions an eligible attempt to expired without resolving
	// the financial outcome or inventing an FC cancellation/failure.
	MarkExpired(
		ctx context.Context,
		id model.PaymentAttemptID,
		expectedState model.PaymentAttemptState,
		expiredAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// MarkSubmittedFromExpired records a still-usable recovered FC session after
	// local expiration. Does not reopen CreateCheckoutPayment for new attempts.
	MarkSubmittedFromExpired(
		ctx context.Context,
		id model.PaymentAttemptID,
		financialPaymentIntentID string,
		financialPaymentSessionID string,
		paymentURL *string,
		financialPaymentExpiresAt *time.Time,
		submittedAt time.Time,
		updatedAt time.Time,
	) (model.PaymentAttempt, error)

	// HasBlockingAttemptForContract reports whether the contract has a blocking payment attempt.
	HasBlockingAttemptForContract(ctx context.Context, contractID model.ContractID) (bool, error)

	// LockAllByContractID locks every payment attempt for a contract in id order.
	LockAllByContractID(ctx context.Context, contractID model.ContractID) ([]model.PaymentAttempt, error)
}

// PaymentAttempt persists local BNPL repayment orchestration records.
type PaymentAttempt interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) PaymentAttemptConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) PaymentAttemptTxQueryer
}

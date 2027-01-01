package repo

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
)

// ContractQueryer defines read-only contract operations.
type ContractQueryer interface {
	// GetByCheckoutPaymentIDAndCustomerID resolves a logical checkout payment
	// only in the authenticated customer's contract scope.
	GetByCheckoutPaymentIDAndCustomerID(ctx context.Context, id uuid.UUID, customerID model.CustomerID) (model.Contract, error)

	// GetByID returns a contract by id.
	GetByID(ctx context.Context, id model.ContractID) (model.Contract, error)

	// GetByIDAndCustomerID returns a contract by id owned by the customer profile.
	//
	// Missing contracts and contracts owned by another customer both map to
	// ResourceNotFound so callers cannot distinguish unauthorized ownership.
	GetByIDAndCustomerID(
		ctx context.Context,
		id model.ContractID,
		customerID model.CustomerID,
	) (model.Contract, error)

	// GetByDecisionID returns a contract by decision id.
	GetByDecisionID(ctx context.Context, decisionID model.DecisionID) (model.Contract, error)

	// GetByCheckoutKey returns a contract by canonical checkout key.
	GetByCheckoutKey(ctx context.Context, checkoutKey string) (model.Contract, error)

	// GetPaymentPendingByCreditAccountID returns the single in-flight checkout contract for a credit account.
	GetPaymentPendingByCreditAccountID(ctx context.Context, creditAccountID model.CreditAccountID) (model.Contract, error)

	// ListActiveByCustomerID returns current contracts (active or canceling) for a
	// customer profile ordered by created_at DESC, id DESC using keyset pagination.
	//
	// An empty result is not an error.
	ListActiveByCustomerID(
		ctx context.Context,
		customerID model.CustomerID,
		page pagination.KeysetRequest,
	) ([]model.Contract, error)

	// ListSalesByMerchantProfileID returns successful historical sales for a merchant
	// profile (contracts.merchant_profile_id = merchant_profiles.id) ordered by
	// created_at DESC, id DESC using keyset pagination, with one lookahead row.
	//
	// When purchaseChannel is non-empty, only contracts with that trusted channel are returned.
	// An empty result is not an error.
	ListSalesByMerchantProfileID(
		ctx context.Context,
		merchantProfileID model.MerchantProfileID,
		scope model.MerchantOutletScope,
		purchaseChannel model.PurchaseChannel,
		receiptID *model.ContractID,
		page pagination.KeysetRequest,
	) ([]model.MerchantSale, error)

	// ListSalesByMerchantProfileIDOffset returns one page of successful historical sales
	// for a merchant profile ordered by created_at DESC, id DESC using
	// page/limit offset pagination.
	//
	// When purchaseChannel is non-empty, only contracts with that trusted channel are returned.
	// An empty result is not an error.
	ListSalesByMerchantProfileIDOffset(
		ctx context.Context,
		merchantProfileID model.MerchantProfileID,
		scope model.MerchantOutletScope,
		purchaseChannel model.PurchaseChannel,
		receiptID *model.ContractID,
		page pagination.OffsetRequest,
	) ([]model.MerchantSale, error)

	// CountSalesByMerchantProfileID counts how many successful historical sales belong
	// to the merchant profile. Used to build offset pagination totals.
	//
	// When purchaseChannel is non-empty, only contracts with that trusted channel are counted.
	CountSalesByMerchantProfileID(
		ctx context.Context,
		merchantProfileID model.MerchantProfileID,
		scope model.MerchantOutletScope,
		purchaseChannel model.PurchaseChannel,
		receiptID *model.ContractID,
	) (int64, error)
}

// ContractConnQueryer exposes contract operations on a connection.
type ContractConnQueryer interface {

	// GetByIDs loads the exact requested identifiers in one read.
	GetByIDs(ctx context.Context, ids []model.ContractID) ([]model.Contract, error)

	// ContractQueryer provides shared contract query operations.
	ContractQueryer
}

// ContractTxQueryer exposes transaction-scoped contract operations.
type ContractTxQueryer interface {
	MarkCollectionContractsCompleted(ctx context.Context, ids []model.ContractID, completedAt, updatedAt time.Time) error

	// ReduceCollectionPrincipal applies the aggregated principal for each locked contract.
	ReduceCollectionPrincipal(ctx context.Context, postings []CollectionInstallmentPosting, updatedAt time.Time) ([]model.Contract, error)

	// LockByIDs locks the exact requested rows in ascending identifier order.
	LockByIDs(ctx context.Context, ids []model.ContractID) ([]model.Contract, error)

	// ContractQueryer provides shared contract query operations.
	ContractQueryer

	// GetPaymentPendingByCreditOwnerID returns one payment_pending contract for
	// the legal person. Diagnostic only after uniqueness conflicts; it does not
	// authorize cross-account access to the returned contract.
	GetPaymentPendingByCreditOwnerID(ctx context.Context, ownerID model.CreditOwnerID) (model.Contract, error)

	// LockByID returns and locks a contract row for update.
	LockByID(ctx context.Context, id model.ContractID) (model.Contract, error)

	// LockByDecisionID returns and locks a contract row by decision id for update.
	LockByDecisionID(ctx context.Context, decisionID model.DecisionID) (model.Contract, error)

	// Create stores a contract row inside the current transaction.
	Create(
		ctx context.Context,
		decisionID model.DecisionID,
		checkoutKey string,
		customerID model.CustomerID,
		creditAccountID model.CreditAccountID,
		merchantProfileID model.MerchantProfileID,
		merchantOutletID *model.MerchantOutletID,
		purchaseChannel model.PurchaseChannel,
		creditKind model.CreditKind,
		financingPlanVersionID model.FinancingPlanVersionID,
		financingPlanCode string,
		agreementFreeze model.CheckoutAgreementFreeze,
		currency model.Currency,
		requestedAmountMinor uint64,
		approvedFinancedAmountMinor uint64,
		upfrontAmountMinor uint64,
		installmentCount int,
		payableNowAmountMinor uint64,
		remainingPrincipalAmountMinor uint64,
		status model.ContractStatus,
		expiresAt time.Time,
		createdAt time.Time,
		updatedAt time.Time,
	) (model.Contract, bool, error)

	// BindSuccessfulCheckoutPaymentIdentity replaces stale checkout session identifiers with
	// the Financial Core identity that is about to activate the contract. The transaction
	// rolls this update back if activation does not complete.
	BindSuccessfulCheckoutPaymentIdentity(
		ctx context.Context,
		contractID model.ContractID,
		invoiceID string,
		paymentIntentID string,
		paymentSessionID string,
		financialPaymentAttemptID *string,
		updatedAt time.Time,
	) (model.Contract, error)

	// BindMerchantEntitlementIfAbsent stores the Financial Core merchant entitlement id without allowing a conflicting overwrite.
	BindMerchantEntitlementIfAbsent(
		ctx context.Context,
		id model.ContractID,
		merchantEntitlementID model.ExternalMerchantEntitlementID,
		updatedAt time.Time,
	) (model.Contract, error)

	// BindReceivableIfAbsent stores the Financial Core receivable id without allowing a conflicting overwrite.
	BindReceivableIfAbsent(
		ctx context.Context,
		id model.ContractID,
		receivableID string,
		updatedAt time.Time,
	) (model.Contract, error)

	// MarkActive transitions a pre-activation contract to active when the governing checkout policy activation condition is satisfied.
	//
	// successfulFinancialPaymentAttemptID records the final Financial Core provider attempt
	// that settled the checkout payment as optional audit metadata; nil is stored as NULL.
	MarkActive(
		ctx context.Context,
		id model.ContractID,
		paymentReference *string,
		paymentID *model.PaymentAttemptID,
		successfulFinancialPaymentAttemptID *string,
		remainingPrincipalAmountMinor uint64,
		activatedAt time.Time,
		updatedAt time.Time,
	) (model.Contract, error)

	// EnrichSuccessfulFinancialPaymentAttemptID sets the final successful provider-attempt
	// id only when the stored value is currently NULL. It returns a conflict error when a
	// value already exists so callers never blindly overwrite existing audit metadata.
	EnrichSuccessfulFinancialPaymentAttemptID(
		ctx context.Context,
		id model.ContractID,
		successfulFinancialPaymentAttemptID string,
		updatedAt time.Time,
	) (model.Contract, error)

	// EnrichCheckoutPaymentSessionIfAbsent fills missing Financial Core checkout session
	// fields without overwriting non-empty stored identifiers.
	EnrichCheckoutPaymentSessionIfAbsent(
		ctx context.Context,
		contractID model.ContractID,
		invoiceID *string,
		paymentIntentID *string,
		paymentAttemptID *string,
		paymentSessionID *string,
		paymentLink *string,
		paymentExpiresAt *time.Time,
		reusedIdempotentResult *bool,
		updatedAt time.Time,
	) (model.Contract, error)

	// SaveCheckoutPaymentSession persists Financial Core checkout payment session data.
	SaveCheckoutPaymentSession(
		ctx context.Context,
		contractID model.ContractID,
		invoiceID string,
		paymentIntentID string,
		paymentAttemptID string,
		paymentSessionID string,
		paymentLink string,
		paymentExpiresAt time.Time,
		reusedIdempotentResult bool,
		updatedAt time.Time,
	) (model.Contract, error)

	// ClaimDuePaymentPending locks payment_pending contracts eligible for expiry.
	ClaimDuePaymentPending(
		ctx context.Context,
		now time.Time,
		processingGrace time.Duration,
		limit int,
	) ([]model.Contract, error)

	// ListDuePaymentPendingContractIDs returns contract ids eligible for expiry without locking.
	ListDuePaymentPendingContractIDs(
		ctx context.Context,
		now time.Time,
		processingGrace time.Duration,
		limit int,
	) ([]model.ContractID, error)

	// ListConfirmedPointTerminalUpfrontFailureContractIDs returns confirmed
	// Point contracts still payment_pending after an authoritative failed or
	// canceled upfront payment. The predicate is applied before LIMIT.
	ListConfirmedPointTerminalUpfrontFailureContractIDs(
		ctx context.Context,
		now time.Time,
		limit int,
	) ([]model.ContractID, error)

	// TouchPaymentPendingUpdatedAt advances updated_at on a payment_pending
	// contract so a later recovery batch can skip a persistently failing row.
	// A missing or no-longer-pending contract is a successful no-op.
	TouchPaymentPendingUpdatedAt(
		ctx context.Context,
		contractID model.ContractID,
		updatedAt time.Time,
	) error

	// MarkExpired transitions a payment_pending contract to expired.
	MarkExpired(
		ctx context.Context,
		contractID model.ContractID,
		updatedAt time.Time,
	) (model.Contract, error)

	// MarkCanceledFromPaymentPending closes a pre-activation contract after an
	// authoritative checkout-payment cancellation. No credit exposure exists yet.
	MarkCanceledFromPaymentPending(
		ctx context.Context,
		contractID model.ContractID,
		canceledAt time.Time,
		updatedAt time.Time,
	) (model.Contract, error)

	// MarkCanceling transitions an active contract to canceling after a
	// customer-initiated cancellation request is accepted locally.
	//
	// Cancellation metadata, the Financial Core idempotency identity, and the
	// initial synchronous-dispatch lease are persisted atomically with the status
	// change. Exposure is not released here.
	MarkCanceling(
		ctx context.Context,
		contractID model.ContractID,
		idempotencyKey string,
		reason model.ContractCancellationReason,
		requestFingerprint string,
		financialCoreIdempotencyKey string,
		tenantID model.TenantID,
		contextID model.ContextID,
		requestedAt time.Time,
		updatedAt time.Time,
	) (model.Contract, error)

	// MarkCanceledAfterCancellation applies the successful authoritative synchronous
	// Financial Core result and transitions canceling to canceled.
	MarkCanceledAfterCancellation(
		ctx context.Context,
		contractID model.ContractID,
		canceledAt time.Time,
		updatedAt time.Time,
	) (model.Contract, error)

	// RestoreActiveAfterCancellationRejected compensates a local cancellation
	// start after a definitive external rejection. It transitions canceling back
	// to active and clears cancellation-request metadata so a later independent
	// cancellation request can start cleanly.
	RestoreActiveAfterCancellationRejected(
		ctx context.Context,
		contractID model.ContractID,
		updatedAt time.Time,
	) (model.Contract, error)

	// MarkCompleted transitions an active contract to completed.
	MarkCompleted(
		ctx context.Context,
		contractID model.ContractID,
		completedAt time.Time,
		updatedAt time.Time,
	) (model.Contract, error)

	// ReduceRemainingPrincipal decreases remaining contract principal with underflow protection.
	ReduceRemainingPrincipal(
		ctx context.Context,
		contractID model.ContractID,
		amountMinor uint64,
		updatedAt time.Time,
	) (model.Contract, error)
}

// Contract persists checkout BNPL contracts.
type Contract interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) ContractConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) ContractTxQueryer
}

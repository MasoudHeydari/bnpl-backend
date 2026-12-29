package checkoutsessionrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ repo.CheckoutSession = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the checkout session repository.
type Repo struct{}

// New returns a stateless PostgreSQL checkout session repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.CheckoutSessionConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.CheckoutSessionTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

var _ repo.CheckoutSessionConnQueryer = (*connQueryer)(nil)

func (q connQueryer) GetByID(
	ctx context.Context,
	id model.CheckoutSessionID,
) (model.CheckoutSession, error) {
	return GetByID(ctx, q.Conn, id)
}

func (q connQueryer) GetByPublicToken(
	ctx context.Context,
	token model.CheckoutSessionToken,
) (model.CheckoutSession, error) {
	return GetByPublicToken(ctx, q.Conn, token)
}

func (q connQueryer) GetByMerchantIdempotencyKey(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	idempotencyKey string,
) (model.CheckoutSession, error) {
	return GetByMerchantIdempotencyKey(ctx, q.Conn, merchantProfileID, idempotencyKey)
}

func (q connQueryer) GetByMerchantOrderID(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	merchantOrderID string,
) (model.CheckoutSession, error) {
	return GetByMerchantOrderID(ctx, q.Conn, merchantProfileID, merchantOrderID)
}

func (q connQueryer) GetByContractID(
	ctx context.Context,
	contractID model.ContractID,
) (model.CheckoutSession, error) {
	return GetByContractID(ctx, q.Conn, contractID)
}

func (q connQueryer) GetReturnDestination(
	ctx context.Context,
	outletID model.MerchantOutletID,
	destinationName string,
) (model.MerchantReturnDestination, error) {
	return GetReturnDestination(ctx, q.Conn, outletID, destinationName)
}

type txQueryer struct {
	*postgres.Tx
}

var _ repo.CheckoutSessionTxQueryer = (*txQueryer)(nil)

func (q txQueryer) GetByID(
	ctx context.Context,
	id model.CheckoutSessionID,
) (model.CheckoutSession, error) {
	return GetByID(ctx, q.Tx, id)
}

func (q txQueryer) GetByPublicToken(
	ctx context.Context,
	token model.CheckoutSessionToken,
) (model.CheckoutSession, error) {
	return GetByPublicToken(ctx, q.Tx, token)
}

func (q txQueryer) GetByMerchantIdempotencyKey(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	idempotencyKey string,
) (model.CheckoutSession, error) {
	return GetByMerchantIdempotencyKey(ctx, q.Tx, merchantProfileID, idempotencyKey)
}

func (q txQueryer) GetByMerchantOrderID(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	merchantOrderID string,
) (model.CheckoutSession, error) {
	return GetByMerchantOrderID(ctx, q.Tx, merchantProfileID, merchantOrderID)
}

func (q txQueryer) GetByContractID(
	ctx context.Context,
	contractID model.ContractID,
) (model.CheckoutSession, error) {
	return GetByContractID(ctx, q.Tx, contractID)
}

func (q txQueryer) GetReturnDestination(
	ctx context.Context,
	outletID model.MerchantOutletID,
	destinationName string,
) (model.MerchantReturnDestination, error) {
	return GetReturnDestination(ctx, q.Tx, outletID, destinationName)
}

func (q txQueryer) LockByID(
	ctx context.Context,
	id model.CheckoutSessionID,
) (model.CheckoutSession, error) {
	return LockByID(ctx, q.Tx, id)
}

func (q txQueryer) LockByPublicToken(
	ctx context.Context,
	token model.CheckoutSessionToken,
) (model.CheckoutSession, error) {
	return LockByPublicToken(ctx, q.Tx, token)
}

func (q txQueryer) LockByMerchantIdempotencyKey(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	idempotencyKey string,
) (model.CheckoutSession, error) {
	return LockByMerchantIdempotencyKey(ctx, q.Tx, merchantProfileID, idempotencyKey)
}

func (q txQueryer) LockByMerchantOrderID(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	merchantOrderID string,
) (model.CheckoutSession, error) {
	return LockByMerchantOrderID(ctx, q.Tx, merchantProfileID, merchantOrderID)
}

func (q txQueryer) Create(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	merchantOutletID model.MerchantOutletID,
	purchaseChannel model.PurchaseChannel,
	merchantTerminalID *model.MerchantTerminalID,
	merchantOrderID string,
	idempotencyKey string,
	publicToken model.CheckoutSessionToken,
	origin model.CheckoutSessionOrigin,
	customerReference string,
	customerPhoneCiphertext *string,
	customerPhoneKeyID *string,
	preferredCreditKind model.CreditKind,
	customerID *model.CustomerID,
	returnDestination string,
	returnURL string,
	merchantState string,
	requestedAmountMinor uint64,
	currency model.Currency,
	status model.CheckoutSessionStatus,
	expiresAt time.Time,
	createdAt time.Time,
	updatedAt time.Time,
) (model.CheckoutSession, error) {
	return Create(
		ctx,
		q.Tx,
		merchantProfileID,
		merchantOutletID,
		purchaseChannel,
		merchantTerminalID,
		merchantOrderID,
		idempotencyKey,
		publicToken,
		origin,
		customerReference,
		customerPhoneCiphertext,
		customerPhoneKeyID,
		preferredCreditKind,
		customerID,
		returnDestination,
		returnURL,
		merchantState,
		requestedAmountMinor,
		currency,
		status,
		expiresAt,
		createdAt,
		updatedAt,
	)
}

func (q txQueryer) CreateFromPaymentLink(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	merchantOutletID model.MerchantOutletID,
	paymentLinkID model.MerchantPaymentLinkID,
	merchantOrderID string,
	idempotencyKey string,
	publicToken model.CheckoutSessionToken,
	customerID model.CustomerID,
	returnDestination string,
	returnURL string,
	requestedAmountMinor uint64,
	currency model.Currency,
	expiresAt time.Time,
	createdAt time.Time,
	updatedAt time.Time,
) (model.CheckoutSession, error) {
	return CreateFromPaymentLink(
		ctx,
		q.Tx,
		merchantProfileID,
		merchantOutletID,
		paymentLinkID,
		merchantOrderID,
		idempotencyKey,
		publicToken,
		customerID,
		returnDestination,
		returnURL,
		requestedAmountMinor,
		currency,
		expiresAt,
		createdAt,
		updatedAt,
	)
}

func (q txQueryer) UpdateStatus(
	ctx context.Context,
	id model.CheckoutSessionID,
	status model.CheckoutSessionStatus,
	updatedAt time.Time,
) (model.CheckoutSession, error) {
	return UpdateStatus(
		ctx,
		q.Tx,
		id,
		status,
		updatedAt,
	)
}

func (q txQueryer) MarkVerifyPending(
	ctx context.Context,
	id model.CheckoutSessionID,
	verificationPendingAt time.Time,
	verificationDeadlineAt time.Time,
	verificationPolicyVersion string,
	updatedAt time.Time,
) (model.CheckoutSession, error) {
	return MarkVerifyPending(
		ctx,
		q.Tx,
		id,
		verificationPendingAt,
		verificationDeadlineAt,
		verificationPolicyVersion,
		updatedAt,
	)
}

func (q txQueryer) MarkCompletedByMerchant(
	ctx context.Context,
	id model.CheckoutSessionID,
	terminalID model.MerchantTerminalID,
	completedAt time.Time,
) (model.CheckoutSession, error) {
	return MarkCompletedByMerchant(ctx, q.Tx, id, terminalID, completedAt)
}

func (q txQueryer) MarkCompletedAutomatic(
	ctx context.Context,
	id model.CheckoutSessionID,
	completedAt time.Time,
) (model.CheckoutSession, error) {
	return MarkCompletedAutomatic(ctx, q.Tx, id, completedAt)
}

func (q txQueryer) MarkCancellationPending(
	ctx context.Context,
	id model.CheckoutSessionID,
	cancellationPendingAt time.Time,
) (model.CheckoutSession, error) {
	return MarkCancellationPending(ctx, q.Tx, id, cancellationPendingAt)
}

func (q txQueryer) ClaimDueVerifyPending(
	ctx context.Context,
	now time.Time,
	limit int,
) ([]model.CheckoutSession, error) {
	return ClaimDueVerifyPending(ctx, q.Tx, now, limit)
}

func (q txQueryer) BindCustomer(
	ctx context.Context,
	id model.CheckoutSessionID,
	customerID model.CustomerID,
	updatedAt time.Time,
) (model.CheckoutSession, error) {
	return BindCustomer(
		ctx,
		q.Tx,
		id,
		customerID,
		updatedAt,
	)
}

func (q txQueryer) LinkDecision(
	ctx context.Context,
	id model.CheckoutSessionID,
	decisionID model.DecisionID,
	expectedGeneration int,
	updatedAt time.Time,
) (model.CheckoutSession, error) {
	return LinkDecision(
		ctx,
		q.Tx,
		id,
		decisionID,
		expectedGeneration,
		updatedAt,
	)
}

func (q txQueryer) ClampExpiresAt(
	ctx context.Context,
	id model.CheckoutSessionID,
	expiresAt time.Time,
	updatedAt time.Time,
) (model.CheckoutSession, error) {
	return ClampExpiresAt(
		ctx,
		q.Tx,
		id,
		expiresAt,
		updatedAt,
	)
}

func (q txQueryer) LinkContract(
	ctx context.Context,
	id model.CheckoutSessionID,
	contractID model.ContractID,
	updatedAt time.Time,
) (model.CheckoutSession, error) {
	return LinkContract(
		ctx,
		q.Tx,
		id,
		contractID,
		updatedAt,
	)
}

func (q txQueryer) LockByContractID(
	ctx context.Context,
	contractID model.ContractID,
) (model.CheckoutSession, error) {
	return LockByContractID(ctx, q.Tx, contractID)
}

func (q txQueryer) MarkCanceled(
	ctx context.Context,
	id model.CheckoutSessionID,
	reason model.CheckoutCancellationReason,
	updatedAt time.Time,
) (model.CheckoutSession, error) {
	return MarkCanceled(
		ctx,
		q.Tx,
		id,
		reason,
		updatedAt,
	)
}

func (q txQueryer) MarkCanceledSafely(
	ctx context.Context,
	id model.CheckoutSessionID,
	reason model.CheckoutCancellationReason,
	updatedAt time.Time,
) (model.CheckoutSession, error) {
	return MarkCanceledSafely(
		ctx,
		q.Tx,
		id,
		reason,
		updatedAt,
	)
}

func (q txQueryer) MarkExpiredSafely(
	ctx context.Context,
	id model.CheckoutSessionID,
	updatedAt time.Time,
) (model.CheckoutSession, error) {
	return MarkExpiredSafely(ctx, q.Tx, id, updatedAt)
}

func (q txQueryer) ExpireOpenDue(
	ctx context.Context,
	now time.Time,
	limit int,
) ([]model.CheckoutSession, error) {
	return ExpireOpenDue(ctx, q.Tx, now, limit)
}

func (q txQueryer) ReopenStaleConfirmingWithoutContract(
	ctx context.Context,
	now time.Time,
	staleBefore time.Time,
	limit int,
) ([]model.CheckoutSession, error) {
	return ReopenStaleConfirmingWithoutContract(
		ctx,
		q.Tx,
		now,
		staleBefore,
		limit,
	)
}

func (q txQueryer) MarkConfirming(
	ctx context.Context,
	id model.CheckoutSessionID,
	attemptID model.ConfirmationAttemptID,
	updatedAt time.Time,
) (model.CheckoutSession, error) {
	return MarkConfirming(
		ctx,
		q.Tx,
		id,
		attemptID,
		updatedAt,
	)
}

func (q txQueryer) ReopenConfirmingToOpen(
	ctx context.Context,
	id model.CheckoutSessionID,
	expectedAttemptID model.ConfirmationAttemptID,
	updatedAt time.Time,
) (model.CheckoutSession, error) {
	return ReopenConfirmingToOpen(
		ctx,
		q.Tx,
		id,
		expectedAttemptID,
		updatedAt,
	)
}

func (q txQueryer) BumpEvaluationGenerationCAS(
	ctx context.Context,
	id model.CheckoutSessionID,
	expectedGeneration int,
	expectedDecisionID *model.DecisionID,
	updatedAt time.Time,
) (model.CheckoutSession, error) {
	return BumpEvaluationGenerationCAS(
		ctx,
		q.Tx,
		id,
		expectedGeneration,
		expectedDecisionID,
		updatedAt,
	)
}

func (q txQueryer) UpsertReturnDestination(
	ctx context.Context,
	outletID model.MerchantOutletID,
	merchantID model.ExternalMerchantID,
	destinationName string,
	returnURL string,
	enabled *bool,
	now time.Time,
) (model.MerchantReturnDestination, error) {
	return UpsertReturnDestination(
		ctx,
		q.Tx,
		outletID,
		merchantID,
		destinationName,
		returnURL,
		enabled,
		now,
	)
}

var _ repo.CheckoutSessionCreditKindTxQueryer = (*txQueryer)(nil)

// ReplaceSelectedCreditKindAndInvalidateEvaluation stores a first credit-kind
// selection or replaces a prior selection under optimistic concurrency. The
// caller must hold the checkout row lock in the same transaction.
func (q txQueryer) ReplaceSelectedCreditKindAndInvalidateEvaluation(
	ctx context.Context,
	id model.CheckoutSessionID,
	kind model.CreditKind,
	expectedGeneration int,
	expectedDecisionID *model.DecisionID,
	now time.Time,
) (model.CheckoutSession, error) {
	return ReplaceSelectedCreditKindAndInvalidateEvaluation(
		ctx,
		q.Tx,
		id,
		kind,
		expectedGeneration,
		expectedDecisionID,
		now,
	)
}

// SetPreferredCreditKind records or clears the advisory merchant preference.
func (q txQueryer) SetPreferredCreditKind(
	ctx context.Context,
	id model.CheckoutSessionID,
	kind model.CreditKind,
	now time.Time,
) (model.CheckoutSession, error) {
	return SetPreferredCreditKind(
		ctx,
		q.Tx,
		id,
		kind,
		now,
	)
}

func (q connQueryer) ListPendingFinancingCancellations(ctx context.Context, limit int) ([]model.CheckoutSession, error) {
	return ListPendingFinancingCancellations(ctx, q.Conn, limit)
}
func (q txQueryer) ListPendingFinancingCancellations(ctx context.Context, limit int) ([]model.CheckoutSession, error) {
	return ListPendingFinancingCancellations(ctx, q.Tx, limit)
}
func (q txQueryer) FinalizeVerificationCancellation(ctx context.Context, id model.CheckoutSessionID, at time.Time) (model.CheckoutSession, error) {
	return FinalizeVerificationCancellation(ctx, q.Tx, id, at)
}
func (q txQueryer) TouchPendingFinancingCancellation(ctx context.Context, id model.CheckoutSessionID, at time.Time) error {
	return TouchPendingFinancingCancellation(ctx, q.Tx, id, at)
}

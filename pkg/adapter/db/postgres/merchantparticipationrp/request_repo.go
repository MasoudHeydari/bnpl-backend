package merchantparticipationrp

import (
	"context"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify RequestRepo implements the core participation request repository contract.
var _ repo.MerchantParticipationRequest = (*RequestRepo)(nil)

// RequestRepo is the PostgreSQL implementation of the BNPL-owned merchant
// participation request repository. It is stateless and safe for concurrent
// reuse.
type RequestRepo struct{}

// NewRequestRepo returns a stateless PostgreSQL participation request repository.
func NewRequestRepo() *RequestRepo {
	return &RequestRepo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *RequestRepo) Conn(c repo.Conn) repo.MerchantParticipationRequestConnQueryer {
	return requestConnQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *RequestRepo) Tx(tx repo.Tx) repo.MerchantParticipationRequestTxQueryer {
	return requestTxQueryer{Tx: postgres.MustTx(tx)}
}

type requestConnQueryer struct {
	*postgres.Conn
}

// Verify requestConnQueryer implements the core participation request connection queryer contract.
var _ repo.MerchantParticipationRequestConnQueryer = (*requestConnQueryer)(nil)

type requestTxQueryer struct {
	*postgres.Tx
}

// Verify requestTxQueryer implements the core participation request transaction queryer contract.
var _ repo.MerchantParticipationRequestTxQueryer = (*requestTxQueryer)(nil)

// GetByID returns the request identified by id.
func (q requestConnQueryer) GetByID(
	ctx context.Context,
	id model.MerchantParticipationRequestID,
) (model.MerchantParticipationRequest, error) {
	return GetRequestByID(ctx, q.Conn, id)
}

// GetByIdempotencyKey returns the request created with the idempotency key.
func (q requestConnQueryer) GetByIdempotencyKey(
	ctx context.Context,
	idempotencyKey string,
) (model.MerchantParticipationRequest, error) {
	return GetRequestByIdempotencyKey(ctx, q.Conn, idempotencyKey)
}

// GetByCommandID returns the request created by the command.
func (q requestConnQueryer) GetByCommandID(
	ctx context.Context,
	commandID uuid.UUID,
) (model.MerchantParticipationRequest, error) {
	return GetRequestByCommandID(ctx, q.Conn, commandID)
}

// ListByExternalMerchantID returns a merchant's requests newest first.
func (q requestConnQueryer) ListByExternalMerchantID(
	ctx context.Context,
	externalMerchantID model.ExternalMerchantID,
	page pagination.KeysetRequest,
) ([]model.MerchantParticipationRequest, error) {
	return ListRequestsByExternalMerchantID(ctx, q.Conn, externalMerchantID, page)
}

// List returns requests matching the filter newest first.
func (q requestConnQueryer) List(
	ctx context.Context,
	filter repo.MerchantParticipationRequestListFilter,
	page pagination.KeysetRequest,
) ([]model.MerchantParticipationRequest, error) {
	return ListRequests(ctx, q.Conn, filter, page)
}

// FindOpenByExternalMerchantID returns the merchant's open request.
func (q requestConnQueryer) FindOpenByExternalMerchantID(
	ctx context.Context,
	externalMerchantID model.ExternalMerchantID,
) (model.MerchantParticipationRequest, error) {
	return FindOpenRequestByExternalMerchantID(ctx, q.Conn, externalMerchantID)
}

// GetByID returns the request identified by id.
func (q requestTxQueryer) GetByID(
	ctx context.Context,
	id model.MerchantParticipationRequestID,
) (model.MerchantParticipationRequest, error) {
	return GetRequestByID(ctx, q.Tx, id)
}

// GetByIdempotencyKey returns the request created with the idempotency key.
func (q requestTxQueryer) GetByIdempotencyKey(
	ctx context.Context,
	idempotencyKey string,
) (model.MerchantParticipationRequest, error) {
	return GetRequestByIdempotencyKey(ctx, q.Tx, idempotencyKey)
}

// GetByCommandID returns the request created by the command.
func (q requestTxQueryer) GetByCommandID(
	ctx context.Context,
	commandID uuid.UUID,
) (model.MerchantParticipationRequest, error) {
	return GetRequestByCommandID(ctx, q.Tx, commandID)
}

// ListByExternalMerchantID returns a merchant's requests newest first.
func (q requestTxQueryer) ListByExternalMerchantID(
	ctx context.Context,
	externalMerchantID model.ExternalMerchantID,
	page pagination.KeysetRequest,
) ([]model.MerchantParticipationRequest, error) {
	return ListRequestsByExternalMerchantID(ctx, q.Tx, externalMerchantID, page)
}

// List returns requests matching the filter newest first.
func (q requestTxQueryer) List(
	ctx context.Context,
	filter repo.MerchantParticipationRequestListFilter,
	page pagination.KeysetRequest,
) ([]model.MerchantParticipationRequest, error) {
	return ListRequests(ctx, q.Tx, filter, page)
}

// FindOpenByExternalMerchantID returns the merchant's open request.
func (q requestTxQueryer) FindOpenByExternalMerchantID(
	ctx context.Context,
	externalMerchantID model.ExternalMerchantID,
) (model.MerchantParticipationRequest, error) {
	return FindOpenRequestByExternalMerchantID(ctx, q.Tx, externalMerchantID)
}

// Create stores a new submitted request inside the current transaction.
func (q requestTxQueryer) Create(
	ctx context.Context,
	params repo.CreateMerchantParticipationRequestParams,
) (model.MerchantParticipationRequest, error) {
	return CreateRequest(ctx, q.Tx, params)
}

// LockByID returns the request and locks it for state changes.
func (q requestTxQueryer) LockByID(
	ctx context.Context,
	id model.MerchantParticipationRequestID,
) (model.MerchantParticipationRequest, error) {
	return LockRequestByID(ctx, q.Tx, id)
}

// UpdateReview records a review outcome.
func (q requestTxQueryer) UpdateReview(
	ctx context.Context,
	params repo.UpdateMerchantParticipationRequestReviewParams,
) (model.MerchantParticipationRequest, error) {
	return UpdateRequestReview(ctx, q.Tx, params)
}

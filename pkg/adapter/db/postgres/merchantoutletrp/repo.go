package merchantoutletrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core merchant outlet repository contract.
var _ repo.MerchantOutlet = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the merchant outlet repository.
// It is stateless and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL merchant outlet repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.MerchantOutletConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.MerchantOutletTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core merchant outlet connection queryer contract.
var _ repo.MerchantOutletConnQueryer = (*connQueryer)(nil)

// GetByID returns the outlet identified by id.
func (q connQueryer) GetByID(
	ctx context.Context,
	id model.MerchantOutletID,
) (model.MerchantOutlet, error) {
	return GetByID(ctx, q.Conn, id)
}

// GetByOutletID returns the outlet for an outlet identity.
func (q connQueryer) GetByOutletID(
	ctx context.Context,
	outletID model.ExternalOutletID,
) (model.MerchantOutlet, error) {
	return GetByOutletID(ctx, q.Conn, outletID)
}

// GetByPosGpsID returns the physical selling point for a POS GPS identity.
func (q connQueryer) GetByPosGpsID(
	ctx context.Context,
	posGpsID model.ExternalPosGpsID,
) (model.MerchantOutlet, error) {
	return GetByPosGpsID(ctx, q.Conn, posGpsID)
}

// GetEnabledPosGpsIDByOutletID returns one enabled POS/GPS identity for the outlet.
func (q connQueryer) GetEnabledPosGpsIDByOutletID(
	ctx context.Context,
	outletID model.MerchantOutletID,
) (model.ExternalPosGpsID, error) {
	return GetEnabledPosGpsIDByOutletID(ctx, q.Conn, outletID)
}

// ListByMerchantID returns all outlets configured for a merchant.
func (q connQueryer) ListByMerchantID(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
) ([]model.MerchantOutlet, error) {
	return ListByMerchantID(ctx, q.Conn, merchantID)
}

// ListByMerchantIDKeyset returns outlets for a merchant using keyset pagination.
func (q connQueryer) ListByMerchantIDKeyset(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
	page pagination.KeysetRequest,
) ([]model.MerchantOutlet, error) {
	return ListByMerchantIDKeyset(
		ctx,
		q.Conn,
		merchantID,
		scope,
		page,
	)
}

// ListByMerchantIDOffset returns outlets for a merchant using offset pagination.
func (q connQueryer) ListByMerchantIDOffset(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
	page pagination.OffsetRequest,
) ([]model.MerchantOutlet, error) {
	return ListByMerchantIDOffset(
		ctx,
		q.Conn,
		merchantID,
		scope,
		page,
	)
}

// CountByMerchantID returns how many outlets belong to the merchant.
func (q connQueryer) CountByMerchantID(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
) (int64, error) {
	return CountByMerchantID(ctx, q.Conn, merchantID, scope)
}

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core merchant outlet transaction queryer contract.
var _ repo.MerchantOutletTxQueryer = (*txQueryer)(nil)

// GetByID returns the outlet identified by id.
func (q txQueryer) GetByID(
	ctx context.Context,
	id model.MerchantOutletID,
) (model.MerchantOutlet, error) {
	return GetByID(ctx, q.Tx, id)
}

// GetByOutletID returns the outlet for an outlet identity.
func (q txQueryer) GetByOutletID(
	ctx context.Context,
	outletID model.ExternalOutletID,
) (model.MerchantOutlet, error) {
	return GetByOutletID(ctx, q.Tx, outletID)
}

// GetByPosGpsID returns the physical selling point for a POS GPS identity.
func (q txQueryer) GetByPosGpsID(
	ctx context.Context,
	posGpsID model.ExternalPosGpsID,
) (model.MerchantOutlet, error) {
	return GetByPosGpsID(ctx, q.Tx, posGpsID)
}

// GetEnabledPosGpsIDByOutletID returns one enabled POS/GPS identity for the outlet.
func (q txQueryer) GetEnabledPosGpsIDByOutletID(
	ctx context.Context,
	outletID model.MerchantOutletID,
) (model.ExternalPosGpsID, error) {
	return GetEnabledPosGpsIDByOutletID(ctx, q.Tx, outletID)
}

// ListByMerchantID returns all outlets configured for a merchant.
func (q txQueryer) ListByMerchantID(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
) ([]model.MerchantOutlet, error) {
	return ListByMerchantID(ctx, q.Tx, merchantID)
}

// ListByMerchantIDKeyset returns outlets for a merchant using keyset pagination.
func (q txQueryer) ListByMerchantIDKeyset(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
	page pagination.KeysetRequest,
) ([]model.MerchantOutlet, error) {
	return ListByMerchantIDKeyset(
		ctx,
		q.Tx,
		merchantID,
		scope,
		page,
	)
}

// ListByMerchantIDOffset returns outlets for a merchant using offset pagination.
func (q txQueryer) ListByMerchantIDOffset(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
	page pagination.OffsetRequest,
) ([]model.MerchantOutlet, error) {
	return ListByMerchantIDOffset(
		ctx,
		q.Tx,
		merchantID,
		scope,
		page,
	)
}

// CountByMerchantID returns how many outlets belong to the merchant.
func (q txQueryer) CountByMerchantID(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
) (int64, error) {
	return CountByMerchantID(ctx, q.Tx, merchantID, scope)
}

// Create stores a new outlet inside the current transaction.
func (q txQueryer) Create(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	externalMerchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	status model.OutletStatus,
	presences []model.OutletPresence,
	jurisdiction model.Jurisdiction,
	createdAt time.Time,
	updatedAt time.Time,
) (model.MerchantOutlet, error) {
	return Create(
		ctx,
		q.Tx,
		merchantProfileID,
		externalMerchantID,
		outletID,
		status,
		presences,
		jurisdiction,
		createdAt,
		updatedAt,
	)
}

// LockByID returns the outlet and locks it for state changes.
func (q txQueryer) LockByID(
	ctx context.Context,
	id model.MerchantOutletID,
) (model.MerchantOutlet, error) {
	return LockByID(ctx, q.Tx, id)
}

// LockByOutletID returns the outlet for outletID and locks it for state changes.
func (q txQueryer) LockByOutletID(
	ctx context.Context,
	outletID model.ExternalOutletID,
) (model.MerchantOutlet, error) {
	return LockByOutletID(ctx, q.Tx, outletID)
}

// LockByPosGpsID locks the physical selling point addressed by posGpsID.
func (q txQueryer) LockByPosGpsID(
	ctx context.Context,
	posGpsID model.ExternalPosGpsID,
) (model.MerchantOutlet, error) {
	return LockByPosGpsID(ctx, q.Tx, posGpsID)
}

// UpsertReferenceProjection inserts or updates an outlet projection with version fencing.
func (q txQueryer) UpsertReferenceProjection(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	externalMerchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	displayName string,
	status model.OutletStatus,
	presences []model.OutletPresence,
	orderPreparationOnly bool,
	jurisdiction model.Jurisdiction,
	aggregateVersion int64,
	updatedAt time.Time,
) (bool, error) {
	return UpsertReferenceProjection(
		ctx,
		q.Tx,
		merchantProfileID,
		externalMerchantID,
		outletID,
		displayName,
		status,
		presences,
		orderPreparationOnly,
		jurisdiction,
		aggregateVersion,
		updatedAt,
	)
}

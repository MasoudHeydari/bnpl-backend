package repo

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
)

// MerchantOutletQueryer defines read-only merchant outlet operations.
type MerchantOutletQueryer interface {
	// GetByID returns the outlet identified by id.
	GetByID(
		ctx context.Context,
		id model.MerchantOutletID,
	) (model.MerchantOutlet, error)

	// GetByOutletID returns the outlet for an outlet identity.
	GetByOutletID(
		ctx context.Context,
		outletID model.ExternalOutletID,
	) (model.MerchantOutlet, error)

	// GetByPosGpsID returns the physical selling point addressed by a POS/GPS terminal identity.
	GetByPosGpsID(
		ctx context.Context,
		posGpsID model.ExternalPosGpsID,
	) (model.MerchantOutlet, error)

	// ListByMerchantID returns all outlets configured for a merchant
	// identity (merchant_outlets.external_merchant_id), ordered by created_at ASC.
	//
	// An empty result is not an error.
	ListByMerchantID(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
	) ([]model.MerchantOutlet, error)

	// ListByMerchantIDKeyset returns outlets for a merchant identity
	// ordered by created_at DESC, id DESC using keyset pagination.
	//
	// All outlet statuses are included. An empty result is not an error.
	ListByMerchantIDKeyset(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
		scope model.MerchantOutletScope,
		page pagination.KeysetRequest,
	) ([]model.MerchantOutlet, error)

	// ListByMerchantIDOffset returns one page of outlets for a merchant
	// identity ordered by created_at DESC, id DESC using page/limit offset
	// pagination.
	//
	// All outlet statuses are included. An empty result is not an error.
	ListByMerchantIDOffset(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
		scope model.MerchantOutletScope,
		page pagination.OffsetRequest,
	) ([]model.MerchantOutlet, error)

	// CountByMerchantID returns how many outlets belong to the merchant
	// identity. Used to build offset pagination totals.
	CountByMerchantID(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
		scope model.MerchantOutletScope,
	) (int64, error)
}

// MerchantOutletConnQueryer exposes outlet operations on a connection.
type MerchantOutletConnQueryer interface {
	// MerchantOutletQueryer provides shared merchant outlet query operations.
	MerchantOutletQueryer
}

// MerchantOutletTxQueryer exposes transaction-scoped outlet operations.
type MerchantOutletTxQueryer interface {
	// MerchantOutletQueryer provides shared merchant outlet query operations.
	MerchantOutletQueryer

	// Create stores a new outlet inside the current transaction.
	// offerPreparationMode defaults to on_start when empty or invalid.
	Create(
		ctx context.Context,
		merchantProfileID model.MerchantProfileID,
		externalMerchantID model.ExternalMerchantID,
		outletID model.ExternalOutletID,
		status model.OutletStatus,
		presences []model.OutletPresence,
		jurisdiction model.Jurisdiction,
		offerPreparationMode model.OfferPreparationMode,
		createdAt time.Time,
		updatedAt time.Time,
	) (model.MerchantOutlet, error)

	// UpdateOfferPreparationMode sets the trusted outlet Offer preparation
	// policy. Terminal credentials must never call this; only trusted
	// administration / provisioning paths may.
	UpdateOfferPreparationMode(
		ctx context.Context,
		id model.MerchantOutletID,
		mode model.OfferPreparationMode,
		updatedAt time.Time,
	) (model.MerchantOutlet, error)

	// LockByID returns the outlet and locks it for state changes.
	LockByID(
		ctx context.Context,
		id model.MerchantOutletID,
	) (model.MerchantOutlet, error)

	// LockByOutletID returns the outlet for outletID and locks it for
	// state changes.
	LockByOutletID(
		ctx context.Context,
		outletID model.ExternalOutletID,
	) (model.MerchantOutlet, error)

	// LockByPosGpsID returns the physical selling point for posGpsID and locks
	// both the source mapping and outlet for a consistent checkout resolution.
	LockByPosGpsID(
		ctx context.Context,
		posGpsID model.ExternalPosGpsID,
	) (model.MerchantOutlet, error)

	// UpsertReferenceProjection inserts or updates an outlet projection from
	// Merchant Reference when aggregateVersion is strictly newer (or the row
	// does not yet exist). Older versions are ignored. Requires an existing
	// merchant profile; does not create BNPL accounts or terminals.
	// Returns false when skipped (no profile, or stale version).
	UpsertReferenceProjection(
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
	) (applied bool, err error)
}

// MerchantOutlet persists per-outlet BNPL configuration records.
type MerchantOutlet interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) MerchantOutletConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) MerchantOutletTxQueryer
}

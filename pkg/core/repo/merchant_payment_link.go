package repo

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// MerchantPaymentLinkQueryer defines read-only payment-link operations.
type MerchantPaymentLinkQueryer interface {
	GetByID(
		ctx context.Context,
		id model.MerchantPaymentLinkID,
	) (model.MerchantPaymentLink, error)

	GetByPublicToken(
		ctx context.Context,
		publicToken string,
	) (model.MerchantPaymentLink, error)

	GetActiveByRoot(
		ctx context.Context,
		rootID model.MerchantPaymentLinkID,
	) (model.MerchantPaymentLink, error)

	ListByMerchant(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
		scope model.MerchantOutletScope,
	) ([]model.MerchantPaymentLink, error)

	ListHistoryByRoot(
		ctx context.Context,
		rootID model.MerchantPaymentLinkID,
	) ([]model.MerchantPaymentLink, error)

	GetIssuanceDeliveryByRootIdempotencyKey(
		ctx context.Context,
		rootID model.MerchantPaymentLinkID,
		idempotencyKey string,
	) (model.MerchantPaymentLinkIssuanceDelivery, error)

	GetIssuanceDeliveryByMerchantIdempotencyKey(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
		idempotencyKey string,
	) (model.MerchantPaymentLinkIssuanceDelivery, error)
}

// MerchantPaymentLinkConnQueryer exposes payment-link operations on a connection.
type MerchantPaymentLinkConnQueryer interface {
	MerchantPaymentLinkQueryer

	// OutletProjectionCurrent checks whether merchant and outlet snapshots are
	// at least as new as the independent local observation floors.
	OutletProjectionCurrent(context.Context, model.MerchantProfile, model.MerchantOutlet) (bool, error)
}

// MerchantPaymentLinkTxQueryer exposes transaction-scoped payment-link operations.
type MerchantPaymentLinkTxQueryer interface {
	MerchantPaymentLinkQueryer

	LockByID(
		ctx context.Context,
		id model.MerchantPaymentLinkID,
	) (model.MerchantPaymentLink, error)

	LockActiveByRoot(
		ctx context.Context,
		rootID model.MerchantPaymentLinkID,
	) (model.MerchantPaymentLink, error)

	// LockRotationParents acquires FK parents in merchant, outlet
	// order before the caller takes a root lock and inserts the new version.
	LockRotationParents(ctx context.Context, link model.MerchantPaymentLink) error

	// LockVersionsForRotation locks active and retiring versions of a root,
	// ordered by version ascending.
	LockVersionsForRotation(
		ctx context.Context,
		rootID model.MerchantPaymentLinkID,
	) ([]model.MerchantPaymentLink, error)

	Create(
		ctx context.Context,
		link model.MerchantPaymentLink,
	) (model.MerchantPaymentLink, error)

	MarkRetiring(
		ctx context.Context,
		id model.MerchantPaymentLinkID,
		validUntil time.Time,
		now time.Time,
	) (model.MerchantPaymentLink, error)

	MarkExpired(
		ctx context.Context,
		id model.MerchantPaymentLinkID,
		now time.Time,
	) (model.MerchantPaymentLink, error)

	MarkRevoked(
		ctx context.Context,
		id model.MerchantPaymentLinkID,
		now time.Time,
	) (model.MerchantPaymentLink, error)

	ClaimDueRetiring(
		ctx context.Context,
		now time.Time,
		limit int,
	) ([]model.MerchantPaymentLink, error)

	CreateIssuanceDelivery(
		ctx context.Context,
		delivery model.MerchantPaymentLinkIssuanceDelivery,
	) (model.MerchantPaymentLinkIssuanceDelivery, error)

	MarkIssuanceDeliveryConsumed(
		ctx context.Context,
		id model.MerchantPaymentLinkIssuanceDeliveryID,
		consumedAt time.Time,
	) (model.MerchantPaymentLinkIssuanceDelivery, error)
}

// MerchantPaymentLink persists versioned merchant payment links.
type MerchantPaymentLink interface {
	Conn(Conn) MerchantPaymentLinkConnQueryer
	Tx(Tx) MerchantPaymentLinkTxQueryer
}

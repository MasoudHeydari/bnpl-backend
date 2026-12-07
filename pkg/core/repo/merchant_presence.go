package repo

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// MerchantPresenceQueryer defines read-only merchant presence projection operations.
type MerchantPresenceQueryer interface {
	GetByExternalPresenceID(
		ctx context.Context,
		presenceID model.ExternalMerchantPresenceID,
	) (model.MerchantPresence, error)

	GetByID(
		ctx context.Context,
		id model.MerchantPresenceID,
	) (model.MerchantPresence, error)
}

// MerchantPresenceConnQueryer exposes presence operations on a connection.
type MerchantPresenceConnQueryer interface {
	MerchantPresenceQueryer
}

// MerchantPresenceTxQueryer exposes transaction-scoped presence operations.
type MerchantPresenceTxQueryer interface {
	MerchantPresenceQueryer

	LockByExternalPresenceID(
		ctx context.Context,
		presenceID model.ExternalMerchantPresenceID,
	) (model.MerchantPresence, error)

	// UpsertProjection inserts or refreshes a Merchant-owned presence projection
	// when the incoming aggregate_version is newer.
	UpsertProjection(
		ctx context.Context,
		presence model.MerchantPresence,
		now time.Time,
	) (model.MerchantPresence, error)
}

// MerchantPresence persists Merchant presence projections used by payment links.
type MerchantPresence interface {
	Conn(Conn) MerchantPresenceConnQueryer
	Tx(Tx) MerchantPresenceTxQueryer
}

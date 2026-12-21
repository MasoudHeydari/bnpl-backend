package merchantpaymentlinkrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ repo.MerchantPaymentLink = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the merchant payment-link repository.
type Repo struct{}

// New returns a stateless PostgreSQL merchant payment-link repository.
func New() *Repo {
	return &Repo{}
}

func (r *Repo) Conn(c repo.Conn) repo.MerchantPaymentLinkConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

func (r *Repo) Tx(tx repo.Tx) repo.MerchantPaymentLinkTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

var _ repo.MerchantPaymentLinkConnQueryer = (*connQueryer)(nil)

func (q connQueryer) GetByID(ctx context.Context, id model.MerchantPaymentLinkID) (model.MerchantPaymentLink, error) {
	return GetByID(ctx, q.Conn, id)
}

func (q connQueryer) GetByPublicToken(ctx context.Context, publicToken string) (model.MerchantPaymentLink, error) {
	return GetByPublicToken(ctx, q.Conn, publicToken)
}

// OutletProjectionCurrent compares existing projection versions without writing
// version rows. History readers do not depend on this provisional check.
func (q connQueryer) OutletProjectionCurrent(
	ctx context.Context,
	merchant model.MerchantProfile,
	outlet model.MerchantOutlet,
) (bool, error) {
	const op = "merchantpaymentlinkrp.OutletProjectionCurrent"
	const statement = `
SELECT NOT EXISTS (
	SELECT 1
	FROM merchant_reference_versions
	WHERE (aggregate_kind = 'merchant' AND aggregate_id = $1 AND (merchant_id <> $1 OR version > $3))
	   OR (aggregate_kind = 'outlet' AND aggregate_id = $2 AND (merchant_id <> $1 OR version > $4))
) AS current`

	type row struct {
		Current bool `db:"current"`
	}

	result, err := postgres.QueryOne[row](
		ctx,
		q.Conn,
		op,
		statement,
		merchant.ExternalMerchantID,
		outlet.ExternalOutletID,
		merchant.AggregateVersion,
		outlet.AggregateVersion,
	)
	if err != nil {
		return false, err
	}

	return result.Current, nil
}

func (q connQueryer) GetActiveByRoot(ctx context.Context, rootID model.MerchantPaymentLinkID) (model.MerchantPaymentLink, error) {
	return GetActiveByRoot(ctx, q.Conn, rootID)
}

func (q connQueryer) ListByMerchant(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
) ([]model.MerchantPaymentLink, error) {
	return ListByMerchant(ctx, q.Conn, merchantID, scope)
}

func (q connQueryer) ListHistoryByRoot(ctx context.Context, rootID model.MerchantPaymentLinkID) ([]model.MerchantPaymentLink, error) {
	return ListHistoryByRoot(ctx, q.Conn, rootID)
}

func (q connQueryer) GetManagedByID(ctx context.Context, id model.MerchantPaymentLinkID) (model.ManagedMerchantPaymentLink, error) {
	return GetManagedByID(ctx, q.Conn, id)
}

func (q connQueryer) ListManagedByMerchant(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
	pointID *model.MerchantAcceptancePointID,
) ([]model.ManagedMerchantPaymentLink, error) {
	return ListManagedByMerchant(ctx, q.Conn, merchantID, scope, pointID)
}

func (q connQueryer) ListManagedHistoryByRoot(
	ctx context.Context,
	rootID model.MerchantPaymentLinkID,
) ([]model.ManagedMerchantPaymentLink, error) {
	return ListManagedHistoryByRoot(ctx, q.Conn, rootID)
}

func (q connQueryer) GetIssuanceDeliveryByRootIdempotencyKey(
	ctx context.Context,
	rootID model.MerchantPaymentLinkID,
	idempotencyKey string,
) (model.MerchantPaymentLinkIssuanceDelivery, error) {
	return GetIssuanceDeliveryByRootIdempotencyKey(ctx, q.Conn, rootID, idempotencyKey)
}

func (q connQueryer) GetIssuanceDeliveryByMerchantIdempotencyKey(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	idempotencyKey string,
) (model.MerchantPaymentLinkIssuanceDelivery, error) {
	return GetIssuanceDeliveryByMerchantIdempotencyKey(ctx, q.Conn, merchantID, idempotencyKey)
}

type txQueryer struct {
	*postgres.Tx
}

var _ repo.MerchantPaymentLinkTxQueryer = (*txQueryer)(nil)

func (q txQueryer) GetByID(ctx context.Context, id model.MerchantPaymentLinkID) (model.MerchantPaymentLink, error) {
	return GetByID(ctx, q.Tx, id)
}

func (q txQueryer) GetByPublicToken(ctx context.Context, publicToken string) (model.MerchantPaymentLink, error) {
	return GetByPublicToken(ctx, q.Tx, publicToken)
}

func (q txQueryer) GetActiveByRoot(ctx context.Context, rootID model.MerchantPaymentLinkID) (model.MerchantPaymentLink, error) {
	return GetActiveByRoot(ctx, q.Tx, rootID)
}

func (q txQueryer) ListByMerchant(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
) ([]model.MerchantPaymentLink, error) {
	return ListByMerchant(ctx, q.Tx, merchantID, scope)
}

func (q txQueryer) ListHistoryByRoot(ctx context.Context, rootID model.MerchantPaymentLinkID) ([]model.MerchantPaymentLink, error) {
	return ListHistoryByRoot(ctx, q.Tx, rootID)
}

func (q txQueryer) GetManagedByID(ctx context.Context, id model.MerchantPaymentLinkID) (model.ManagedMerchantPaymentLink, error) {
	return GetManagedByID(ctx, q.Tx, id)
}

func (q txQueryer) ListManagedByMerchant(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
	pointID *model.MerchantAcceptancePointID,
) ([]model.ManagedMerchantPaymentLink, error) {
	return ListManagedByMerchant(ctx, q.Tx, merchantID, scope, pointID)
}

func (q txQueryer) ListManagedHistoryByRoot(
	ctx context.Context,
	rootID model.MerchantPaymentLinkID,
) ([]model.ManagedMerchantPaymentLink, error) {
	return ListManagedHistoryByRoot(ctx, q.Tx, rootID)
}

func (q txQueryer) LockManagedByID(ctx context.Context, id model.MerchantPaymentLinkID) (model.ManagedMerchantPaymentLink, error) {
	return LockManagedByID(ctx, q.Tx, id)
}

func (q txQueryer) GetIssuanceDeliveryByRootIdempotencyKey(
	ctx context.Context,
	rootID model.MerchantPaymentLinkID,
	idempotencyKey string,
) (model.MerchantPaymentLinkIssuanceDelivery, error) {
	return GetIssuanceDeliveryByRootIdempotencyKey(ctx, q.Tx, rootID, idempotencyKey)
}

func (q txQueryer) GetIssuanceDeliveryByMerchantIdempotencyKey(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	idempotencyKey string,
) (model.MerchantPaymentLinkIssuanceDelivery, error) {
	return GetIssuanceDeliveryByMerchantIdempotencyKey(ctx, q.Tx, merchantID, idempotencyKey)
}

func (q txQueryer) LockByID(ctx context.Context, id model.MerchantPaymentLinkID) (model.MerchantPaymentLink, error) {
	return LockByID(ctx, q.Tx, id)
}

func (q txQueryer) LockActiveByRoot(ctx context.Context, rootID model.MerchantPaymentLinkID) (model.MerchantPaymentLink, error) {
	return LockActiveByRoot(ctx, q.Tx, rootID)
}

func (q txQueryer) LockRotationParents(ctx context.Context, link model.MerchantPaymentLink) error {
	return lockRotationParents(ctx, q.Tx, link)
}

func (q txQueryer) LockVersionsForRotation(
	ctx context.Context,
	rootID model.MerchantPaymentLinkID,
) ([]model.MerchantPaymentLink, error) {
	return LockVersionsForRotation(ctx, q.Tx, rootID)
}

func (q txQueryer) Create(ctx context.Context, link model.MerchantPaymentLink) (model.MerchantPaymentLink, error) {
	return Create(ctx, q.Tx, link)
}

func (q txQueryer) MarkRetiring(
	ctx context.Context,
	id model.MerchantPaymentLinkID,
	validUntil time.Time,
	now time.Time,
) (model.MerchantPaymentLink, error) {
	return MarkRetiring(ctx, q.Tx, id, validUntil, now)
}

func (q txQueryer) MarkExpired(
	ctx context.Context,
	id model.MerchantPaymentLinkID,
	now time.Time,
) (model.MerchantPaymentLink, error) {
	return MarkExpired(ctx, q.Tx, id, now)
}

func (q txQueryer) MarkRevoked(
	ctx context.Context,
	id model.MerchantPaymentLinkID,
	now time.Time,
) (model.MerchantPaymentLink, error) {
	return MarkRevoked(ctx, q.Tx, id, now)
}

func (q txQueryer) ClaimDueRetiring(
	ctx context.Context,
	now time.Time,
	limit int,
) ([]model.MerchantPaymentLink, error) {
	return ClaimDueRetiring(ctx, q.Tx, now, limit)
}

func (q txQueryer) ClaimDuePointRetiring(
	ctx context.Context,
	now time.Time,
	limit int,
) ([]model.ManagedMerchantPaymentLink, error) {
	return ClaimDuePointRetiring(ctx, q.Tx, now, limit)
}

func (q txQueryer) CreateIssuanceDelivery(
	ctx context.Context,
	delivery model.MerchantPaymentLinkIssuanceDelivery,
) (model.MerchantPaymentLinkIssuanceDelivery, error) {
	return CreateIssuanceDelivery(ctx, q.Tx, delivery)
}

func (q txQueryer) MarkIssuanceDeliveryConsumed(
	ctx context.Context,
	id model.MerchantPaymentLinkIssuanceDeliveryID,
	consumedAt time.Time,
) (model.MerchantPaymentLinkIssuanceDelivery, error) {
	return MarkIssuanceDeliveryConsumed(ctx, q.Tx, id, consumedAt)
}

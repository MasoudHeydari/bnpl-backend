package merchantpresencerp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

var _ repo.MerchantPresence = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the merchant presence repository.
type Repo struct{}

// New returns a stateless PostgreSQL merchant presence repository.
func New() *Repo {
	return &Repo{}
}

func (r *Repo) Conn(c repo.Conn) repo.MerchantPresenceConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

func (r *Repo) Tx(tx repo.Tx) repo.MerchantPresenceTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

var _ repo.MerchantPresenceConnQueryer = (*connQueryer)(nil)

func (q connQueryer) GetByExternalPresenceID(
	ctx context.Context,
	presenceID model.ExternalMerchantPresenceID,
) (model.MerchantPresence, error) {
	return GetByExternalPresenceID(ctx, q.Conn, presenceID)
}

func (q connQueryer) GetByID(
	ctx context.Context,
	id model.MerchantPresenceID,
) (model.MerchantPresence, error) {
	return GetByID(ctx, q.Conn, id)
}

type txQueryer struct {
	*postgres.Tx
}

var _ repo.MerchantPresenceTxQueryer = (*txQueryer)(nil)

func (q txQueryer) GetByExternalPresenceID(
	ctx context.Context,
	presenceID model.ExternalMerchantPresenceID,
) (model.MerchantPresence, error) {
	return GetByExternalPresenceID(ctx, q.Tx, presenceID)
}

func (q txQueryer) GetByID(
	ctx context.Context,
	id model.MerchantPresenceID,
) (model.MerchantPresence, error) {
	return GetByID(ctx, q.Tx, id)
}

func (q txQueryer) LockByExternalPresenceID(
	ctx context.Context,
	presenceID model.ExternalMerchantPresenceID,
) (model.MerchantPresence, error) {
	return LockByExternalPresenceID(ctx, q.Tx, presenceID)
}

func (q txQueryer) UpsertProjection(
	ctx context.Context,
	presence model.MerchantPresence,
	now time.Time,
) (model.MerchantPresence, error) {
	return UpsertProjection(ctx, q.Tx, presence, now)
}

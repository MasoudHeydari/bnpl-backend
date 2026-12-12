package paymentattemptpayerrp

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core payment attempt payer repository contract.
var _ repo.PaymentAttemptPayer = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the payment attempt payer
// repository. It is stateless and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL payment attempt payer repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.PaymentAttemptPayerConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.PaymentAttemptPayerTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core connection queryer.
var _ repo.PaymentAttemptPayerConnQueryer = (*connQueryer)(nil)

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core transaction queryer.
var _ repo.PaymentAttemptPayerTxQueryer = (*txQueryer)(nil)

func (q connQueryer) GetByPaymentAttemptID(
	ctx context.Context,
	paymentAttemptID model.PaymentAttemptID,
) (model.PaymentAttemptPayer, error) {
	return GetByPaymentAttemptID(ctx, q.Conn, paymentAttemptID)
}

func (q txQueryer) GetByPaymentAttemptID(
	ctx context.Context,
	paymentAttemptID model.PaymentAttemptID,
) (model.PaymentAttemptPayer, error) {
	return GetByPaymentAttemptID(ctx, q.Tx, paymentAttemptID)
}

func (q txQueryer) Create(
	ctx context.Context,
	payer model.PaymentAttemptPayer,
) (model.PaymentAttemptPayer, error) {
	return Create(ctx, q.Tx, payer)
}

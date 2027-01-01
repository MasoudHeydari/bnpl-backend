package repo

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// PaymentAttemptPayerQueryer defines read-only payer attribution operations.
type PaymentAttemptPayerQueryer interface {
	// GetByPaymentAttemptID returns the payer record of a payment attempt. It
	// reports resource-not-found for self-paid attempts, which carry no record.
	GetByPaymentAttemptID(
		ctx context.Context,
		paymentAttemptID model.PaymentAttemptID,
	) (model.PaymentAttemptPayer, error)
}

// PaymentAttemptPayerConnQueryer exposes payer reads on a connection.
type PaymentAttemptPayerConnQueryer interface {
	// PaymentAttemptPayerQueryer provides shared query operations.
	PaymentAttemptPayerQueryer
}

// PaymentAttemptPayerTxQueryer exposes transaction-scoped payer operations.
type PaymentAttemptPayerTxQueryer interface {
	// PaymentAttemptPayerQueryer provides shared query operations.
	PaymentAttemptPayerQueryer

	// Create stores the immutable payer record inside the transaction that
	// creates the payment attempt. A second record for the same attempt is
	// reported as a conflict.
	Create(
		ctx context.Context,
		payer model.PaymentAttemptPayer,
	) (model.PaymentAttemptPayer, error)
}

// PaymentAttemptPayer persists payer and actor attribution of payment attempts.
type PaymentAttemptPayer interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) PaymentAttemptPayerConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) PaymentAttemptPayerTxQueryer
}

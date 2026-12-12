package paymentattemptpayerrp

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const uniquePaymentAttemptConstraint = "payment_attempt_payers_pkey"

const payerColumns = `
	payment_attempt_id,
	payer_type,
	business_partner_id,
	membership_id,
	actor_subject_id,
	created_at
`

// Create inserts the immutable payer record of a payment attempt.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	payer model.PaymentAttemptPayer,
) (model.PaymentAttemptPayer, error) {
	const op = "paymentattemptpayerrp.Create"

	err := payer.Validate()
	if err != nil {
		return model.PaymentAttemptPayer{}, cerr.InvalidArgument(fmt.Errorf("%s: %w", op, err))
	}

	if payer.CreatedAt.IsZero() {
		return model.PaymentAttemptPayer{}, cerr.InvalidArgument(
			fmt.Errorf("%s: %w: created_at is required", op, model.ErrInvalidPaymentAttemptPayer),
		)
	}

	const query = `
INSERT INTO payment_attempt_payers (
	payment_attempt_id,
	payer_type,
	business_partner_id,
	membership_id,
	actor_subject_id,
	created_at
)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING` + payerColumns

	created, err := postgres.QueryOne[model.PaymentAttemptPayer](
		ctx,
		q,
		"create payment attempt payer",
		query,
		payer.PaymentAttemptID,
		payer.PayerType,
		payer.BusinessPartnerID,
		payer.MembershipID,
		payer.ActorSubjectID,
		payer.CreatedAt,
	)
	if err != nil {
		if postgres.IsUniqueViolation(err, uniquePaymentAttemptConstraint) {
			return model.PaymentAttemptPayer{}, cerr.Conflict(
				fmt.Errorf("%s: payer already recorded for payment attempt", op),
			)
		}

		return model.PaymentAttemptPayer{}, fmt.Errorf("%s: %w", op, err)
	}

	return created, nil
}

// GetByPaymentAttemptID returns the payer record of a payment attempt.
func GetByPaymentAttemptID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	paymentAttemptID model.PaymentAttemptID,
) (model.PaymentAttemptPayer, error) {
	const query = `SELECT` + payerColumns + `FROM payment_attempt_payers WHERE payment_attempt_id = $1`

	return postgres.QueryOne[model.PaymentAttemptPayer](
		ctx,
		q,
		"get payment attempt payer by payment attempt id",
		query,
		paymentAttemptID,
	)
}

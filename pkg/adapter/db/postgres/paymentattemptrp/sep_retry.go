package paymentattemptrp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// CloseCheckoutSepPredecessor binds an already-recorded exact FC admission.
// The baseline trigger independently validates command receipt and ownership.
func CloseCheckoutSepPredecessor[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.PaymentAttemptID,
	admissionCommandID uuid.UUID,
	updatedAt time.Time,
) (model.PaymentAttempt, error) {
	const op = "paymentattemptrp.CloseCheckoutSepPredecessor"

	if id.IsZero() || admissionCommandID == uuid.Nil || updatedAt.IsZero() {
		return model.PaymentAttempt{}, cerr.InvalidArgument(fmt.Errorf("%s: predecessor, admission and time required", op))
	}

	const query = `
UPDATE payment_attempts
SET closed_by_sep_admission_command_id=$2,
    updated_at=CASE WHEN closed_by_sep_admission_command_id IS NULL THEN $3 ELSE updated_at END
WHERE id=$1 AND purpose='checkout_first_installment'
  AND (closed_by_sep_admission_command_id IS NULL OR closed_by_sep_admission_command_id=$2)
RETURNING` + paymentAttemptColumns

	row, err := postgres.QueryOne[model.PaymentAttempt](ctx, q, op, query, id, admissionCommandID, updatedAt.UTC())
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.PaymentAttempt{}, cerr.Conflict(fmt.Errorf("%s: admission cannot close this predecessor", op))
	}

	return row, err
}

// CreateSepReplacementWithItems inserts a distinct technical successor and its
// original economic snapshot. The caller's transaction is the atomic boundary.
func CreateSepReplacementWithItems[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	predecessorID model.PaymentAttemptID,
	admissionCommandID uuid.UUID,
	idempotencyKey string,
	createdAt time.Time,
) (model.PaymentAttempt, error) {
	const op = "paymentattemptrp.CreateSepReplacementWithItems"

	if predecessorID.IsZero() || admissionCommandID == uuid.Nil || strings.TrimSpace(idempotencyKey) == "" || createdAt.IsZero() {
		return model.PaymentAttempt{}, cerr.InvalidArgument(fmt.Errorf("%s: exact predecessor, admission and new operation required", op))
	}

	const query = `
INSERT INTO payment_attempts (
    contract_id,installment_id,amount_minor,currency,purpose,tenant_id,context_id,provider_code,
    success_return_url,failure_return_url,cancel_return_url,state,channel,idempotency_key,request_fingerprint,
    retry_of_attempt_id,replacement_sep_admission_command_id,financial_collection_obligation_id,created_at,updated_at
)
SELECT contract_id,installment_id,amount_minor,currency,purpose,tenant_id,context_id,provider_code,
       success_return_url,failure_return_url,cancel_return_url,'created',channel,$3,request_fingerprint,
       id,$2,financial_collection_obligation_id,$4,$4
FROM payment_attempts
WHERE id=$1 AND purpose='checkout_first_installment' AND closed_by_sep_admission_command_id=$2
RETURNING` + paymentAttemptColumns

	row, err := postgres.QueryOne[model.PaymentAttempt](ctx, q, op, query, predecessorID, admissionCommandID, idempotencyKey, createdAt.UTC())
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.PaymentAttempt{}, cerr.Conflict(fmt.Errorf("%s: admitted predecessor not found", op))
	}

	if err != nil {
		return model.PaymentAttempt{}, err
	}

	const copyItems = `
INSERT INTO payment_attempt_items (payment_attempt_id,item_type,source_id,amount_minor,effect,created_at)
SELECT $2,item_type,source_id,amount_minor,effect,$3 FROM payment_attempt_items WHERE payment_attempt_id=$1
`
	if _, err := q.Exec(ctx, copyItems, predecessorID, row.ID, createdAt.UTC()); err != nil {
		return model.PaymentAttempt{}, postgres.MapError(err)
	}

	items, err := listItemsByPaymentAttemptID(ctx, q, row.ID)
	if err != nil {
		return model.PaymentAttempt{}, err
	}

	return attachItems(row, items), nil
}

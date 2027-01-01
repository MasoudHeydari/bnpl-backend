package paymentattemptrp

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const paymentAttemptItemColumns = `
    id,
    payment_attempt_id,
    item_type,
    source_id,
    amount_minor,
    effect,
    created_at
`

func listItemsByPaymentAttemptID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	paymentAttemptID model.PaymentAttemptID,
) ([]model.PaymentAttemptItem, error) {
	const query = `SELECT` + paymentAttemptItemColumns + `
FROM payment_attempt_items
WHERE payment_attempt_id = $1
ORDER BY created_at ASC, id ASC
`
	const op = "paymentattemptrp.listItemsByPaymentAttemptID"

	rows, err := q.Query(ctx, query, paymentAttemptID)
	if err != nil {
		return nil, fmt.Errorf("%s: list payment attempt items by payment attempt id: %w", op, postgres.MapError(err))
	}

	defer rows.Close()

	return postgres.ValuesInto[model.PaymentAttemptItem](postgres.MustRows(rows))
}

func createItems[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	paymentAttemptID model.PaymentAttemptID,
	items []model.PaymentAttemptItem,
	createdAt time.Time,
) error {
	const op = "paymentattemptrp.createItems"

	if len(items) == 0 {
		return nil
	}

	if err := postgres.RequiredTimes(map[string]time.Time{
		"created_at": createdAt,
	}); err != nil {
		return err
	}

	itemTypes := make([]string, 0, len(items))
	sourceIDs := make([]uuid.UUID, 0, len(items))
	amounts := make([]int64, 0, len(items))
	effects := make([]string, 0, len(items))

	for _, item := range items {
		// PostgreSQL bigint cannot represent a larger unsigned amount.
		// Preserve the existing internal-error classification instead of integer wraparound.
		if item.AmountMinor > math.MaxInt64 {
			return cerr.InternalError(fmt.Errorf("%s: payment attempt item amount exceeds bigint", op))
		}

		itemTypes = append(itemTypes, string(item.ItemType))
		sourceIDs = append(sourceIDs, item.SourceID)
		amounts = append(amounts, int64(item.AmountMinor))
		effects = append(effects, string(item.Effect))
	}

	// All four arrays are built in one pass with identical cardinality. Preserve
	// input order while letting the existing row triggers, unique constraints
	// and deferred snapshot guard validate every immutable item in the Tx.
	const query = `
INSERT INTO payment_attempt_items (
    payment_attempt_id,
    item_type,
    source_id,
    amount_minor,
    effect,
    created_at
)
SELECT
    $1,
    item.item_type,
    item.source_id,
    item.amount_minor,
    item.effect,
    $6
FROM unnest(
    $2::text[],
    $3::uuid[],
    $4::bigint[],
    $5::text[]
) WITH ORDINALITY AS item(item_type, source_id, amount_minor, effect, ordinal)
ORDER BY item.ordinal
`
	affected, err := q.Exec(
		ctx,
		query,
		paymentAttemptID,
		itemTypes,
		sourceIDs,
		amounts,
		effects,
		createdAt,
	)
	if err != nil {
		return fmt.Errorf("%s: create payment attempt item: %w", op, postgres.MapError(err))
	}

	if affected != int64(len(items)) {
		return cerr.InternalError(fmt.Errorf("%s: incomplete payment attempt item insert", op))
	}

	return nil
}

func attachItems(attempt model.PaymentAttempt, items []model.PaymentAttemptItem) model.PaymentAttempt {
	for i := range items {
		items[i].PaymentAttemptID = attempt.ID
	}

	attempt.Items = items

	return attempt
}

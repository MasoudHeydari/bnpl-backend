package merchantsettlementinstallmentrp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	uniquePlanSequenceConstraint = "uq_merchant_settlement_installments_plan_sequence"
	uniqueIdempotencyConstraint  = "uq_merchant_settlement_installments_idempotency"
	emptyJSONObject              = `{}`
	maxClaimOwnerLength          = 256
)

// commercialCheckoutMatch is the exact durable completion of this contract's
// own purchase. Keep the identity and completion predicates identical for
// due selection and first financial dispatch; current source availability and
// checkout TTL do not invalidate historical completion. Aliases are c and cs.
const commercialCheckoutMatch = `cs.contract_id = c.id
  AND cs.decision_id = c.decision_id
  AND cs.customer_id = c.customer_id
  AND cs.merchant_profile_id = c.merchant_profile_id
  AND cs.merchant_outlet_id IS NOT DISTINCT FROM c.merchant_outlet_id
  AND cs.purchase_channel = c.purchase_channel
  AND cs.requested_amount_minor = c.requested_amount_minor
  AND cs.currency = c.currency
  AND ((c.point_checkout_session_id IS NULL AND cs.merchant_acceptance_point_id IS NULL)
       OR (c.point_checkout_session_id = cs.id AND cs.merchant_acceptance_point_id IS NOT NULL))
  AND cs.status = 'completed' AND cs.completed_at IS NOT NULL
  AND ((c.purchase_channel = 'payment_link' AND cs.completion_method = 'automatic')
       OR (c.purchase_channel IN ('online', 'pos') AND cs.completion_method = 'merchant_verified'
           AND cs.merchant_verified_at < cs.verification_deadline_at))`

const hasCommercialCheckout = `EXISTS (
    SELECT 1 FROM checkout_sessions cs WHERE ` + commercialCheckoutMatch + `
)`

// ErrInvalidClaimLimit indicates an invalid settlement claim batch size.
var ErrInvalidClaimLimit = errors.New("invalid merchant settlement claim limit")

// installmentColumns is the shared projection used by all queries.
const installmentColumns = `
	id,
	plan_id,
	sequence,
	share_bps,
	amount_minor,
	due_at,
	status,
	claim_owner,
	claim_until,
	claim_generation,
	claim_origin_status,
	pre_dispatch_attempt_count,
	next_dispatch_at,
	last_reconciled_at,
	next_reconcile_at,
	reconcile_attempt_count,
	dispatch_merchant_id,
	dispatch_entitlement_id,
	failed_at,
	idempotency_key,
	financial_settlement_instruction_id,
	financial_settlement_attempt_id,
	financial_settlement_allocation_id,
	payout_status_evidence,
	payout_status_history,
	payout_status_conflict,
	last_error_code,
	succeeded_at,
	metadata,
	created_at,
	updated_at
`

func metadataOrEmpty(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(emptyJSONObject)
	}

	return raw
}

func validateClaimParams(params repo.ClaimDueMerchantSettlementInstallmentsParams) error {
	const op = "merchantsettlementinstallmentrp.validateClaimParams"

	owner := strings.TrimSpace(params.ClaimOwner)
	if owner == "" {
		return cerr.InvalidArgument(errors.New("settlement claim owner is required"))
	}

	if len(owner) > maxClaimOwnerLength {
		return cerr.InvalidArgument(fmt.Errorf(
			"%s: claim owner must not exceed %d characters",
			op,
			maxClaimOwnerLength,
		))
	}

	if params.Limit <= 0 {
		return cerr.InvalidArgument(ErrInvalidClaimLimit, map[string]any{"limit": params.Limit})
	}

	if err := postgres.RequiredTime("now", params.Now); err != nil {
		return err
	}

	if err := postgres.RequiredTime("claim_until", params.ClaimUntil); err != nil {
		return err
	}

	if !params.ClaimUntil.After(params.Now) {
		return cerr.InvalidArgument(errors.New("settlement claim_until must be after now"))
	}

	return nil
}

// Create inserts a new settlement installment and returns the persisted row.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.CreateMerchantSettlementInstallmentParams,
) (model.MerchantSettlementInstallment, error) {
	const op = "merchantsettlementinstallmentrp.Create"

	row := model.MerchantSettlementInstallment{
		PlanID:         params.PlanID,
		Sequence:       params.Sequence,
		ShareBPS:       params.ShareBPS,
		AmountMinor:    params.AmountMinor,
		DueAt:          params.DueAt,
		Status:         params.Status,
		IdempotencyKey: params.IdempotencyKey,
		Metadata:       metadataOrEmpty(params.Metadata),
		CreatedAt:      params.CreatedAt,
		UpdatedAt:      params.CreatedAt,
	}
	if err := row.Validate(); err != nil {
		return model.MerchantSettlementInstallment{}, fmt.Errorf("%s: %w", op, err)
	}

	err := postgres.RequiredTimes(map[string]time.Time{
		"due_at":     params.DueAt,
		"created_at": params.CreatedAt,
	})
	if err != nil {
		return model.MerchantSettlementInstallment{}, err
	}

	const query = `
INSERT INTO merchant_settlement_installments (
	plan_id,
	sequence,
	share_bps,
	amount_minor,
	due_at,
	status,
	idempotency_key,
	metadata,
	created_at,
	updated_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9)
RETURNING` + installmentColumns

	installment, err := postgres.QueryOne[model.MerchantSettlementInstallment](
		ctx,
		q,
		"create merchant settlement installment",
		query,
		params.PlanID,
		params.Sequence,
		params.ShareBPS,
		params.AmountMinor,
		params.DueAt,
		params.Status,
		params.IdempotencyKey,
		metadataOrEmpty(params.Metadata),
		params.CreatedAt,
	)
	if err != nil {
		if postgres.IsUniqueViolation(err, uniquePlanSequenceConstraint) {
			return model.MerchantSettlementInstallment{}, cerr.Conflict(
				fmt.Errorf("%s: settlement installment sequence already exists", op),
			)
		}

		if postgres.IsUniqueViolation(err, uniqueIdempotencyConstraint) {
			return model.MerchantSettlementInstallment{}, cerr.Conflict(
				fmt.Errorf("%s: settlement installment idempotency key already exists", op),
			)
		}

		return model.MerchantSettlementInstallment{}, fmt.Errorf("%s: %w", op, err)
	}

	return installment, nil
}

// GetByID returns an installment by id.
func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantSettlementInstallmentID,
) (model.MerchantSettlementInstallment, error) {
	const query = `SELECT` + installmentColumns + `FROM merchant_settlement_installments WHERE id = $1`

	return postgres.QueryOne[model.MerchantSettlementInstallment](
		ctx,
		q,
		"get merchant settlement installment by id",
		query,
		id,
	)
}

// ListByPlanID returns installments for a plan ordered by sequence ASC.
func ListByPlanID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	planID model.MerchantSettlementPlanID,
) ([]model.MerchantSettlementInstallment, error) {
	const query = `
SELECT` + installmentColumns + `
FROM merchant_settlement_installments
WHERE plan_id = $1
ORDER BY sequence ASC`

	return postgres.QueryAll[model.MerchantSettlementInstallment](
		ctx,
		q,
		"list merchant settlement installments by plan id",
		query,
		planID,
	)
}

// ListDue returns claimable installments without locking them.
func ListDue[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	now time.Time,
	limit int,
) ([]model.MerchantSettlementInstallment, error) {
	if limit <= 0 {
		return nil, cerr.InvalidArgument(ErrInvalidClaimLimit, map[string]any{"limit": limit})
	}

	if err := postgres.RequiredTime("now", now); err != nil {
		return nil, err
	}

	const query = `
SELECT` + installmentColumns + `
FROM merchant_settlement_installments AS i
WHERE GREATEST(i.due_at, i.next_dispatch_at, i.claim_until) <= $1
  AND i.status IN ('pending', 'adjusted', 'claimed')
  AND LEFT(COALESCE(i.last_error_code, ''), 14) <> 'manual_review_'
  AND EXISTS (
      SELECT 1 FROM merchant_settlement_plans AS p
      INNER JOIN contracts AS c ON c.id = p.contract_id
      WHERE p.id = i.plan_id
        AND p.status IN ($2, $3)
        AND c.status IN ('active', 'completed', 'defaulted')
        AND ` + hasCommercialCheckout + `
        AND NOT EXISTS (
            SELECT 1 FROM merchant_settlement_refund_inbox AS r
            WHERE r.contract_id = p.contract_id AND r.applied_at IS NULL
        )
  )
  AND (
	i.status IN ($4, $5)
	OR (
		i.status = $6
		AND i.claim_until IS NOT NULL
		AND i.claim_until <= $1
	)
  )
ORDER BY GREATEST(i.due_at, i.next_dispatch_at, i.claim_until) ASC, i.id ASC
LIMIT $7`

	return postgres.QueryAll[model.MerchantSettlementInstallment](
		ctx,
		q,
		"list due merchant settlement installments",
		query,
		now,
		model.PendingMerchantSettlementPlanStatus,
		model.AdjustedMerchantSettlementPlanStatus,
		model.PendingMerchantSettlementInstallmentStatus,
		model.AdjustedMerchantSettlementInstallmentStatus,
		model.ClaimedMerchantSettlementInstallmentStatus,
		limit,
	)
}

// ListSent returns sent installments awaiting Financial Core reconciliation.
func ListSent[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	updatedBefore time.Time,
	limit int,
) ([]model.MerchantSettlementInstallment, error) {
	if limit <= 0 {
		return nil, cerr.InvalidArgument(ErrInvalidClaimLimit, map[string]any{"limit": limit})
	}

	if err := postgres.RequiredTime("updated_before", updatedBefore); err != nil {
		return nil, err
	}

	const query = `
SELECT` + installmentColumns + `
FROM merchant_settlement_installments
WHERE status = $1
  AND updated_at <= $2
ORDER BY updated_at ASC, id ASC
LIMIT $3`

	return postgres.QueryAll[model.MerchantSettlementInstallment](
		ctx,
		q,
		"list sent merchant settlement installments",
		query,
		model.SentMerchantSettlementInstallmentStatus,
		updatedBefore,
		limit,
	)
}

// LockByID returns an installment by id and locks it for update.
func LockByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantSettlementInstallmentID,
) (model.MerchantSettlementInstallment, error) {
	const query = `
SELECT` + installmentColumns + `
FROM merchant_settlement_installments
WHERE id = $1
FOR UPDATE`

	return postgres.QueryOne[model.MerchantSettlementInstallment](
		ctx,
		q,
		"lock merchant settlement installment by id",
		query,
		id,
	)
}

// LockCommercialCompletion requires the exact linked commercially complete
// checkout in the transaction authorizing a new financial operation. Lock the
// positive terminal completion row until authorization commits. The caller
// owns the plan and installment locks, also fencing contract cancellation.
func LockCommercialCompletion[Q postgres.Queryer](ctx context.Context, q Q, id model.MerchantSettlementInstallmentID) (bool, error) {
	const query = `SELECT cs.id
FROM merchant_settlement_installments i
JOIN merchant_settlement_plans p ON p.id = i.plan_id
JOIN contracts c ON c.id = p.contract_id
JOIN checkout_sessions cs ON ` + commercialCheckoutMatch + `
WHERE i.id = $1 AND c.status IN ('active', 'completed', 'defaulted')
  AND p.status IN ('pending', 'adjusted')
  AND NOT EXISTS (SELECT 1 FROM merchant_settlement_refund_inbox r WHERE r.contract_id = p.contract_id AND r.applied_at IS NULL)
ORDER BY cs.id LIMIT 1 FOR SHARE OF cs`
	type completionRow struct {
		ID model.CheckoutSessionID `db:"id"`
	}

	_, err := postgres.QueryOne[completionRow](ctx, q, "lock commercial checkout completion", query, id)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return false, nil
	}

	return err == nil, err
}

// ClaimDue leases due pending/adjusted/expired-claimed installments using
// FOR UPDATE SKIP LOCKED. This is the ClaimDueForSettlement worker entrypoint.
func ClaimDue[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.ClaimDueMerchantSettlementInstallmentsParams,
) ([]model.MerchantSettlementInstallment, error) {
	const op = "merchantsettlementinstallmentrp.ClaimDue"

	if err := validateClaimParams(params); err != nil {
		return nil, err
	}

	claimOwner := strings.TrimSpace(params.ClaimOwner)

	const query = `
WITH picked AS (
	SELECT i.id AS picked_id
	FROM merchant_settlement_installments AS i
	INNER JOIN merchant_settlement_plans AS p ON p.id = i.plan_id
	INNER JOIN contracts AS c ON c.id = p.contract_id
	WHERE GREATEST(i.due_at, i.next_dispatch_at, i.claim_until) <= $1
	  AND i.status IN ('pending', 'adjusted', 'claimed')
	  AND p.status IN ($2, $3)
	  AND c.status IN ('active', 'completed', 'defaulted')
	  AND ` + hasCommercialCheckout + `
	  AND LEFT(COALESCE(i.last_error_code, ''), 14) <> 'manual_review_'
	  AND (
		i.status IN ($4, $5)
		OR (
			i.status = $6
			AND i.claim_until IS NOT NULL
			AND i.claim_until <= $1
		)
	  )
	  AND (i.claim_until IS NULL OR i.claim_until <= $1)
	  AND NOT EXISTS (
		SELECT 1 FROM merchant_settlement_refund_inbox r
		WHERE r.contract_id = p.contract_id AND r.applied_at IS NULL
	  )
	ORDER BY GREATEST(i.due_at, i.next_dispatch_at, i.claim_until) ASC, i.id ASC
	LIMIT $7
	FOR UPDATE OF i SKIP LOCKED
)
UPDATE merchant_settlement_installments AS si
SET
	status = $6,
	claim_owner = $8,
	claim_until = $9,
	claim_generation = si.claim_generation + 1,
	updated_at = GREATEST(si.updated_at, $1)
FROM picked
WHERE si.id = picked.picked_id
RETURNING` + installmentColumns

	rows, err := postgres.QueryAll[model.MerchantSettlementInstallment](
		ctx,
		q,
		"claim due merchant settlement installments",
		query,
		params.Now,
		model.PendingMerchantSettlementPlanStatus,
		model.AdjustedMerchantSettlementPlanStatus,
		model.PendingMerchantSettlementInstallmentStatus,
		model.AdjustedMerchantSettlementInstallmentStatus,
		model.ClaimedMerchantSettlementInstallmentStatus,
		params.Limit,
		claimOwner,
		params.ClaimUntil,
	)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return rows, nil
}

// ReleaseUndispatchedClaim restores only the precise pre-dispatch lease.
// Financial execution and journal rows are checked without taking their locks:
// the caller holds the Plan and Installment locks that also fence the atomic
// command/MarkSent commit. An uncommitted dispatcher waiting on the plan must
// recheck the revoked lease before it can commit.
func ReleaseUndispatchedClaim[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.ReleaseUndispatchedMerchantSettlementClaimParams,
) (model.MerchantSettlementInstallment, error) {
	const op = "merchantsettlementinstallmentrp.ReleaseUndispatchedClaim"

	if params.ID.IsZero() || strings.TrimSpace(params.ClaimOwner) == "" || params.ClaimGeneration <= 0 ||
		params.CommandID == uuid.Nil || params.ReceiptID == uuid.Nil || params.BindingID == uuid.Nil {
		return model.MerchantSettlementInstallment{}, cerr.InvalidArgument(fmt.Errorf("%s: incomplete release identity", op))
	}

	err := postgres.RequiredTime("updated_at", params.UpdatedAt)
	if err != nil {
		return model.MerchantSettlementInstallment{}, err
	}

	if (params.RetryAt == nil) != (params.RetryReason == "") ||
		(params.RetryAt != nil && (!params.RetryAt.After(params.UpdatedAt) || params.RetryAt.After(params.UpdatedAt.Add(time.Hour)) || params.ReviewReason != "")) ||
		(params.CountFailure && params.RetryAt == nil) {
		return model.MerchantSettlementInstallment{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid retry schedule", op))
	}

	const query = `
UPDATE merchant_settlement_installments AS i
SET
    status = i.claim_origin_status,
    claim_owner = NULL,
    claim_until = NULL,
    pre_dispatch_attempt_count = CASE WHEN $11::boolean AND i.pre_dispatch_attempt_count < 9223372036854775807
        THEN i.pre_dispatch_attempt_count + 1 ELSE i.pre_dispatch_attempt_count END,
    next_dispatch_at = CASE WHEN $8::text <> '' THEN NULL ELSE COALESCE($9::timestamptz, i.next_dispatch_at) END,
    last_error_code = COALESCE(NULLIF($8::text, ''), NULLIF($10::text, ''), i.last_error_code),
    updated_at = GREATEST(i.updated_at, $4::timestamptz)
WHERE i.id = $1
    AND i.status = 'claimed'
    AND i.claim_owner = $2
    AND i.claim_generation = $3
    AND i.claim_origin_status IN ('pending', 'adjusted')
    AND i.dispatch_merchant_id IS NULL
    AND i.dispatch_entitlement_id IS NULL
    AND i.financial_settlement_instruction_id IS NULL
    AND i.financial_settlement_attempt_id IS NULL
    AND i.financial_settlement_allocation_id IS NULL
    AND NOT EXISTS (
        SELECT 1 FROM financial_command_executions AS e
        WHERE e.command_id = $5
    )
    AND NOT EXISTS (
        SELECT 1 FROM admin_command_receipts AS r
        WHERE r.command_id IN ($5, $6, $7)
    )
RETURNING` + installmentColumns
	row, err := postgres.QueryOne[model.MerchantSettlementInstallment](
		ctx,
		q,
		"release undispatched settlement claim",
		query,
		params.ID,
		params.ClaimOwner,
		params.ClaimGeneration,
		params.UpdatedAt,
		params.CommandID,
		params.ReceiptID,
		params.BindingID,
		params.ReviewReason,
		params.RetryAt,
		params.RetryReason,
		params.CountFailure,
	)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return model.MerchantSettlementInstallment{}, cerr.Conflict(fmt.Errorf("%s: claim is stale or committed financial evidence exists", op))
	}

	return row, err
}

// ClaimReconciliation leases due status lookups by advancing their next-poll
// time in the same statement that selects the rows. It never rewrites UpdatedAt.
func ClaimReconciliation[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	now time.Time,
	delay time.Duration,
	limit int,
) ([]model.MerchantSettlementInstallment, error) {
	if limit <= 0 {
		return nil, cerr.InvalidArgument(ErrInvalidClaimLimit, map[string]any{"limit": limit})
	}

	if err := postgres.RequiredTime("now", now); err != nil {
		return nil, err
	}

	const query = `
WITH picked AS (
	SELECT i.id AS picked_id FROM merchant_settlement_installments i
	INNER JOIN merchant_settlement_plans p ON p.id = i.plan_id
	INNER JOIN contracts c ON c.id = p.contract_id
	WHERE i.next_reconcile_at <= $1
	  AND (i.status = 'sent' OR (i.status = 'succeeded' AND i.financial_settlement_allocation_id IS NOT NULL
	    AND COALESCE(i.payout_status_evidence->>'status', '') <> 'reversed'))
	ORDER BY i.next_reconcile_at, i.id
	LIMIT $2
	FOR UPDATE OF i SKIP LOCKED
)
UPDATE merchant_settlement_installments AS si
SET last_reconciled_at = $1,
	next_reconcile_at = $1 + (
		LEAST(3600::double precision, GREATEST(15::double precision, $3::double precision)
			* power(2, LEAST(si.reconcile_attempt_count, 8))
			+ get_byte(uuid_send(si.id), 0)::double precision / 25) * INTERVAL '1 second'
	),
	reconcile_attempt_count = si.reconcile_attempt_count + 1
FROM picked WHERE si.id = picked.picked_id
RETURNING` + installmentColumns

	return postgres.QueryAll[model.MerchantSettlementInstallment](
		ctx,
		q,
		"claim merchant settlement reconciliation",
		query,
		now,
		limit,
		delay.Seconds(),
	)
}

// MarkSent moves a row claimed by claimOwner to sent and releases the lease.
func MarkSent[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.MarkMerchantSettlementInstallmentSentParams,
) (model.MerchantSettlementInstallment, error) {
	const op = "merchantsettlementinstallmentrp.MarkSent"

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": params.UpdatedAt})
	if err != nil {
		return model.MerchantSettlementInstallment{}, err
	}

	const query = `
UPDATE merchant_settlement_installments AS si
SET
	status = $2,
	claim_owner = NULL,
	claim_until = NULL,
	next_dispatch_at = NULL,
	financial_settlement_instruction_id = COALESCE(si.financial_settlement_instruction_id, $3::text),
	financial_settlement_attempt_id = COALESCE(si.financial_settlement_attempt_id, $4::text),
	financial_settlement_allocation_id = COALESCE(si.financial_settlement_allocation_id, $13::text),
	last_error_code = CASE
		WHEN $13::text IS NOT NULL AND si.last_error_code = 'manual_review_retry_budget_exhausted' THEN NULL
		WHEN LEFT(COALESCE(si.last_error_code, ''), 19) = 'pre_dispatch_retry_' THEN NULL
		ELSE si.last_error_code
	END,
	dispatch_merchant_id = COALESCE(si.dispatch_merchant_id, NULLIF($9::text, '')),
	dispatch_entitlement_id = COALESCE(si.dispatch_entitlement_id, NULLIF($10::text, '')),
	next_reconcile_at = CASE
		WHEN si.status = $2 AND si.last_reconciled_at IS NULL THEN LEAST(si.next_reconcile_at, $11::timestamptz)
		ELSE COALESCE(si.next_reconcile_at, $11::timestamptz)
	END,
	updated_at = GREATEST(si.updated_at, $5::timestamptz)
WHERE si.id = $1
  AND si.claim_generation = $8::bigint AND $8::bigint > 0
  AND si.reconcile_attempt_count = $12::integer
  AND (
	(si.status = $6 AND si.claim_owner = $7 AND si.claim_until > $5::timestamptz
		AND $9::text <> '' AND $10::text <> '' AND $11::timestamptz IS NOT NULL
		AND EXISTS (SELECT 1 FROM merchant_settlement_plans p JOIN contracts c ON c.id = p.contract_id
		    WHERE p.id = si.plan_id AND p.status IN ('pending', 'adjusted')
		      AND c.status IN ('active', 'completed', 'defaulted') AND ` + hasCommercialCheckout + `)
		AND NOT EXISTS (
			SELECT 1 FROM merchant_settlement_plans p
			JOIN merchant_settlement_refund_inbox r ON r.contract_id = p.contract_id
			WHERE p.id = si.plan_id AND r.applied_at IS NULL
		))
	OR (si.status = $2 AND $3::text IS NOT NULL AND $9::text = '' AND $10::text = ''
		AND (si.financial_settlement_instruction_id IS NULL OR si.financial_settlement_instruction_id = $3::text)
		AND (si.financial_settlement_attempt_id IS NULL OR si.financial_settlement_attempt_id = $4::text)
		AND (si.financial_settlement_allocation_id IS NULL OR si.financial_settlement_allocation_id = $13::text))
  )
RETURNING` + installmentColumns

	var reconcileAt *time.Time
	if !params.ReconcileAt.IsZero() {
		reconcileAt = &params.ReconcileAt
	}

	row, err := postgres.QueryOne[model.MerchantSettlementInstallment](
		ctx,
		q,
		"mark merchant settlement installment sent",
		query,
		params.ID,
		model.SentMerchantSettlementInstallmentStatus,
		postgres.Nullable(params.FinancialSettlementInstructionID),
		postgres.Nullable(params.FinancialSettlementAttemptID),
		params.UpdatedAt,
		model.ClaimedMerchantSettlementInstallmentStatus,
		strings.TrimSpace(params.ClaimOwner),
		params.ClaimGeneration,
		strings.TrimSpace(params.DispatchMerchantID),
		strings.TrimSpace(params.DispatchEntitlementID),
		reconcileAt,
		params.ReconcileGeneration,
		postgres.Nullable(params.FinancialSettlementAllocationID),
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.MerchantSettlementInstallment{}, cerr.Conflict(
				fmt.Errorf("%s: installment is not claimed by this owner", op),
			)
		}

		return model.MerchantSettlementInstallment{}, err
	}

	return row, nil
}

// MarkSucceeded records authoritative FC success and releases any lease.
func MarkSucceeded[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.MarkMerchantSettlementInstallmentSucceededParams,
) (model.MerchantSettlementInstallment, error) {
	const op = "merchantsettlementinstallmentrp.MarkSucceeded"

	err := postgres.RequiredTimes(map[string]time.Time{
		"succeeded_at": params.SucceededAt,
		"updated_at":   params.UpdatedAt,
	})
	if err != nil {
		return model.MerchantSettlementInstallment{}, err
	}

	const query = `
UPDATE merchant_settlement_installments
SET
	status = $2,
	claim_owner = NULL,
	claim_until = NULL,
	financial_settlement_instruction_id = COALESCE($3::text, financial_settlement_instruction_id),
	financial_settlement_attempt_id = COALESCE($4::text, financial_settlement_attempt_id),
	last_error_code = NULL,
	succeeded_at = $5::timestamptz,
	updated_at = $6::timestamptz
WHERE id = $1
  AND status = $7
  AND NULLIF($3::text, '') IS NOT NULL
  AND (financial_settlement_instruction_id IS NULL OR financial_settlement_instruction_id = $3::text)
  AND (financial_settlement_attempt_id IS NULL OR financial_settlement_attempt_id = $4::text)
RETURNING` + installmentColumns

	row, err := postgres.QueryOne[model.MerchantSettlementInstallment](
		ctx,
		q,
		"mark merchant settlement installment succeeded",
		query,
		params.ID,
		model.SucceededMerchantSettlementInstallmentStatus,
		postgres.Nullable(params.FinancialSettlementInstructionID),
		postgres.Nullable(params.FinancialSettlementAttemptID),
		params.SucceededAt,
		params.UpdatedAt,
		model.SentMerchantSettlementInstallmentStatus,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.MerchantSettlementInstallment{}, cerr.Conflict(
				fmt.Errorf("%s: installment is not eligible to succeed", op),
			)
		}

		return model.MerchantSettlementInstallment{}, err
	}

	return row, nil
}

// MarkFailed records a failed attempt and releases any lease.
func MarkFailed[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	params repo.MarkMerchantSettlementInstallmentFailedParams,
) (model.MerchantSettlementInstallment, error) {
	const op = "merchantsettlementinstallmentrp.MarkFailed"

	if strings.TrimSpace(params.ErrorCode) == "" {
		return model.MerchantSettlementInstallment{}, fmt.Errorf("%s: error code is required", op)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": params.UpdatedAt, "failed_at": params.FailedAt})
	if err != nil {
		return model.MerchantSettlementInstallment{}, err
	}

	const query = `
UPDATE merchant_settlement_installments
SET
	status = $2,
	claim_owner = NULL,
	claim_until = NULL,
	last_error_code = $3::text,
	updated_at = $4::timestamptz,
	failed_at = $6::timestamptz,
	financial_settlement_instruction_id = $7::text,
	financial_settlement_attempt_id = COALESCE(NULLIF($8::text, ''), financial_settlement_attempt_id)
WHERE id = $1
  AND status = $5
  AND $7::text <> ''
  AND (financial_settlement_instruction_id IS NULL OR financial_settlement_instruction_id = $7::text)
  AND (financial_settlement_attempt_id IS NULL OR financial_settlement_attempt_id = $8::text)
RETURNING` + installmentColumns

	row, err := postgres.QueryOne[model.MerchantSettlementInstallment](
		ctx,
		q,
		"mark merchant settlement installment failed",
		query,
		params.ID,
		model.FailedMerchantSettlementInstallmentStatus,
		params.ErrorCode,
		params.UpdatedAt,
		model.SentMerchantSettlementInstallmentStatus,
		params.FailedAt,
		params.FinancialSettlementInstructionID,
		params.FinancialSettlementAttemptID,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.MerchantSettlementInstallment{}, cerr.Conflict(
				fmt.Errorf("%s: installment is not eligible to fail", op),
			)
		}

		return model.MerchantSettlementInstallment{}, err
	}

	return row, nil
}

// MarkCanceled cancels a pending, adjusted, or failed installment.
func MarkCanceled[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantSettlementInstallmentID,
	updatedAt time.Time,
) (model.MerchantSettlementInstallment, error) {
	const op = "merchantsettlementinstallmentrp.MarkCanceled"

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": updatedAt})
	if err != nil {
		return model.MerchantSettlementInstallment{}, err
	}

	const query = `
UPDATE merchant_settlement_installments
SET
	status = $2,
	claim_owner = NULL,
	claim_until = NULL,
	next_dispatch_at = CASE WHEN $2 = 'canceled' THEN NULL ELSE next_dispatch_at END,
	updated_at = $3
WHERE id = $1
  AND status IN ($4, $5)
RETURNING` + installmentColumns

	row, err := postgres.QueryOne[model.MerchantSettlementInstallment](
		ctx,
		q,
		"mark merchant settlement installment canceled",
		query,
		id,
		model.CanceledMerchantSettlementInstallmentStatus,
		updatedAt,
		model.PendingMerchantSettlementInstallmentStatus,
		model.AdjustedMerchantSettlementInstallmentStatus,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.MerchantSettlementInstallment{}, cerr.Conflict(
				fmt.Errorf("%s: installment is not eligible to cancel", op),
			)
		}

		return model.MerchantSettlementInstallment{}, err
	}

	return row, nil
}

// AdjustAmount revises the amount of an unpaid installment and marks it adjusted.
func AdjustAmount[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantSettlementInstallmentID,
	amountMinor uint64,
	updatedAt time.Time,
) (model.MerchantSettlementInstallment, error) {
	const op = "merchantsettlementinstallmentrp.AdjustAmount"

	if err := model.ValidateNonNegativeAmountMinor(amountMinor); err != nil {
		return model.MerchantSettlementInstallment{}, fmt.Errorf("%s: %w", op, err)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": updatedAt})
	if err != nil {
		return model.MerchantSettlementInstallment{}, err
	}

	const query = `
UPDATE merchant_settlement_installments
SET
	status = $2,
	amount_minor = $3,
	claim_owner = NULL,
	claim_until = NULL,
	updated_at = $4
WHERE id = $1
  AND status IN ($5, $6)
RETURNING` + installmentColumns

	row, err := postgres.QueryOne[model.MerchantSettlementInstallment](
		ctx,
		q,
		"adjust merchant settlement installment amount",
		query,
		id,
		model.AdjustedMerchantSettlementInstallmentStatus,
		amountMinor,
		updatedAt,
		model.PendingMerchantSettlementInstallmentStatus,
		model.AdjustedMerchantSettlementInstallmentStatus,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.MerchantSettlementInstallment{}, cerr.Conflict(
				fmt.Errorf("%s: installment amount cannot be rewritten", op),
			)
		}

		return model.MerchantSettlementInstallment{}, err
	}

	return row, nil
}

// UpdateStatus performs a lease-releasing lifecycle change without extra evidence.
func UpdateStatus[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.MerchantSettlementInstallmentID,
	status model.MerchantSettlementInstallmentStatus,
	updatedAt time.Time,
) (model.MerchantSettlementInstallment, error) {
	const op = "merchantsettlementinstallmentrp.UpdateStatus"

	switch status {
	case model.PendingMerchantSettlementInstallmentStatus,
		model.CanceledMerchantSettlementInstallmentStatus,
		model.AdjustedMerchantSettlementInstallmentStatus:
	default:
		return model.MerchantSettlementInstallment{}, fmt.Errorf(
			"%s: status %q requires a dedicated transition method",
			op,
			status,
		)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": updatedAt})
	if err != nil {
		return model.MerchantSettlementInstallment{}, err
	}

	const query = `
UPDATE merchant_settlement_installments
SET
	status = $2,
	claim_owner = NULL,
	claim_until = NULL,
	next_dispatch_at = CASE WHEN $2 = 'canceled' THEN NULL ELSE next_dispatch_at END,
	updated_at = $3
WHERE id = $1
  AND status IN ($4, $5)
RETURNING` + installmentColumns

	row, err := postgres.QueryOne[model.MerchantSettlementInstallment](
		ctx,
		q,
		"update merchant settlement installment status",
		query,
		id,
		status,
		updatedAt,
		model.PendingMerchantSettlementInstallmentStatus,
		model.AdjustedMerchantSettlementInstallmentStatus,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.MerchantSettlementInstallment{}, cerr.Conflict(
				fmt.Errorf("%s: installment status cannot change", op),
			)
		}

		return model.MerchantSettlementInstallment{}, err
	}

	return row, nil
}

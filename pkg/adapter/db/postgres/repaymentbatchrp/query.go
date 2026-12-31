package repaymentbatchrp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/repaymentselection"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const columns = `
	id, customer_id, external_customer_id, idempotency_key, snapshot, currency,
	total_amount_minor, status, financial_collection_payment_id, snapshot_revision, last_aggregate_revision,
next_reconciliation_at, reconciliation_generation, reconciliation_consecutive_failures, last_reason_code, version, created_at, updated_at,
	start_idempotency_key, start_fingerprint, start_request, snapshot_fingerprint, snapshot_accepted_at, snapshot_expires_at, released_at
`

// GetByID loads the durable snapshot without advancing its lifecycle.
func GetByID[Q postgres.Queryer](ctx context.Context, q Q, id uuid.UUID) (repo.RepaymentBatchRow, error) {
	const query = `SELECT` + columns + ` FROM repayment_batches WHERE id=$1`
	return postgres.QueryOne[repo.RepaymentBatchRow](ctx, q, "get repayment batch", query, id)
}

// GetByCustomerAndIdempotencyKey supports safe replay without generating a
// second payment collection for the same logical customer request.
func LockByID[Q postgres.Queryer](ctx context.Context, q Q, id uuid.UUID) (repo.RepaymentBatchRow, error) {
	const query = `SELECT` + columns + ` FROM repayment_batches WHERE id=$1 FOR UPDATE`
	return postgres.QueryOne[repo.RepaymentBatchRow](ctx, q, "lock repayment batch", query, id)
}

func GetByCustomerAndIdempotencyKey[Q postgres.Queryer](
	ctx context.Context, q Q, customerID model.CustomerID, key string,
) (repo.RepaymentBatchRow, error) {
	const query = `SELECT` + columns + ` FROM repayment_batches
	WHERE customer_id=$1 AND idempotency_key=$2`
	return postgres.QueryOne[repo.RepaymentBatchRow](ctx, q, "get batch by idempotency key", query, customerID, key)
}

// ClaimReconciliationDue reserves scheduling work in a short transaction.
// Moving the due time before RPC prevents poison rows and crashes from
// starving the queue. The immutable snapshot and claims are not changed.
func ClaimReconciliationDue[Q postgres.Queryer](
	ctx context.Context, q Q, now, claimUntil time.Time, limit int,
) ([]repo.CollectionReconciliationClaim, error) {
	const op = "repaymentbatchrp.ClaimReconciliationDue"
	if limit < 1 || now.IsZero() || !claimUntil.After(now) {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: invalid reconciliation claim bounds", op))
	}

	const query = `WITH candidates AS (
SELECT id FROM repayment_batches
WHERE next_reconciliation_at <= $1
AND status IN ('created','prepared','starting','requires_action','reconciling','accounting_pending')
ORDER BY next_reconciliation_at,id LIMIT $3 FOR UPDATE SKIP LOCKED
), claimed AS (
UPDATE repayment_batches b
SET reconciliation_generation=b.reconciliation_generation+1,next_reconciliation_at=$2,version=b.version+1
FROM candidates c WHERE b.id=c.id
RETURNING b.id AS batch_id,b.reconciliation_generation AS generation,b.next_reconciliation_at AS claim_until,
 b.reconciliation_consecutive_failures AS consecutive_failures
)
SELECT batch_id,generation,claim_until,consecutive_failures FROM claimed`
	return postgres.QueryAll[repo.CollectionReconciliationClaim](ctx, q, "claim repayment batches due", query, now.UTC(), claimUntil.UTC(), limit)
}

// ScheduleReconciliationClaim only updates the exact outstanding reservation.
// A later claim, an authoritative business transition, or a direct API retry
// may have replaced the due time. Never overwrite their newer schedule.
func ScheduleReconciliationClaim[Q postgres.Queryer](
	ctx context.Context, q Q, claim repo.CollectionReconciliationClaim, retryAt time.Time, reason string,
) (bool, error) {
	const op = "repaymentbatchrp.ScheduleReconciliationClaim"
	if claim.BatchID == uuid.Nil || claim.Generation <= 0 || claim.ConsecutiveFailures < 0 || claim.ClaimUntil.IsZero() || retryAt.IsZero() || reason == "" {
		return false, cerr.InvalidArgument(fmt.Errorf("%s: invalid reconciliation retry", op))
	}

	const query = `UPDATE repayment_batches SET next_reconciliation_at=$4,reconciliation_retry_reason=$5,
reconciliation_consecutive_failures=reconciliation_consecutive_failures+1,version=version+1
WHERE id=$1 AND reconciliation_generation=$2 AND next_reconciliation_at=$3
AND reconciliation_consecutive_failures=$6
AND status IN ('created','prepared','starting','requires_action','reconciling','accounting_pending')`
	affected, err := q.Exec(
		ctx,
		query,
		claim.BatchID,
		claim.Generation,
		claim.ClaimUntil.UTC(),
		retryAt.UTC(),
		reason,
		claim.ConsecutiveFailures,
	)
	if err != nil {
		return false, err
	}

	if affected == 1 {
		return true, nil
	}

	if affected != 0 {
		return false, fmt.Errorf("%s: unexpected affected row count: %d", op, affected)
	}

	current, err := LockByID(ctx, q, claim.BatchID)
	if err != nil {
		return false, err
	}

	if !claim.Matches(current) || current.Status.IsTerminal() || current.Status == model.ManualReviewRepaymentBatchStatus {
		return false, nil
	}

	return false, cerr.Conflict(fmt.Errorf("%s: outstanding reconciliation claim was not scheduled", op))
}

// Create reserves all installment identities in the SAME local database tx
// that stores the snapshot. An overlapping payment attempt cannot reserve the
// same installment in another batch while these claims remain present.
func Create[Q postgres.Queryer](
	ctx context.Context, q Q, row repo.RepaymentBatchRow, installments []model.InstallmentID,
) (repo.RepaymentBatchRow, error) {
	if row.ID == uuid.Nil || row.CustomerID.IsZero() || row.ExternalCustomerID.IsZero() ||
		row.IdempotencyKey == "" || len(row.Snapshot) == 0 || row.TotalAmountMinor == 0 ||
		!row.Currency.IsValid() || row.Status != model.CreatedRepaymentBatchStatus ||
		len(installments) == 0 || row.CreatedAt.IsZero() || row.UpdatedAt.IsZero() {
		return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("invalid repayment batch creation"))
	}
	// Lock the customer before taking installment locks. This serializes
	// snapshot claim validation against other customer-scoped BNPL commands,
	// and ensures the final overdue sweep is checked under the same lock.
	type customerLock struct {
		ID                 model.CustomerID         `db:"id"`
		ExternalCustomerID model.ExternalCustomerID `db:"external_customer_id"`
	}
	const lockCustomer = `SELECT id,external_customer_id FROM customer_profiles WHERE id=$1 FOR UPDATE`
	customer, err := postgres.QueryOne[customerLock](
		ctx, q, "lock repayment customer", lockCustomer, row.CustomerID,
	)
	if err != nil {
		return repo.RepaymentBatchRow{}, err
	}

	if customer.ExternalCustomerID != row.ExternalCustomerID {
		return repo.RepaymentBatchRow{}, cerr.Conflict(fmt.Errorf("batch customer financial identity changed"))
	}

	const query = `
	INSERT INTO repayment_batches(
		id,customer_id,external_customer_id,idempotency_key,snapshot,currency,
		total_amount_minor,status,next_reconciliation_at,created_at,updated_at
	) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
	RETURNING` + columns
	stored, err := postgres.QueryOne[repo.RepaymentBatchRow](
		ctx, q, "create repayment batch", query, row.ID, row.CustomerID, row.ExternalCustomerID,
		row.IdempotencyKey, row.Snapshot, row.Currency, row.TotalAmountMinor, row.Status,
		row.NextReconciliationAt, row.CreatedAt, row.UpdatedAt,
	)
	if err != nil {
		return repo.RepaymentBatchRow{}, err
	}

	// Revalidate the customer-selected snapshot against authoritative BNPL
	// installment and contract rows under locks. FC still verifies its own
	// receivables and registered distribution relationships independently.
	var plan collectionpayment.Plan
	if err := json.Unmarshal(row.Snapshot, &plan); err != nil {
		return repo.RepaymentBatchRow{}, err
	}

	if err := plan.Validate(); err != nil {
		return repo.RepaymentBatchRow{}, err
	}

	if plan.ID != row.ID || plan.CustomerID != row.CustomerID || plan.ExternalCustomerID != row.ExternalCustomerID || plan.TotalMinor != row.TotalAmountMinor ||
		plan.Currency != row.Currency || len(plan.Items) != len(installments) {
		return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("batch snapshot identity or total mismatch"))
	}

	// Recheck customer-wide overdue inclusion INSIDE the claim transaction.
	// Preflight customer selection can race with activation or due transitions;
	// it is never final authority for a persisted repayment batch.
	seen := make(map[model.InstallmentID]struct{}, len(installments))
	for _, id := range installments {
		seen[id] = struct{}{}
	}
	location, err := time.LoadLocation("Asia/Tehran")
	if err != nil {
		return repo.RepaymentBatchRow{}, fmt.Errorf("load repayment business location: %w", err)
	}

	if plan.SinglePaymentChannel != nil {
		next, err := installmentrp.ListNextPayablePerContractByCustomerID(ctx, q, row.CustomerID)
		if err != nil {
			return repo.RepaymentBatchRow{}, err
		}

		if err := repaymentselection.RequireSinglePriorityInstallment(seen, next, row.CreatedAt); err != nil {
			return repo.RepaymentBatchRow{}, err
		}
	} else {
		due, err := installmentrp.ListDueUnpaidByCustomerID(ctx, q, row.CustomerID, row.CreatedAt)
		if err != nil {
			return repo.RepaymentBatchRow{}, err
		}

		if err := repaymentselection.RequireAllOverdueInstallments(seen, due, row.CreatedAt, location); err != nil {
			return repo.RepaymentBatchRow{}, err
		}
	}

	// Validate every selected contract's entire installment sequence, not
	// only the selected rows, after the customer lock and before claiming.
	schedules := make(map[model.ContractID]struct{})
	for _, item := range plan.Items {
		if _, checked := schedules[item.ContractID]; checked {
			continue
		}

		schedule, err := installmentrp.LockByContractID(ctx, q, item.ContractID)
		if err != nil {
			return repo.RepaymentBatchRow{}, err
		}

		if err := repaymentselection.RequireConsecutiveInstallments(
			seen, schedule,
		); err != nil {
			return repo.RepaymentBatchRow{}, err
		}
		schedules[item.ContractID] = struct{}{}
	}

	seen = make(map[model.InstallmentID]struct{}, len(installments))
	// Active claims are rows with released_at IS NULL. The partial unique index
	// enforces at most one active claim per installment without Runtime DELETE.
	const claim = `INSERT INTO repayment_batch_installment_claims(
		installment_id,batch_id,created_at,released_at
	) VALUES($1,$2,$3,NULL)`
	for index, id := range installments {
		if id.IsZero() {
			return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("missing installment id"))
		}

		if _, ok := seen[id]; ok {
			return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("duplicate installment claim"))
		}

		seen[id] = struct{}{}
		item := plan.Items[index]
		if item.InstallmentID != id {
			return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("installment order mismatch"))
		}

		if err := validateCurrentObligation(ctx, q, plan, item); err != nil {
			return repo.RepaymentBatchRow{}, err
		}

		if _, err := q.Exec(ctx, claim, id, stored.ID, row.CreatedAt); err != nil {
			if postgres.IsUniqueViolation(err, "uq_repayment_batch_claims_active_installment") {
				return repo.RepaymentBatchRow{}, cerr.Conflict(fmt.Errorf("an unresolved collection already owns installment"))
			}
			return repo.RepaymentBatchRow{}, fmt.Errorf("reserve installment for batch: %w", postgres.MapError(err))
		}
	}
	return stored, nil
}

// validateCurrentObligation is shared by initial claims and first Start.
// The customer lock is held by both callers. Replays of already authorized
// financial commands never re-evaluate the historical accepted debt.
func validateCurrentObligation[Q postgres.Queryer](ctx context.Context, q Q, plan collectionpayment.Plan, item collectionpayment.Item) error {
	id := item.InstallmentID
	type lockedInstallment struct {
		ID                   model.InstallmentID                  `db:"id"`
		PrincipalAmountMinor uint64                               `db:"principal_amount_minor"`
		UpfrontAmountMinor   uint64                               `db:"upfront_amount_minor"`
		PaidAmountMinor      uint64                               `db:"paid_amount_minor"`
		Currency             model.Currency                       `db:"currency"`
		EntitlementID        *model.ExternalMerchantEntitlementID `db:"financial_merchant_entitlement_id"`
		ContractID           model.ContractID                     `db:"contract_id"`
		CreditAccountID      model.CreditAccountID                `db:"credit_account_id"`
		CustomerID           model.CustomerID                     `db:"customer_id"`
		ExternalMerchantID   model.ExternalMerchantID             `db:"external_merchant_id"`
		CreditKind           model.CreditKind                     `db:"credit_kind"`
	}
	const lock = `SELECT i.id,i.principal_amount_minor,i.upfront_amount_minor,i.paid_amount_minor,i.currency,i.contract_id,
	       c.credit_account_id,c.customer_id,m.external_merchant_id,a.credit_kind,c.financial_merchant_entitlement_id
	FROM installments i
	JOIN contracts c ON c.id=i.contract_id
	JOIN merchant_profiles m ON m.id=c.merchant_profile_id
	JOIN credit_accounts a ON a.id=c.credit_account_id
	WHERE i.id=$1 AND i.status IN ('scheduled','due','overdue') AND c.status='active'
	AND i.customer_id=c.customer_id AND i.merchant_profile_id=c.merchant_profile_id
	AND i.currency=c.currency AND c.currency=a.currency
	FOR UPDATE OF i,c,a`
	type blockingRow struct {
		Blocked bool `db:"blocked"`
	}
	const blocking = `SELECT EXISTS (
		SELECT 1 FROM payment_attempts
		WHERE installment_id=$1 AND (
			state IN ('created','submitted','reconciliation_required','manual_review_required','succeeded')
			OR (state IN ('failed','canceled','expired') AND NOT financial_outcome_resolved AND NOT (
				(state='canceled' AND purpose='installment_repayment' AND COALESCE(failure_code,'')='session_creation_retry_exhausted'
					AND submitted_at IS NULL AND (payment_url IS NULL OR btrim(payment_url)=''))
				OR (state='expired' AND purpose='installment_repayment' AND submitted_at IS NULL
					AND (payment_url IS NULL OR btrim(payment_url)='')
					AND (financial_payment_session_id IS NULL OR btrim(financial_payment_session_id)=''))
			))
		)
	) AS blocked`

	actual, err := postgres.QueryOne[lockedInstallment](ctx, q, "lock selected installment", lock, id)
	if err != nil {
		return err
	}

	if actual.CustomerID != plan.CustomerID || actual.ContractID != item.ContractID ||
		actual.CreditAccountID != item.CreditAccountID || actual.CreditKind != item.CreditKind ||
		actual.ExternalMerchantID != item.MerchantID || actual.Currency != plan.Currency ||
		actual.EntitlementID == nil || *actual.EntitlementID != item.MerchantEntitlementID ||
		actual.PaidAmountMinor != 0 {
		return cerr.Conflict(fmt.Errorf("batch item does not match an active customer obligation"))
	}
	// A principal component must match the installment's recognized
	// principal in full; no user-selected partial or invented principal.
	var principal, net uint64
	for _, component := range item.Components {
		net += component.NetMinor
		if component.Kind == collectionpayment.PrincipalComponent {
			principal += component.GrossMinor
		}
	}

	if principal != actual.PrincipalAmountMinor {
		return cerr.Conflict(fmt.Errorf("batch principal differs from installment"))
	}

	// The installment lock serializes charge changes. Re-read the governed
	// charge rows in the claim transaction, not the earlier API projection.
	chargeRows, err := installmentchargerp.LockByInstallmentIDs(ctx, q, []model.InstallmentID{id})
	if err != nil {
		return err
	}
	if len(item.FundingShares) == 0 {
		for _, charge := range chargeRows {
			if model.IsCustomerPayableCharge(charge) {
				return cerr.Conflict(fmt.Errorf("principal-only batch requires separate charge allocation authority"))
			}
		}
	}

	payable, ok, err := model.CustomerPayableAmount(model.Installment{
		ID: id, PrincipalAmountMinor: actual.PrincipalAmountMinor,
		UpfrontAmountMinor: actual.UpfrontAmountMinor,
	}, chargeRows)
	if err != nil {
		return err
	}
	if !ok || payable != net {
		return cerr.Conflict(fmt.Errorf("batch payable amount changed before claim"))
	}

	blocked, err := postgres.QueryOne[blockingRow](ctx, q, "check active installment payment", blocking, id)
	if err != nil {
		return err
	}

	if blocked.Blocked {
		return cerr.Conflict(fmt.Errorf("an unresolved payment already owns installment"))
	}

	return nil
}

// Advance commits a single local orchestration step with optimistic fencing.
// A stale worker never overwrites local state or the accepted FC snapshot.
func Advance[Q postgres.Queryer](
	ctx context.Context, q Q, id uuid.UUID, expectedVersion int64, status model.RepaymentBatchStatus,
	financialID *string, revision int64, nextPoll *time.Time, reason *string, at time.Time, resetReconciliation bool,
) (repo.RepaymentBatchRow, error) {
	if !status.IsValid() || expectedVersion < 1 || revision < 0 || at.IsZero() {
		return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("invalid batch transition"))
	}

	const query = `
	UPDATE repayment_batches SET
		status=$3,
		next_reconciliation_at=$6,
		last_reason_code=$7,
		reconciliation_consecutive_failures=CASE WHEN $9 THEN 0 ELSE reconciliation_consecutive_failures END,
		reconciliation_retry_reason=CASE WHEN $9 THEN NULL ELSE reconciliation_retry_reason END,
		version=version+1,
		updated_at=$8
	WHERE id=$1 AND version=$2
	  AND (status NOT IN ('posted','failed','expired','released') OR status=$3)
	  AND (status <> 'manual_review' OR COALESCE(last_reason_code,'') NOT IN ('collection_reversal_pending_review','collection_reversal_evidence_conflict')
	       OR ($3 IN ('manual_review','posted') AND $7 IN ('collection_reversal_pending_review','collection_reversal_evidence_conflict')))
	  AND ($4::text IS NULL OR financial_collection_payment_id=$4)
	  AND ($5=0 OR snapshot_revision=$5)
	RETURNING` + columns
	row, err := postgres.QueryOne[repo.RepaymentBatchRow](
		ctx,
		q,
		"advance repayment batch",
		query,
		id,
		expectedVersion,
		status,
		financialID,
		revision,
		nextPoll,
		reason,
		at,
		resetReconciliation,
	)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return repo.RepaymentBatchRow{}, cerr.Conflict(fmt.Errorf("repayment batch state or FC identity changed"))
	}

	return row, err
}

// ReleaseClaims is permitted only after FC's terminal outcome was durably
// recorded and local application has succeeded (for posted) or failure is
// definitive. Unknown outcomes retain claims and prohibit duplicate payment.
// Release is logical (released_at); Runtime never receives DELETE privilege.
func ReleaseClaims[Q postgres.Queryer](ctx context.Context, q Q, id uuid.UUID, at time.Time) error {
	if at.IsZero() {
		return cerr.InvalidArgument(fmt.Errorf("claim release timestamp is required"))
	}

	const query = `UPDATE repayment_batch_installment_claims
	SET released_at=$2
	WHERE batch_id=$1
	  AND released_at IS NULL
	  AND EXISTS (
		SELECT 1 FROM repayment_batches WHERE id=$1
		AND status IN ('posted','failed','expired','released')
	  )`
	_, err := q.Exec(ctx, query, id, at.UTC())
	if err != nil {
		return fmt.Errorf("release batch installment claims: %w", postgres.MapError(err))
	}

	return nil
}

// SettlementAllocation is one installment extinguished by an authoritative FC
// CollectionPayment posting. Amounts are BNPL payable totals verified against
// the immutable accepted snapshot before insert.
type SettlementAllocation struct {
	ID               uuid.UUID
	InstallmentID    model.InstallmentID
	AmountMinor      uint64
	Currency         model.Currency
	PostingReference string
}

// VerifySettlementEvidence compares the immutable accounting locators and
// allocations. Historical technical statuses may continue to evolve; they
// are retained in the first observation but are not economic identity.
func VerifySettlementEvidence[Q postgres.Queryer](ctx context.Context, q Q, batchID uuid.UUID, financialID string, revision int64,
	currency model.Currency, amount uint64, postedAt time.Time, evidence repo.RepaymentBatchSettlementEvidence) error {
	const op = "repaymentbatchrp.VerifySettlementEvidence"
	if batchID == uuid.Nil || strings.TrimSpace(financialID) == "" || revision < 1 || !currency.IsValid() || amount == 0 || postedAt.IsZero() || !json.Valid(evidence.Payload) {
		return cerr.InvalidArgument(fmt.Errorf("%s: incomplete settlement evidence", op))
	}
	existing, err := postgres.QueryOne[struct {
		Matches bool `db:"matches"`
	}](ctx, q, "verify existing batch settlement",
		`SELECT financial_collection_payment_id=$2 AND snapshot_revision=$3 AND currency=$4
		    AND total_amount_minor=$5 AND posted_at=$6 AND primary_receipt_id IS NOT DISTINCT FROM $7::text
		    AND (posting_evidence #- '{receipt_first_accounting,HistoricalIntentStatus}' #- '{receipt_first_accounting,HistoricalAttemptStatus}')
		        = ($8::jsonb #- '{receipt_first_accounting,HistoricalIntentStatus}' #- '{receipt_first_accounting,HistoricalAttemptStatus}') AS matches
		 FROM repayment_batch_settlements WHERE batch_id=$1`, batchID, financialID,
		revision, currency, amount, postedAt.UTC(), evidence.ReceiptID, string(evidence.Payload))
	if err != nil {
		return err
	}
	if !existing.Matches {
		return cerr.Conflict(fmt.Errorf("%s: %w", op, repo.ErrRepaymentBatchSettlementEvidenceMismatch))
	}
	return nil
}

// RecordSettlement inserts immutable batch settlement evidence before local
// installment MarkPaid. Replaying the same FC posting for an already-recorded
// batch is a no-op so posted application stays idempotent.
func RecordSettlement[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	settlementID uuid.UUID,
	batchID uuid.UUID,
	financialCollectionPaymentID string,
	snapshotRevision int64,
	currency model.Currency,
	totalAmountMinor uint64,
	postedAt time.Time,
	createdAt time.Time,
	evidence repo.RepaymentBatchSettlementEvidence,
	allocations []SettlementAllocation,
) error {
	const op = "repaymentbatchrp.RecordSettlement"
	if settlementID == uuid.Nil || batchID == uuid.Nil ||
		strings.TrimSpace(financialCollectionPaymentID) == "" ||
		snapshotRevision < 1 || !currency.IsValid() || totalAmountMinor == 0 ||
		postedAt.IsZero() || createdAt.IsZero() || len(allocations) == 0 || !json.Valid(evidence.Payload) {
		return cerr.InvalidArgument(fmt.Errorf("%s: incomplete settlement evidence", op))
	}

	err := VerifySettlementEvidence(ctx, q, batchID, financialCollectionPaymentID, snapshotRevision, currency, totalAmountMinor, postedAt, evidence)
	if err == nil {
		return nil
	}
	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return err
	}

	const insertSettlement = `
INSERT INTO repayment_batch_settlements(
	id, batch_id, financial_collection_payment_id, snapshot_revision,
	currency, total_amount_minor, posted_at, created_at, primary_receipt_id, posting_evidence
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb)`
	if _, err := q.Exec(
		ctx, insertSettlement,
		settlementID, batchID, financialCollectionPaymentID, snapshotRevision,
		currency, totalAmountMinor, postedAt.UTC(), createdAt.UTC(), evidence.ReceiptID, string(evidence.Payload),
	); err != nil {
		return fmt.Errorf("%s: insert settlement: %w", op, postgres.MapError(err))
	}

	const insertAlloc = `
INSERT INTO repayment_batch_settlement_allocations(
	id, settlement_id, installment_id, amount_minor, currency, posting_reference, created_at
) VALUES ($1,$2,$3,$4,$5,$6,$7)`
	seenInstallments := make(map[model.InstallmentID]struct{}, len(allocations))
	seenPostings := make(map[string]struct{}, len(allocations))
	for _, alloc := range allocations {
		if alloc.ID == uuid.Nil || alloc.InstallmentID.IsZero() ||
			alloc.AmountMinor == 0 || !alloc.Currency.IsValid() ||
			strings.TrimSpace(alloc.PostingReference) == "" {
			return cerr.InvalidArgument(fmt.Errorf("%s: incomplete settlement allocation", op))
		}

		if _, ok := seenInstallments[alloc.InstallmentID]; ok {
			return cerr.InvalidArgument(fmt.Errorf("%s: duplicate installment allocation", op))
		}

		if _, ok := seenPostings[alloc.PostingReference]; ok {
			return cerr.InvalidArgument(fmt.Errorf("%s: duplicate posting reference", op))
		}

		seenInstallments[alloc.InstallmentID] = struct{}{}
		seenPostings[alloc.PostingReference] = struct{}{}
		if _, err := q.Exec(
			ctx, insertAlloc,
			alloc.ID, settlementID, alloc.InstallmentID, alloc.AmountMinor,
			alloc.Currency, alloc.PostingReference, createdAt.UTC(),
		); err != nil {
			return fmt.Errorf("%s: insert allocation: %w", op, postgres.MapError(err))
		}
	}

	return nil
}

// BindStart is the durable compare-and-set fence before any external Start
// RPC. Another idempotency key/provider/return URL fingerprint is a conflict.
func BindStart[Q postgres.Queryer](
	ctx context.Context, q Q, id uuid.UUID, key, fingerprint string, request []byte, at, pollAt time.Time,
) (repo.RepaymentBatchRow, error) {
	if id == uuid.Nil || key == "" || fingerprint == "" || len(request) == 0 || at.IsZero() || pollAt.IsZero() {
		return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("invalid initial collection Start intent"))
	}

	// Serialize against posting/release, then lock the customer and current
	// debt only for the first authorization. The durable command boundary
	// remains before network I/O; exact historical recovery is unchanged.
	current, err := LockByID(ctx, q, id)
	if err != nil {
		return repo.RepaymentBatchRow{}, err
	}
	if current.StartIdempotencyKey == nil && current.Status == model.PreparedRepaymentBatchStatus &&
		current.SnapshotExpiresAt != nil && at.Before(*current.SnapshotExpiresAt) {
		var plan collectionpayment.Plan
		if err := json.Unmarshal(current.Snapshot, &plan); err != nil {
			return repo.RepaymentBatchRow{}, err
		}
		if err := plan.Validate(); err != nil {
			return repo.RepaymentBatchRow{}, err
		}
		if plan.ID != id || plan.CustomerID != current.CustomerID || plan.ExternalCustomerID != current.ExternalCustomerID ||
			plan.Currency != current.Currency || plan.TotalMinor != current.TotalAmountMinor {
			return repo.RepaymentBatchRow{}, cerr.Conflict(fmt.Errorf("accepted collection snapshot identity changed"))
		}
		profile, err := customerprofilerp.LockByID(ctx, q, current.CustomerID)
		if err != nil {
			return repo.RepaymentBatchRow{}, err
		}
		if !profile.IsActive() || profile.ExternalCustomerID != current.ExternalCustomerID {
			return repo.RepaymentBatchRow{}, cerr.Conflict(fmt.Errorf("collection customer is no longer authorized"))
		}
		for _, item := range plan.Items {
			if err := validateCurrentObligation(ctx, q, plan, item); err != nil {
				return repo.RepaymentBatchRow{}, err
			}
			const claim = `SELECT EXISTS(SELECT 1 FROM repayment_batch_installment_claims
WHERE batch_id=$1 AND installment_id=$2 AND released_at IS NULL) AS active`
			owned, err := postgres.QueryOne[struct {
				Active bool `db:"active"`
			}](ctx, q, "check collection claim before first Start", claim, id, item.InstallmentID)
			if err != nil {
				return repo.RepaymentBatchRow{}, err
			}
			if !owned.Active {
				return repo.RepaymentBatchRow{}, cerr.Conflict(fmt.Errorf("collection no longer owns selected installment"))
			}
		}
	}

	const query = `
UPDATE repayment_batches SET
	status='starting',
	start_idempotency_key=COALESCE(start_idempotency_key,$2),
	start_fingerprint=COALESCE(start_fingerprint,$3),
	start_request=COALESCE(start_request,$5::jsonb),
	last_reason_code=NULL,
	next_reconciliation_at=$6,
	version=version+1,
	updated_at=$4
WHERE id=$1 AND snapshot_expires_at > $4
 AND ((status='prepared' AND start_idempotency_key IS NULL)
  OR (status IN ('starting','reconciling') AND start_idempotency_key=$2 AND start_fingerprint=$3 AND start_request=$5::jsonb))
RETURNING` + columns
	row, err := postgres.QueryOne[repo.RepaymentBatchRow](
		ctx,
		q,
		"bind FC collection start intent",
		query,
		id,
		key,
		fingerprint,
		at,
		string(request),
		pollAt,
	)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return repo.RepaymentBatchRow{}, cerr.Conflict(fmt.Errorf("collection Start intent conflicts with existing operation"))
	}

	return row, err
}

// BindAcceptance persists the immutable first FC snapshot before any local
// lifecycle transition. All later Advance calls can reference it only.
func BindAcceptance[Q postgres.Queryer](ctx context.Context, q Q, id uuid.UUID, version int64, financialID string, revision int64, fingerprint string, acceptedAt, expiresAt, at time.Time) (repo.RepaymentBatchRow, error) {
	const query = `
 UPDATE repayment_batches SET financial_collection_payment_id=$3,snapshot_revision=$4,
 snapshot_fingerprint=$5,snapshot_accepted_at=$6,snapshot_expires_at=$7,version=version+1,updated_at=$8
 WHERE id=$1 AND version=$2 AND financial_collection_payment_id IS NULL AND status IN ('created','reconciling')
 RETURNING` + columns
	row, err := postgres.QueryOne[repo.RepaymentBatchRow](ctx, q, "bind FC collection acceptance", query, id, version, financialID, revision, fingerprint, acceptedAt.UTC(), expiresAt.UTC(), at.UTC())
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return row, cerr.Conflict(fmt.Errorf("collection acceptance already changed"))
	}
	return row, err
}

// RecordRelease binds the FC release receipt before releasing the local claim.
func RecordRelease[Q postgres.Queryer](ctx context.Context, q Q, id uuid.UUID, version int64, financialID string, revision int64, releasedAt, at time.Time) (repo.RepaymentBatchRow, error) {
	const query = `
 UPDATE repayment_batches SET status='released',released_at=$5,next_reconciliation_at=NULL,reconciliation_consecutive_failures=0,reconciliation_retry_reason=NULL,version=version+1,updated_at=$6
 WHERE id=$1 AND version=$2 AND financial_collection_payment_id=$3 AND snapshot_revision=$4
 AND status IN ('created','prepared','starting','reconciling','requires_action')
 AND released_at IS NULL RETURNING` + columns
	row, err := postgres.QueryOne[repo.RepaymentBatchRow](ctx, q, "record FC collection release", query, id, version, financialID, revision, releasedAt.UTC(), at.UTC())
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return row, cerr.Conflict(fmt.Errorf("collection release conflicts with local state"))
	}
	return row, err
}

// ObserveAggregate advances only a real FC status observation. It does not
// modify the immutable accepted snapshot or perform any economic transition.
func ObserveAggregate[Q postgres.Queryer](ctx context.Context, q Q, id uuid.UUID, expectedVersion, revision int64, at time.Time) (repo.RepaymentBatchRow, error) {
	const query = `UPDATE repayment_batches SET last_aggregate_revision=$3, version=version+1, updated_at=$4
		WHERE id=$1 AND version=$2 AND last_aggregate_revision<$3 RETURNING` + columns
	row, err := postgres.QueryOne[repo.RepaymentBatchRow](ctx, q, "observe collection aggregate", query, id, expectedVersion, revision, at)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return row, cerr.Conflict(fmt.Errorf("collection aggregate observation changed"))
	}
	return row, err
}

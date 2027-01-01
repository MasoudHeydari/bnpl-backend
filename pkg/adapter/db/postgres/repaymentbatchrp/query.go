package repaymentbatchrp

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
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
	total_amount_minor, status, financial_collection_payment_id, snapshot_revision, last_aggregate_revision, positive_evidence_observed,
next_reconciliation_at, reconciliation_generation, reconciliation_consecutive_failures, last_reason_code, version, created_at, updated_at,
	create_fingerprint, create_request, snapshot_fingerprint, snapshot_accepted_at, snapshot_expires_at, released_at, release_evidence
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
	ctx context.Context, q Q, row repo.RepaymentBatchRow, installments []model.InstallmentID, businessLocation *time.Location,
) (repo.RepaymentBatchRow, error) {
	if row.ID == uuid.Nil || row.CustomerID.IsZero() || row.ExternalCustomerID.IsZero() ||
		row.IdempotencyKey == "" || len(row.Snapshot) == 0 || len(row.CreateRequest) == 0 || row.CreateFingerprint == "" || row.TotalAmountMinor == 0 ||
		!row.Currency.IsValid() || row.Status != model.CreatedRepaymentBatchStatus ||
		len(installments) == 0 || row.CreatedAt.IsZero() || row.UpdatedAt.IsZero() {
		return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("invalid repayment batch creation"))
	}
	// Lock the customer before taking installment locks. This serializes
	// snapshot claim validation against other customer-scoped BNPL commands,
	// and ensures chronological admission is checked under the same lock.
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
		total_amount_minor,status,next_reconciliation_at,created_at,updated_at,create_request,create_fingerprint
	) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
	RETURNING` + columns
	stored, err := postgres.QueryOne[repo.RepaymentBatchRow](
		ctx, q, "create repayment batch", query, row.ID, row.CustomerID, row.ExternalCustomerID,
		row.IdempotencyKey, row.Snapshot, row.Currency, row.TotalAmountMinor, row.Status,
		row.NextReconciliationAt, row.CreatedAt, row.UpdatedAt, row.CreateRequest, row.CreateFingerprint,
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

	// Recheck the complete outstanding customer debt under the same customer
	// lock. Previously accepted commands do not re-evaluate this admission rule.
	seen := make(map[model.InstallmentID]struct{}, len(installments))
	for _, id := range installments {
		seen[id] = struct{}{}
	}
	outstanding, err := installmentrp.ListCollectionsObligationsByCustomerID(ctx, q, row.CustomerID)
	if err != nil {
		return repo.RepaymentBatchRow{}, err
	}
	debt := make([]model.Installment, 0, len(outstanding))
	for _, obligation := range outstanding {
		debt = append(debt, obligation.Installment)
	}
	if err := repaymentselection.RequireChronologicalInstallments(seen, debt, businessLocation); err != nil {
		return repo.RepaymentBatchRow{}, err
	}

	seen = make(map[model.InstallmentID]struct{}, len(installments))
	// Validate the complete ordered selection before taking any economic locks.
	for index, id := range installments {
		if id.IsZero() {
			return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("missing installment id"))
		}
		if _, ok := seen[id]; ok {
			return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("duplicate installment claim"))
		}
		seen[id] = struct{}{}
		if plan.Items[index].InstallmentID != id {
			return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("installment order mismatch"))
		}
	}
	if err := validateCurrentObligations(ctx, q, plan, installments); err != nil {
		return repo.RepaymentBatchRow{}, err
	}

	// The partial unique index continues to enforce one active claim per
	// installment. A single INSERT reserves the entire validated selection;
	// any conflicting item aborts this transaction, including the root.
	const claim = `INSERT INTO repayment_batch_installment_claims(
		installment_id,batch_id,created_at,released_at
	) SELECT installment_id,$2,$3,NULL FROM unnest($1::uuid[]) AS selected(installment_id) ORDER BY installment_id`
	affected, err := q.Exec(ctx, claim, installments, stored.ID, row.CreatedAt)
	if err != nil {
		if postgres.IsUniqueViolation(err, "uq_repayment_batch_claims_active_installment") {
			return repo.RepaymentBatchRow{}, cerr.Conflict(fmt.Errorf("an unresolved collection already owns installment"))
		}
		return repo.RepaymentBatchRow{}, fmt.Errorf("reserve installments for batch: %w", postgres.MapError(err))
	}
	if affected != int64(len(installments)) {
		return repo.RepaymentBatchRow{}, cerr.Conflict(fmt.Errorf("collection installment claims incomplete"))
	}
	return stored, nil
}

// validateCurrentObligations is shared by initial claims and first Create.
// The customer lock is held by both callers. Replays of already authorized
// financial commands never re-evaluate the historical accepted debt.
func validateCurrentObligations[Q postgres.Queryer](ctx context.Context, q Q, plan collectionpayment.Plan, ids []model.InstallmentID) error {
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
	WHERE i.id=ANY($1) AND i.status IN ('scheduled','due','overdue') AND c.status='active'
	AND i.customer_id=c.customer_id AND i.merchant_profile_id=c.merchant_profile_id
	AND i.currency=c.currency AND c.currency=a.currency
	ORDER BY i.id FOR UPDATE OF i,c,a`
	type blockingRow struct {
		ID model.InstallmentID `db:"installment_id"`
	}
	const blocking = `SELECT DISTINCT installment_id FROM payment_attempts
		WHERE installment_id=ANY($1) AND (
			state IN ('created','submitted','reconciliation_required','manual_review_required','succeeded')
			OR (state IN ('failed','canceled','expired') AND NOT financial_outcome_resolved AND NOT (
				(state='canceled' AND purpose='installment_repayment' AND COALESCE(failure_code,'')='session_creation_retry_exhausted'
					AND submitted_at IS NULL AND (payment_url IS NULL OR btrim(payment_url)=''))
				OR (state='expired' AND purpose='installment_repayment' AND submitted_at IS NULL
					AND (payment_url IS NULL OR btrim(payment_url)='')
					AND (financial_payment_session_id IS NULL OR btrim(financial_payment_session_id)=''))
			))
		)`

	// Lock every selected installment, contract and account in stable
	// installment order under the same customer lock. Keep subsequent charge
	// and attempt reads separate so they observe the post-lock database state.
	actualRows, err := postgres.QueryAll[lockedInstallment](ctx, q, "lock selected installments", lock, ids)
	if err != nil {
		return err
	}
	if len(actualRows) != len(ids) {
		return cerr.Conflict(fmt.Errorf("a selected installment is not an active obligation"))
	}
	actualByID := make(map[model.InstallmentID]lockedInstallment, len(actualRows))
	for _, actual := range actualRows {
		actualByID[actual.ID] = actual
	}
	charges, err := installmentchargerp.LockByInstallmentIDs(ctx, q, ids)
	if err != nil {
		return err
	}
	chargesByID := make(map[model.InstallmentID][]model.InstallmentCharge, len(ids))
	for _, charge := range charges {
		chargesByID[charge.InstallmentID] = append(chargesByID[charge.InstallmentID], charge)
	}
	blocked, err := postgres.QueryAll[blockingRow](ctx, q, "check active installment payments", blocking, ids)
	if err != nil {
		return err
	}
	if len(blocked) != 0 {
		return cerr.Conflict(fmt.Errorf("an unresolved payment already owns installment"))
	}
	for _, item := range plan.Items {
		id := item.InstallmentID
		actual, ok := actualByID[id]
		if !ok {
			return cerr.Conflict(fmt.Errorf("selected installment is not locked"))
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

		chargeRows := chargesByID[id]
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
// recorded and local application has succeeded (for posted) or FC supplied authoritative
// release evidence. Failed/expired/unknown outcomes retain claims.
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
		AND status IN ('posted','released')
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
) SELECT a.id,$1,a.installment_id,a.amount_minor,a.currency,a.posting_reference,$2
FROM unnest($3::uuid[],$4::uuid[],$5::bigint[],$6::text[],$7::text[])
AS a(id,installment_id,amount_minor,currency,posting_reference)`
	ids := make([]uuid.UUID, 0, len(allocations))
	installmentIDs := make([]model.InstallmentID, 0, len(allocations))
	amounts := make([]int64, 0, len(allocations))
	currencies := make([]string, 0, len(allocations))
	references := make([]string, 0, len(allocations))
	seenInstallments := make(map[model.InstallmentID]struct{}, len(allocations))
	seenPostings := make(map[string]struct{}, len(allocations))
	for _, alloc := range allocations {
		if alloc.ID == uuid.Nil || alloc.InstallmentID.IsZero() ||
			alloc.AmountMinor == 0 || alloc.AmountMinor > math.MaxInt64 || !alloc.Currency.IsValid() ||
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
		ids = append(ids, alloc.ID)
		installmentIDs = append(installmentIDs, alloc.InstallmentID)
		amounts = append(amounts, int64(alloc.AmountMinor))
		currencies = append(currencies, string(alloc.Currency))
		references = append(references, alloc.PostingReference)
	}
	// Insert all immutable evidence before applying any individual installment.
	// PostgreSQL still checks foreign keys, uniqueness and row-level triggers.
	affected, err := q.Exec(ctx, insertAlloc, settlementID, createdAt.UTC(), ids, installmentIDs, amounts, currencies, references)
	if err != nil {
		return fmt.Errorf("%s: insert allocations: %w", op, postgres.MapError(err))
	}
	if affected != int64(len(allocations)) {
		return cerr.Conflict(fmt.Errorf("%s: incomplete settlement allocation insert", op))
	}

	return nil
}

// AuthorizeCreate checks the current debtor and the exact reserved obligations
// before the first command dispatch. Previously authorized exact recovery
// bypasses this dynamic gate: the journal retains its original authority.
func AuthorizeCreate[Q postgres.Queryer](ctx context.Context, q Q, id uuid.UUID) error {
	current, err := LockByID(ctx, q, id)
	if err != nil {
		return err
	}
	var plan collectionpayment.Plan
	if err := json.Unmarshal(current.Snapshot, &plan); err != nil {
		return err
	}
	if err := plan.Validate(); err != nil {
		return err
	}
	if plan.ID != id || plan.CustomerID != current.CustomerID || plan.ExternalCustomerID != current.ExternalCustomerID ||
		plan.Currency != current.Currency || plan.TotalMinor != current.TotalAmountMinor {
		return cerr.Conflict(fmt.Errorf("collection snapshot identity changed"))
	}
	profile, err := customerprofilerp.LockByID(ctx, q, current.CustomerID)
	if err != nil {
		return err
	}
	if !profile.IsActive() || profile.ExternalCustomerID != current.ExternalCustomerID {
		return cerr.Conflict(fmt.Errorf("collection customer is no longer authorized"))
	}
	ids := make([]model.InstallmentID, 0, len(plan.Items))
	for _, item := range plan.Items {
		ids = append(ids, item.InstallmentID)
	}
	if err := validateCurrentObligations(ctx, q, plan, ids); err != nil {
		return err
	}
	const claim = `SELECT count(*) AS count FROM repayment_batch_installment_claims WHERE batch_id=$1 AND installment_id=ANY($2) AND released_at IS NULL`
	owned, err := postgres.QueryOne[struct {
		Count int64 `db:"count"`
	}](ctx, q, "check collection claims before first Create", claim, id, ids)
	if err != nil {
		return err
	}
	if owned.Count != int64(len(ids)) {
		return cerr.Conflict(fmt.Errorf("collection no longer owns selected installments"))
	}

	return nil
}

// BindAcceptance persists the immutable first FC snapshot before any local
// lifecycle transition. All later Advance calls can reference it only.
func BindAcceptance[Q postgres.Queryer](ctx context.Context, q Q, id uuid.UUID, version int64, financialID string, revision int64, fingerprint string, acceptedAt, expiresAt, at time.Time) (repo.RepaymentBatchRow, error) {
	const query = `
 UPDATE repayment_batches SET financial_collection_payment_id=$3,snapshot_revision=$4,
 snapshot_fingerprint=$5,snapshot_accepted_at=$6,snapshot_expires_at=$7,version=version+1,updated_at=$8
 WHERE id=$1 AND version=$2 AND financial_collection_payment_id IS NULL AND status IN ('created','starting','reconciling')
 RETURNING` + columns
	row, err := postgres.QueryOne[repo.RepaymentBatchRow](ctx, q, "bind FC collection acceptance", query, id, version, financialID, revision, fingerprint, acceptedAt.UTC(), expiresAt.UTC(), at.UTC())
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return row, cerr.Conflict(fmt.Errorf("collection acceptance already changed"))
	}
	return row, err
}

// RecordRelease binds the FC release receipt before releasing the local claim.
func RecordRelease[Q postgres.Queryer](ctx context.Context, q Q, id uuid.UUID, version int64, financialID string, revision, aggregateRevision int64, evidence []byte, releasedAt, at time.Time) (repo.RepaymentBatchRow, error) {
	if aggregateRevision < 1 || !json.Valid(evidence) || releasedAt.IsZero() {
		return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("incomplete FC release receipt"))
	}
	const query = `
 UPDATE repayment_batches SET status='released',released_at=$6,release_evidence=$7,last_aggregate_revision=$5,next_reconciliation_at=NULL,reconciliation_consecutive_failures=0,reconciliation_retry_reason=NULL,version=version+1,updated_at=$8
 WHERE id=$1 AND version=$2 AND financial_collection_payment_id=$3 AND snapshot_revision=$4
 AND last_aggregate_revision<=$5 AND NOT positive_evidence_observed AND status IN ('created','prepared','starting','reconciling','requires_action')
 AND released_at IS NULL RETURNING` + columns
	row, err := postgres.QueryOne[repo.RepaymentBatchRow](ctx, q, "record FC collection release", query, id, version, financialID, revision, aggregateRevision, releasedAt.UTC(), evidence, at.UTC())
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return row, cerr.Conflict(fmt.Errorf("collection release conflicts with local state"))
	}
	return row, err
}

// ObserveAggregate advances only a real FC status observation. It does not
// modify the immutable accepted snapshot or perform any economic transition.
func ObserveAggregate[Q postgres.Queryer](ctx context.Context, q Q, id uuid.UUID, expectedVersion, revision int64, positiveEvidence bool, at time.Time) (repo.RepaymentBatchRow, error) {
	const query = `UPDATE repayment_batches SET last_aggregate_revision=$3, positive_evidence_observed=positive_evidence_observed OR $5, version=version+1, updated_at=$4
		WHERE id=$1 AND version=$2 AND (last_aggregate_revision<$3 OR (last_aggregate_revision=$3 AND $5 AND NOT positive_evidence_observed)) RETURNING` + columns
	row, err := postgres.QueryOne[repo.RepaymentBatchRow](ctx, q, "observe collection aggregate", query, id, expectedVersion, revision, at, positiveEvidence)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return row, cerr.Conflict(fmt.Errorf("collection aggregate observation changed"))
	}
	return row, err
}

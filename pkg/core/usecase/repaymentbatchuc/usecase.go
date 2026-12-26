// Package repaymentbatchuc orchestrates FC CollectionPayment v1 (target draft) collections over immutable,
// locally reserved installments. It never decides monetary truth and never
// makes a network call inside a PostgreSQL transaction.
package repaymentbatchuc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const defaultReconciliationInterval = 30 * time.Second

// PostedApplier performs the entire local settlement in one caller-owned TX:
// installment marks, charge marks, contract principal, credit exposure and
// immutable credit journal entries. It must be idempotent per FC allocation ID.
type PostedApplier interface {
	ApplyPosted(ctx context.Context, tx repo.Tx, plan collectionpayment.Plan, result extcollection.Result) error
}

// UseCase owns only a batch's local lifecycle; FC owns provider and ledger.
type UseCase struct {
	pool         repo.Pool
	batches      repo.RepaymentBatch
	financial    extcollection.Client
	customer     repo.CustomerProfile
	installments repo.Installment
	contracts    repo.Contract
	accounts     repo.CreditAccount
	merchants    repo.MerchantProfile
	charges      repo.InstallmentCharge
	idGenerator  identifier.Generator
	instructions FinancialInstructionsResolver
	applier      PostedApplier
	clock        clock.Clock
	// reassessCustomer runs after an authoritative posted settlement commits.
	// Wired from bootstrap to collectionsuc.AssessCustomer; nil keeps settle
	// fail-open for unit tests that do not exercise collections recovery.
	reassessCustomer func(context.Context, model.CustomerID) error
}

// New fails fast on incomplete dependencies rather than silently falling
// back to provider-verified (but unposted) payment state.
func New(
	pool repo.Pool,
	batches repo.RepaymentBatch,
	financial extcollection.Client,
	applier PostedApplier,
	clk clock.Clock,
) (*UseCase, error) {
	const op = "repaymentbatchuc.New"
	if pool == nil || batches == nil || financial == nil || applier == nil || clk == nil {
		return nil, fmt.Errorf("%s: all dependencies are required", op)
	}

	return &UseCase{pool: pool, batches: batches, financial: financial, applier: applier, clock: clk}, nil
}

// WithCustomerProfile enables ownership checks on authenticated customer
// API routes. Do not use SubjectID directly as the BNPL internal customer key.
func (uc *UseCase) WithCustomerProfile(r repo.CustomerProfile) *UseCase {
	uc.customer = r
	return uc
}

// WithCollectionsCoordination schedules customer collections reassessment after
// FC-authoritative posting is applied locally. Pending/unknown provider states
// never call this hook. Failures are returned so durable reconciliation can
// retry; periodic AssessBatch remains the safety net.
func (uc *UseCase) WithCollectionsCoordination(
	reassess func(context.Context, model.CustomerID) error,
) *UseCase {
	uc.reassessCustomer = reassess
	return uc
}

// RequireCustomerBatch resolves the trusted Identity subject to the BNPL
// customer profile before revealing any batch or Financial Core payment data.
func (uc *UseCase) RequireCustomerBatch(
	ctx context.Context, subject model.ExternalSubjectID, id uuid.UUID,
) (repo.RepaymentBatchRow, error) {
	if subject.IsZero() || id == uuid.Nil {
		return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("customer and batch ids are required"))
	}

	if uc.customer == nil {
		return repo.RepaymentBatchRow{}, cerr.InternalError(fmt.Errorf("repayment customer repository not configured"))
	}

	var row repo.RepaymentBatchRow
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		customerQ := uc.customer.Conn(conn)
		batchesQ := uc.batches.Conn(conn)

		profile, err := customerQ.GetByExternalSubjectID(ctx, subject)
		if err != nil {
			return err
		}

		row, err = batchesQ.GetByID(ctx, id)
		if err != nil {
			return err
		}

		if row.CustomerID != profile.ID || row.ExternalCustomerID != profile.ExternalCustomerID {
			return cerr.ResourceNotFound(fmt.Errorf("repayment batch not found for authenticated customer"))
		}

		return nil
	})
	return row, err
}

// StartForCustomer protects the state-changing RPC behind a trusted subject
// mapping. API clients cannot start an arbitrary customer's batch by UUID.
func (uc *UseCase) StartForCustomer(
	ctx context.Context, subject model.ExternalSubjectID, id uuid.UUID,
	key, provider string, urls extcollection.ReturnURLs,
) (extcollection.Result, error) {
	if _, err := uc.RequireCustomerBatch(ctx, subject, id); err != nil {
		return extcollection.Result{}, err
	}

	return uc.StartPayment(ctx, id, key, provider, urls)
}

func (uc *UseCase) now() time.Time { return uc.clock.Now().UTC() }

func (uc *UseCase) load(ctx context.Context, id uuid.UUID) (repo.RepaymentBatchRow, error) {
	var row repo.RepaymentBatchRow
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		batchesQ := uc.batches.Conn(conn)
		var loadErr error
		row, loadErr = batchesQ.GetByID(ctx, id)
		return loadErr
	})
	return row, err
}

func planFromRow(row repo.RepaymentBatchRow) (collectionpayment.Plan, error) {
	var plan collectionpayment.Plan
	if err := json.Unmarshal(row.Snapshot, &plan); err != nil {
		return collectionpayment.Plan{}, fmt.Errorf("repayment batch snapshot decode: %w", err)
	}

	if err := plan.Validate(); err != nil {
		return collectionpayment.Plan{}, err
	}

	if plan.ID != row.ID || plan.CustomerID != row.CustomerID ||
		plan.ExternalCustomerID != row.ExternalCustomerID ||
		plan.Currency != row.Currency || plan.TotalMinor != row.TotalAmountMinor {
		return collectionpayment.Plan{}, fmt.Errorf("repayment batch snapshot identity mismatch")
	}
	return plan, nil
}

// PrepareDurably persists an immutable customer-accepted assessment plus
// installment claims before calling FC. A lost FC response can be recovered
// with GetBySource; no second source identity is ever minted for a retry.
func (uc *UseCase) PrepareDurably(ctx context.Context, plan collectionpayment.Plan, key string) (extcollection.Result, error) {
	if err := plan.Validate(); err != nil {
		return extcollection.Result{}, err
	}

	if err := extcollection.ValidateFinancialCoreCollectionPayer(plan.Payer); err != nil {
		if errors.Is(err, extcollection.ErrBusinessPartnerPayerNotSupported) {
			return extcollection.Result{}, cerr.NewPublic(
				cerr.CodeInvalidArgument,
				"error.business_partner_payer_not_supported",
				err,
				cerr.Details{Fields: []string{"payer"}},
			)
		}

		return extcollection.Result{}, err
	}

	if key == "" || len(key) > 256 {
		return extcollection.Result{}, cerr.InvalidArgument(fmt.Errorf("invalid repayment idempotency key"))
	}

	payload, err := json.Marshal(plan)
	if err != nil {
		return extcollection.Result{}, err
	}

	now := uc.now()
	row := repo.RepaymentBatchRow{
		ID: plan.ID, CustomerID: plan.CustomerID, ExternalCustomerID: plan.ExternalCustomerID,
		IdempotencyKey: key, Snapshot: payload, Currency: plan.Currency,
		TotalAmountMinor: plan.TotalMinor, Status: model.CreatedRepaymentBatchStatus,
		NextReconciliationAt: &now, CreatedAt: now, UpdatedAt: now,
	}
	ids := make([]model.InstallmentID, 0, len(plan.Items))
	for _, item := range plan.Items {
		ids = append(ids, item.InstallmentID)
	}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := uc.batches.Tx(tx)
			existing, getErr := q.GetByCustomerAndIdempotencyKey(ctx, plan.CustomerID, key)
			if getErr == nil {
				if existing.ID != plan.ID || !bytes.Equal(existing.Snapshot, payload) {
					return cerr.Conflict(fmt.Errorf("repayment idempotency key reused with different snapshot"))
				}

				row = existing
				return nil
			}

			if !cerr.IsCode(getErr, cerr.CodeResourceNotFound) {
				return getErr
			}

			var createErr error
			row, createErr = q.Create(ctx, row, ids)
			return createErr
		})
	})
	if err != nil {
		return extcollection.Result{}, err
	}

	// Existing state may have an FC identity. Read it, never prepare another
	// logical batch. The original source identity is immutable.
	if row.FinancialCollectionPaymentID != nil &&
		*row.FinancialCollectionPaymentID != "" {
		return uc.financial.GetByID(ctx, *row.FinancialCollectionPaymentID)
	}

	// Prepare itself is FC-idempotent for the immutable source and key. Calling
	// it again after an unknown outcome cannot create a second collection.
	result, err := uc.financial.Prepare(ctx, plan, key)
	if err != nil {
		uc.scheduleReconciliation(ctx, row, nil, 0, nil)
		return extcollection.Result{}, err
	}

	if result.SourceID != plan.ID || result.CollectionPaymentID == "" || result.SnapshotRevision < 1 {
		uc.scheduleReconciliation(ctx, row, nil, 0, nil)
		return extcollection.Result{}, fmt.Errorf("FC returned a mismatched/incomplete prepared collection")
	}

	// Preparing may race an earlier error path that scheduled reconciliation.
	// Re-read the local version fence rather than reporting a false conflict
	// after FC already accepted the immutable snapshot.
	latest, err := uc.load(ctx, row.ID)
	if err != nil {
		return extcollection.Result{}, err
	}

	if latest.StartIdempotencyKey != nil {
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("collection Start was already recorded while Prepare was in flight"))
	}

	if err := uc.persistTransition(ctx, latest, model.PreparedRepaymentBatchStatus,
		&result.CollectionPaymentID, result.SnapshotRevision, nil, nil); err != nil {
		return extcollection.Result{}, err
	}
	return result, nil
}

// StartPayment saves STARTING before the remote call. It may be retried only
// with the same FC idempotency key and bound provider settings. An ambiguous
// response is recovered by Get, not by minting another payment attempt.
func (uc *UseCase) StartPayment(ctx context.Context, id uuid.UUID, key, providerCode string, urls extcollection.ReturnURLs) (extcollection.Result, error) {
	if key == "" || len(key) > 256 || providerCode == "" || !urls.IsComplete() {
		return extcollection.Result{}, cerr.InvalidArgument(fmt.Errorf("start payment requires idempotency key, provider and return URLs"))
	}

	row, err := uc.load(ctx, id)
	if err != nil {
		return extcollection.Result{}, err
	}

	if row.Status.IsTerminal() {
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("repayment batch is terminal"))
	}

	if row.FinancialCollectionPaymentID == nil || *row.FinancialCollectionPaymentID == "" || row.SnapshotRevision < 1 {
		return extcollection.Result{}, cerr.Conflict(fmt.Errorf("repayment batch must be prepared in FC first"))
	}

	// Include ALL FC first-start bound settings in this durable fingerprint.
	// A different key cannot buy a second provider attempt after an unknown
	// outcome or a lost response.
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s|%s|%d|%s",
		key, providerCode, urls.Success, urls.Failure, urls.Cancel,
		row.SnapshotRevision, *row.FinancialCollectionPaymentID)))
	fingerprint := "sha256:" + hex.EncodeToString(digest[:])

	if row.Status != model.PreparedRepaymentBatchStatus && row.Status != model.StartingRepaymentBatchStatus {
		// Query an existing in-flight attempt; never issue a new START.
		return uc.financial.GetByID(ctx, *row.FinancialCollectionPaymentID)
	}

	// Record the immutable Start parameters BEFORE crossing the network.
	// Locking and CAS also serialize two concurrent API Start commands.
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			batchesQ := uc.batches.Tx(tx)
			var bindErr error
			row, bindErr = batchesQ.BindStart(ctx, id, key, fingerprint, uc.now())
			return bindErr
		})
	})
	if err != nil {
		return extcollection.Result{}, err
	}

	result, err := uc.financial.Start(ctx, *row.FinancialCollectionPaymentID, key, providerCode, urls, row.SnapshotRevision)
	if err != nil {
		uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, nil)
		return extcollection.Result{}, err
	}

	if result.CollectionPaymentID != *row.FinancialCollectionPaymentID || result.SourceID != row.ID {
		uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, nil)
		return extcollection.Result{}, fmt.Errorf("FC Start response changed collection identity")
	}

	uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, nil)
	return result, nil
}

// Reconcile recovers from a lost Prepare/Start response and applies only FC's
// posted result. It does not trust a browser callback or provider success.
func (uc *UseCase) Reconcile(ctx context.Context, id uuid.UUID) (extcollection.Result, error) {
	row, err := uc.load(ctx, id)
	if err != nil {
		return extcollection.Result{}, err
	}

	if row.Status.IsTerminal() {
		return extcollection.Result{}, nil
	}

	plan, err := planFromRow(row)
	if err != nil {
		return extcollection.Result{}, err
	}

	var result extcollection.Result
	if row.FinancialCollectionPaymentID != nil && *row.FinancialCollectionPaymentID != "" {
		result, err = uc.financial.GetByID(ctx, *row.FinancialCollectionPaymentID)
	} else {
		result, err = uc.financial.GetBySource(ctx, row.ID)
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			// Crash-safe recovery when BNPL committed its immutable snapshot
			// before it could send Prepare. FC source lookup proved there is
			// no accepted snapshot; replay the EXACT same source and key,
			// never a new batch or a different payment.
			result, err = uc.financial.Prepare(ctx, plan, row.IdempotencyKey)
		}
	}

	if err != nil {
		uc.scheduleReconciliation(ctx, row, row.FinancialCollectionPaymentID, row.SnapshotRevision, nil)
		return extcollection.Result{}, err
	}

	if result.SourceID != row.ID || result.CollectionPaymentID == "" {
		return extcollection.Result{}, fmt.Errorf("FC collection identity mismatch")
	}

	if row.FinancialCollectionPaymentID != nil && *row.FinancialCollectionPaymentID != result.CollectionPaymentID {
		return extcollection.Result{}, fmt.Errorf("FC collection ID changed")
	}

	if result.Status == extcollection.Prepared && row.StartIdempotencyKey == nil {
		// The initial response may have been lost before the error handler
		// scheduled reconciliation. No customer Start intent exists; bind
		// FC's accepted identity and let the user proceed without recharging.
		err = uc.persistTransition(ctx, row, model.PreparedRepaymentBatchStatus,
			&result.CollectionPaymentID, result.SnapshotRevision, nil, nil)
		return result, err
	}

	if result.IsAuthoritativelySettled() {
		if err := extcollection.VerifyPostedAllocations(plan, result); err != nil {
			uc.scheduleReconciliation(ctx, row, &result.CollectionPaymentID, result.SnapshotRevision, nil)
			return extcollection.Result{}, fmt.Errorf("FC posting mismatch: %w", err)
		}

		err = uc.applyPostedInTransaction(ctx, row, plan, result)
		return result, err
	}

	if result.Status == extcollection.Failed || result.Status == extcollection.Expired {
		// Only a conclusive provider non-payment AND FC NOT_POSTED releases
		// claims. Expiry with an unknown provider attempt is not final.
		// A processor timeout must never authorize recharging this customer.
		if result.PostingOutcome != extcollection.NotPosted ||
			(result.ProviderOutcome != extcollection.ProviderFailed &&
				result.ProviderOutcome != extcollection.ProviderNotStarted) {
			uc.scheduleReconciliation(ctx, row, &result.CollectionPaymentID, result.SnapshotRevision, nil)
			return extcollection.Result{}, fmt.Errorf("FC terminal payment is not conclusively unposted")
		}
		next := model.FailedRepaymentBatchStatus
		if result.Status == extcollection.Expired {
			next = model.ExpiredRepaymentBatchStatus
		}

		err = uc.finishTerminal(ctx, row, next, result)
		return result, err
	}

	// FC bank reversal is a separate authoritative reversal workflow, not
	// another successful payment and not an instruction to erase the first
	// posting. Retain claims for manual investigation until reversal handling
	// can atomically correct the BNPL-side credit projection.
	if result.Status == extcollection.BankReversed ||
		result.ProviderOutcome == extcollection.ProviderReversed {
		next := model.ManualReviewRepaymentBatchStatus
		return result, uc.persistTransition(ctx, row, next,
			&result.CollectionPaymentID, result.SnapshotRevision, nil, nil)
	}

	next := model.ReconcilingRepaymentBatchStatus
	if result.Status == extcollection.AccountingPending {
		next = model.AccountingPendingRepaymentBatchStatus
	}

	poll := uc.now().Add(defaultReconciliationInterval)
	err = uc.persistTransition(ctx, row, next, &result.CollectionPaymentID, result.SnapshotRevision, &poll, nil)
	return result, err
}

func (uc *UseCase) applyPostedInTransaction(
	ctx context.Context, row repo.RepaymentBatchRow, plan collectionpayment.Plan, result extcollection.Result,
) error {
	const op = "repaymentbatchuc.UseCase.applyPostedInTransaction"

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := uc.batches.Tx(tx)
			current, err := q.GetByID(ctx, row.ID)
			if err != nil {
				return err
			}

			if current.Status == model.PostedRepaymentBatchStatus {
				return nil
			}

			if current.Status.IsTerminal() {
				return cerr.Conflict(fmt.Errorf("batch already terminal"))
			}

			// Persist local success and all installment/exposure effects inside
			// one transaction. Any application error rolls back the state too.
			_, err = q.Advance(ctx, current.ID, current.Version, model.PostedRepaymentBatchStatus,
				&result.CollectionPaymentID, result.SnapshotRevision, nil, nil, uc.now())
			if err != nil {
				return err
			}

			if err := uc.applier.ApplyPosted(ctx, tx, plan, result); err != nil {
				return err
			}

			return q.ReleaseClaims(ctx, current.ID, uc.now())
		})
	})
	if err != nil {
		return err
	}

	// Collections recovery must run after the monetary TX commits so a failed
	// reassessment can retry without rolling back FC-authoritative settlement.
	if uc.reassessCustomer == nil || plan.CustomerID.IsZero() {
		return nil
	}

	if reassessErr := uc.reassessCustomer(ctx, plan.CustomerID); reassessErr != nil {
		return fmt.Errorf("%s: reassess collections after posted settlement: %w", op, reassessErr)
	}

	return nil
}

func (uc *UseCase) finishTerminal(ctx context.Context, row repo.RepaymentBatchRow,
	next model.RepaymentBatchStatus, result extcollection.Result) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := uc.batches.Tx(tx)
			current, err := q.GetByID(ctx, row.ID)
			if err != nil {
				return err
			}

			if current.Status.IsTerminal() {
				return nil
			}

			if _, err := q.Advance(ctx, current.ID, current.Version, next, &result.CollectionPaymentID,
				result.SnapshotRevision, nil, nil, uc.now()); err != nil {
				return err
			}

			return q.ReleaseClaims(ctx, current.ID, uc.now())
		})
	})
}

func (uc *UseCase) persistTransition(ctx context.Context, row repo.RepaymentBatchRow, next model.RepaymentBatchStatus,
	financialID *string, revision int64, poll *time.Time, reason *string) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			batchesQ := uc.batches.Tx(tx)
			_, err := batchesQ.Advance(ctx, row.ID, row.Version, next,
				financialID, revision, poll, reason, uc.now())
			return err
		})
	})
}

func (uc *UseCase) scheduleReconciliation(ctx context.Context, row repo.RepaymentBatchRow,
	financialID *string, revision int64, reason *string) {
	poll := uc.now().Add(defaultReconciliationInterval)
	// Best effort on error paths. Persisted STARTING or CREATED still permits
	// operator recovery; successful remote effects must never be assumed failed.
	_ = uc.persistTransition(ctx, row, model.ReconcilingRepaymentBatchStatus,
		financialID, revision, &poll, reason)
}

// ReconcileDue is suitable for an in-process scheduled job. Multiple workers
// may inspect the same row; optimistic versioning and an atomic local applier
// prevent duplicated local principal release.
func (uc *UseCase) ReconcileDue(ctx context.Context, limit int) error {
	if limit < 1 {
		return cerr.InvalidArgument(fmt.Errorf("limit must be positive"))
	}

	var due []repo.RepaymentBatchRow
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		batchesQ := uc.batches.Conn(conn)
		var findErr error
		due, findErr = batchesQ.ListReconciliationDue(ctx, uc.now(), limit)
		return findErr
	})
	if err != nil {
		return err
	}

	var failures error
	for _, row := range due {
		if _, err := uc.Reconcile(ctx, row.ID); err != nil {
			failures = errors.Join(failures, fmt.Errorf("reconcile batch %s: %w", row.ID, err))
		}
	}

	return failures
}

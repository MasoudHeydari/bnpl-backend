// Package repaymentbatchuc orchestrates FC CollectionPayment v1 (target draft) collections over immutable,
// locally reserved installments. It never decides monetary truth and never
// makes a network call inside a PostgreSQL transaction.
package repaymentbatchuc

import (
	"context"
	"encoding/json"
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
	// Wired from bootstrap to collectionsuc.AssessCustomer; errors are returned
	// for durable retry without undoing an authoritative posting.
	reassessCustomer func(context.Context, model.CustomerID) error
}

// New requires all local lifecycle, ownership and plan creation dependencies.
// Resolution of authoritative financial instructions remains a separate,
// optional capability until the external provisioning contract is available.
func New(
	pool repo.Pool,
	batches repo.RepaymentBatch,
	financial extcollection.Client,
	customer repo.CustomerProfile,
	installments repo.Installment,
	contracts repo.Contract,
	accounts repo.CreditAccount,
	merchants repo.MerchantProfile,
	charges repo.InstallmentCharge,
	idGenerator identifier.Generator,
	applier PostedApplier,
	clk clock.Clock,
	reassessCustomer func(context.Context, model.CustomerID) error,
) (*UseCase, error) {
	const op = "repaymentbatchuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if batches == nil {
		return nil, fmt.Errorf("%s: repayment batch repository is required", op)
	}

	if financial == nil {
		return nil, fmt.Errorf("%s: financial collection payment client is required", op)
	}

	if customer == nil {
		return nil, fmt.Errorf("%s: customer profile repository is required", op)
	}

	if installments == nil {
		return nil, fmt.Errorf("%s: installment repository is required", op)
	}

	if contracts == nil {
		return nil, fmt.Errorf("%s: contract repository is required", op)
	}

	if accounts == nil {
		return nil, fmt.Errorf("%s: credit account repository is required", op)
	}

	if merchants == nil {
		return nil, fmt.Errorf("%s: merchant profile repository is required", op)
	}

	if charges == nil {
		return nil, fmt.Errorf("%s: installment charge repository is required", op)
	}

	if idGenerator == nil {
		return nil, fmt.Errorf("%s: id generator is required", op)
	}

	if applier == nil {
		return nil, fmt.Errorf("%s: posted applier is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if reassessCustomer == nil {
		return nil, fmt.Errorf("%s: collections reassessment is required", op)
	}

	return &UseCase{
		pool:             pool,
		batches:          batches,
		financial:        financial,
		customer:         customer,
		installments:     installments,
		contracts:        contracts,
		accounts:         accounts,
		merchants:        merchants,
		charges:          charges,
		idGenerator:      idGenerator,
		applier:          applier,
		clock:            clk,
		reassessCustomer: reassessCustomer,
	}, nil
}

// RequireCustomerBatch resolves the trusted Identity subject to the BNPL
// customer profile before revealing any batch or Financial Core payment data.
func (uc *UseCase) RequireCustomerBatch(
	ctx context.Context, subject model.ExternalSubjectID, id uuid.UUID,
) (repo.RepaymentBatchRow, error) {
	if subject.IsZero() || id == uuid.Nil {
		return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("customer and batch ids are required"))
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
	if plan.CustomerID.IsZero() {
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

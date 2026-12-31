package repaymentbatchuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func (uc *UseCase) applyPostedInTransaction(
	ctx context.Context, row repo.RepaymentBatchRow, plan collectionpayment.Plan, result extcollection.Result,
) error {
	const op = "repaymentbatchuc.UseCase.applyPostedInTransaction"
	var conflict error
	var newlyApplied bool

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := uc.batches.Tx(tx)
			current, err := q.LockByID(ctx, row.ID)
			if err != nil {
				return err
			}

			if err := validateAggregateObservation(current, result); err != nil {
				return err
			}
			if current.Status == model.PostedRepaymentBatchStatus {
				if err := extcollection.VerifyPostedAllocations(plan, result); err != nil {
					conflict = cerr.Conflict(fmt.Errorf("%s: %w", op, err))
				} else {
					evidence, evidenceErr := collectionSettlementEvidence(result)
					if evidenceErr != nil {
						return evidenceErr
					}
					conflict = q.VerifySettlementEvidence(ctx, current.ID, result.CollectionPaymentID, result.SnapshotRevision, plan.Currency, plan.TotalMinor, *result.PostedAt, evidence)
				}
				if conflict == nil {
					return nil
				}
				if !cerr.IsCode(conflict, cerr.CodeConflict) && !cerr.IsCode(conflict, cerr.CodeResourceNotFound) {
					return conflict
				}
				// Keep the prior accounting and exposure effect intact. The
				// conflicting observation is persisted as an operational incident.
				reason := "financial_evidence_conflict"
				_, err = q.Advance(
					ctx,
					current.ID,
					current.Version,
					current.Status,
					current.FinancialCollectionPaymentID,
					current.SnapshotRevision,
					nil,
					&reason,
					uc.now(),
					true,
				)
				return err
			}

			if current.Status.IsTerminal() {
				return cerr.Conflict(fmt.Errorf("batch already terminal"))
			}

			var reviewReason *string
			if isCollectionReversalReview(current) {
				// A genuinely newer clean FC receipt can still settle the
				// original obligation, without erasing the unresolved reversal
				// history. Same-revision contradictory evidence is not authority.
				reversalRevision, err := q.LatestReversalRevision(ctx, current.ID)
				if err != nil {
					return err
				}

				if reversalRevision < 1 || result.AggregateRevision <= reversalRevision {
					return cerr.Conflict(fmt.Errorf("%s: posting does not supersede the reversal observation", op))
				}

				reviewReason = current.LastReasonCode
			}

			// Persist local success and all installment/exposure effects inside
			// one transaction. Any application error rolls back the state too.
			_, err = q.Advance(
				ctx,
				current.ID,
				current.Version,
				model.PostedRepaymentBatchStatus,
				&result.CollectionPaymentID,
				result.SnapshotRevision,
				nil,
				reviewReason,
				uc.now(),
				true,
			)
			if err != nil {
				return err
			}

			if err := uc.applier.ApplyPosted(ctx, tx, plan, result); err != nil {
				return err
			}

			if err := q.ReleaseClaims(ctx, current.ID, uc.now()); err != nil {
				return err
			}
			newlyApplied = true
			return nil
		})
	})
	if err != nil {
		return err
	}
	if conflict != nil {
		return conflict
	}
	if !newlyApplied {
		return nil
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
			current, err := q.LockByID(ctx, row.ID)
			if err != nil {
				return err
			}

			if err := validateAggregateObservation(current, result); err != nil {
				return err
			}
			if current.Status.IsTerminal() {
				return nil
			}

			if _, err := q.Advance(
				ctx,
				current.ID,
				current.Version,
				next,
				&result.CollectionPaymentID,
				result.SnapshotRevision,
				nil,
				nil,
				uc.now(),
				true,
			); err != nil {
				return err
			}

			return q.ReleaseClaims(ctx, current.ID, uc.now())
		})
	})
}

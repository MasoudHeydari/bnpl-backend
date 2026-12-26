package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type payoutHistoryEntry struct {
	Disposition payoutObservationDisposition                  `json:"disposition"`
	Observation extmerchantsettlement.PayoutStatusObservation `json:"observation"`
}

func acceptanceFromInstallment(row model.MerchantSettlementInstallment) extmerchantsettlement.SettlementAcceptance {
	return extmerchantsettlement.SettlementAcceptance{AllocationID: derefString(row.FinancialSettlementAllocationID), PayoutID: derefString(row.FinancialSettlementInstructionID), PayoutAttemptID: derefString(row.FinancialSettlementAttemptID)}
}

// readAcceptedPayout verifies that the local projection is backed by the
// original accepted request before querying the official read-only RPC.
func (w *SettlementLifecycle) readAcceptedPayout(ctx context.Context, row model.MerchantSettlementInstallment) (extmerchantsettlement.SettlementAcceptance, error) {
	const op = "merchantsettlementuc.SettlementLifecycle.readAcceptedPayout"
	var zero extmerchantsettlement.SettlementAcceptance
	accepted, valid := acceptanceFromInstallment(row).Normalize()
	if !valid {
		return zero, cerr.Conflict(fmt.Errorf("%s: payout projection lacks complete acceptance", op))
	}
	key := payoutJournalForInstallment(row.ID)
	journal, found, err := readImmutableReceipt[settlementPayoutCommandEvidence](ctx, w, key.CommandID, settlementPayoutCommand)
	if err != nil {
		return zero, err
	}
	if !found || journal.Intent.InstallmentID != row.ID || journal.Intent.Journal != key ||
		journal.Intent.MerchantID.String() != derefString(row.DispatchMerchantID) || journal.Intent.EntitlementID.String() != derefString(row.DispatchEntitlementID) ||
		journal.Intent.AmountMinor <= 0 || uint64(journal.Intent.AmountMinor) != row.AmountMinor {
		return zero, cerr.Conflict(fmt.Errorf("%s: payout projection does not match the journal", op))
	}
	stored, found, err := commandreceipt.Read[extmerchantsettlement.SettlementAcceptance](ctx, w.pool, w.receipts, key.ReceiptID, settlementPayoutReceipt, journal)
	if err != nil {
		return zero, err
	}
	if !found || stored != accepted {
		return zero, cerr.Conflict(fmt.Errorf("%s: payout projection differs from original acceptance", op))
	}
	err = commandreceipt.RequireFinancialPrerequisites(ctx, w.pool, w.executions,
		[]commandreceipt.ExecutionPrerequisite{executionReceiptPrerequisite(key.CommandID, settlementPayoutCommand, journal, accepted)})
	if err != nil {
		return zero, err
	}
	return accepted, nil
}

// reconcileSharedPayout reads a known payout; it cannot start or replace one.
func (uc *UseCase) reconcileSharedPayout(ctx context.Context, w *SettlementLifecycle, row model.MerchantSettlementInstallment, result *ProcessResult) error {
	accepted, err := w.readAcceptedPayout(ctx, row)
	if err != nil {
		return err
	}
	payoutID, err := uuid.Parse(accepted.PayoutID)
	if err != nil {
		return err
	}
	observed, err := w.client.GetSettlementPayoutStatus(ctx, payoutID)
	if err != nil {
		return err
	}
	return uc.applySharedPayoutObservation(ctx, w, row, accepted, observed, result)
}

// applySharedPayoutObservation serializes authoritative results by the original
// payout identity and FC transition timestamp. It records conflicting or
// unorderable evidence without inventing timestamps or financial finality.
func (uc *UseCase) applySharedPayoutObservation(ctx context.Context, w *SettlementLifecycle, leased model.MerchantSettlementInstallment, accepted extmerchantsettlement.SettlementAcceptance, observed extmerchantsettlement.PayoutStatusObservation, result *ProcessResult) error {
	const op = "merchantsettlementuc.UseCase.applySharedPayoutObservation"
	var appliedStatus extmerchantsettlement.PayoutStatus
	var disposition payoutObservationDisposition
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			// A conflict can arrive while the status RPC is in flight. Fence
			// financial projection on the execution before the domain locks.
			key := payoutJournalForInstallment(leased.ID)
			execution, err := commandreceipt.SuccessfulFinancialExecutionTx(ctx, tx, w.executions, key.CommandID, settlementPayoutCommand)
			if err != nil {
				return err
			}
			var persisted extmerchantsettlement.SettlementAcceptance
			if err := json.Unmarshal(execution.Result, &persisted); err != nil || persisted != accepted {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: accepted payout differs from execution", op))
			}
			planQ, installmentQ := uc.plan.Tx(tx), uc.installment.Tx(tx)
			link, err := planQ.GetByID(ctx, leased.PlanID)
			if err != nil {
				return err
			}
			contractQ := uc.contract.Tx(tx)
			contract, err := contractQ.LockByID(ctx, link.ContractID)
			if err != nil {
				return err
			}
			plan, err := planQ.LockByID(ctx, leased.PlanID)
			if err != nil {
				return err
			}
			current, err := installmentQ.LockByID(ctx, leased.ID)
			if err != nil {
				return err
			}
			if current.PlanID != plan.ID || acceptanceFromInstallment(current) != accepted {
				return cerr.Conflict(fmt.Errorf("%s: accepted payout identity changed", op))
			}
			var previous *extmerchantsettlement.PayoutStatusObservation
			if len(current.PayoutStatusEvidence) > 0 {
				previous = new(extmerchantsettlement.PayoutStatusObservation)
				if err := json.Unmarshal(current.PayoutStatusEvidence, previous); err != nil {
					return cerr.ServiceUnavailable(fmt.Errorf("%s: invalid stored payout evidence: %w", op, err))
				}
			}
			now := uc.clock.Now().UTC()
			disposition = assessPayoutObservation(accepted, previous, observed)
			if current.PayoutStatusConflict && disposition == payoutObservationAdvance {
				disposition = payoutObservationConflict
			}
			if disposition == payoutObservationAdvance && !validFinancialOccurrence(observed.ChangedAt, current, now) {
				disposition = payoutObservationConflict
			}
			var evidence json.RawMessage
			if disposition == payoutObservationAdvance {
				evidence, err = json.Marshal(observed)
				if err != nil {
					return err
				}
				// The historical succeeded state and its original instant are
				// retained after reversal. Current financial truth comes from the
				// authoritative observation; the reversed share is never claimable.
				if current.Status == model.SentMerchantSettlementInstallmentStatus {
					switch observed.Status {
					case extmerchantsettlement.PayoutSucceeded:
						current, err = installmentQ.MarkSucceeded(ctx, repo.MarkMerchantSettlementInstallmentSucceededParams{ID: current.ID,
							FinancialSettlementInstructionID: &accepted.PayoutID, FinancialSettlementAttemptID: &accepted.PayoutAttemptID, SucceededAt: *observed.ChangedAt, UpdatedAt: now})
						if err != nil {
							return err
						}
						appliedStatus = observed.Status
					case extmerchantsettlement.PayoutFailed, extmerchantsettlement.PayoutCancelled, extmerchantsettlement.PayoutReversed:
						current, err = installmentQ.MarkFailed(ctx, repo.MarkMerchantSettlementInstallmentFailedParams{ID: current.ID,
							ErrorCode: "financial_core_" + string(observed.Status), UpdatedAt: now, FailedAt: *observed.ChangedAt,
							FinancialSettlementInstructionID: accepted.PayoutID, FinancialSettlementAttemptID: accepted.PayoutAttemptID})
						if err != nil {
							return err
						}
						appliedStatus = observed.Status
					}
				}
			}
			entry, err := json.Marshal(payoutHistoryEntry{Disposition: disposition, Observation: observed})
			if err != nil {
				return err
			}
			// A successful payout stays eligible for a slower authoritative
			// reversal check. Other terminal observations never requeue dispatch.
			var next *time.Time
			schedule := false
			status := extmerchantsettlement.PayoutStatus("")
			if disposition == payoutObservationAdvance {
				status = observed.Status
			} else if previous != nil {
				status = previous.Status
			}
			switch status {
			case extmerchantsettlement.PayoutSucceeded:
				at := now.Add(uc.settings.SuccessfulPayoutReconcileDelay)
				next, schedule = &at, true
			case extmerchantsettlement.PayoutFailed, extmerchantsettlement.PayoutCancelled, extmerchantsettlement.PayoutReversed:
				schedule = true
			}
			_, err = installmentQ.RecordPayoutStatus(ctx, repo.RecordMerchantSettlementPayoutStatusParams{ID: current.ID, Entry: entry, Evidence: evidence,
				Conflict: disposition == payoutObservationConflict, ScheduleNext: schedule, NextReconcileAt: next, ReconcileGeneration: leased.ReconcileAttemptCount, UpdatedAt: now})
			if err != nil {
				return err
			}
			if disposition == payoutObservationAdvance && observed.Status == extmerchantsettlement.PayoutReversed {
				adjustmentQ := uc.adjustment.Tx(tx)
				summary, err := adjustmentQ.SummaryByPlanID(ctx, plan.ID)
				if err != nil {
					return err
				}

				rows, err := installmentQ.ListByPlanID(ctx, plan.ID)
				if err != nil {
					return err
				}

				canceled := contract.Status.IsCanceled() || plan.Status == model.CanceledMerchantSettlementPlanStatus
				if contract.Status.IsCanceling() && plan.Status == model.CompletedMerchantSettlementPlanStatus {
					commissionQ := uc.commission.Tx(tx)
					commission, err := commissionQ.LockByContractID(ctx, contract.ID)
					if err != nil {
						return err
					}

					canceled = commission.Status == model.CanceledMerchantCommissionStatus
				}
				position, err := settlementFinancialPosition(plan, rows, summary, canceled)
				if err != nil {
					return err
				}

				if position.GrossOverpaymentAmountMinor != plan.RecoverableAmountMinor {
					_, err = planQ.UpdateStatus(ctx, repo.UpdateMerchantSettlementPlanStatusParams{
						ID: plan.ID, Status: plan.Status, RecoverableAmountMinor: &position.GrossOverpaymentAmountMinor, UpdatedAt: now,
					})
					if err != nil {
						return err
					}
				}

				return adjustmentQ.SuppressInvalidPendingRecoveries(ctx, plan.ID, now)
			}

			if disposition == payoutObservationConflict {
				adjustmentQ := uc.adjustment.Tx(tx)
				if err := adjustmentQ.SuppressInvalidPendingRecoveries(ctx, plan.ID, now); err != nil {
					return err
				}
			}

			if appliedStatus == extmerchantsettlement.PayoutSucceeded {
				if contract.Status == model.CanceledContractStatus || plan.Status == model.CanceledMerchantSettlementPlanStatus {
					return uc.recordLateSuccessAfterCancel(ctx, tx, planQ, plan, current, now)
				}
				return uc.completePlanIfSettled(ctx, tx, planQ, installmentQ, plan, now)
			}
			return nil
		})
	})
	if err != nil {
		return err
	}
	if disposition == payoutObservationAdvance {
		switch observed.Status {
		case extmerchantsettlement.PayoutRequested:
			result.Requested++
		case extmerchantsettlement.PayoutProcessing:
			result.Processing++
		case extmerchantsettlement.PayoutUnknown:
			result.Unknown++
		case extmerchantsettlement.PayoutReversed:
			result.Reversed++
		}
	}
	if disposition != payoutObservationDuplicate {
		uc.logger.WithContext(ctx).Info(log.Text("merchant_settlement.payout.observed", "Financial Core payout observation recorded"),
			log.TextAttr("installment_id", leased.ID.String()), log.TextAttr("request_id", payoutJournalForInstallment(leased.ID).CommandID.String()),
			log.TextAttr("allocation_id", accepted.AllocationID), log.TextAttr("payout_id", accepted.PayoutID), log.TextAttr("payout_attempt_id", accepted.PayoutAttemptID),
			log.TextAttr("financial_status", string(observed.Status)), log.TextAttr("disposition", string(disposition)))
	}
	switch appliedStatus {
	case extmerchantsettlement.PayoutSucceeded:
		result.Succeeded++
	case extmerchantsettlement.PayoutFailed, extmerchantsettlement.PayoutCancelled, extmerchantsettlement.PayoutReversed:
		result.Failed++
	default:
		if disposition == payoutObservationConflict {
			result.Mismatched++
			result.ManualReview++
		} else if disposition == payoutObservationUnordered {
			result.Unresolved++
		}
	}
	return nil
}

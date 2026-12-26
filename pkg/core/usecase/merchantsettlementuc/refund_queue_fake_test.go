package merchantsettlementuc

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type adjustmentRepo struct{ s *store }

func (r adjustmentRepo) Tx(repo.Tx) repo.MerchantSettlementAdjustmentTxQueryer {
	return adjustmentTxQ(r)
}

type adjustmentTxQ struct{ s *store }

func (q adjustmentTxQ) InsertAdjustment(_ context.Context, row model.MerchantSettlementAdjustment) (model.MerchantSettlementAdjustment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row.ID = model.MerchantSettlementAdjustmentID(uuid.New())
	q.s.adjustments[row.ID] = row
	return row, nil
}

func (q adjustmentTxQ) FindAdjustment(_ context.Context, key string) (model.MerchantSettlementAdjustment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	for _, row := range q.s.adjustments {
		if row.CommandKey == key {
			return row, nil
		}
	}

	return model.MerchantSettlementAdjustment{}, notFound()
}

func (q adjustmentTxQ) ClaimRecoveries(_ context.Context, in repo.ClaimMerchantRecoveries) ([]model.MerchantSettlementAdjustment, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	var out []model.MerchantSettlementAdjustment
	for _, row := range q.s.adjustments {
		active := q.s.contracts[row.ContractID].Status == model.ActiveContractStatus
		initialOrRetried := row.State == model.MerchantRecoveryPending && (!in.ObserveOnly && active)
		if (initialOrRetried || row.State == model.MerchantRecoveryAccepted || row.State == model.MerchantRecoveryUnresolved) && !row.NextAttemptAt.After(in.Now) {
			out = append(out, row)
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if !out[i].NextAttemptAt.Equal(out[j].NextAttemptAt) {
			return out[i].NextAttemptAt.Before(out[j].NextAttemptAt)
		}

		return strings.Compare(out[i].ID.String(), out[j].ID.String()) < 0
	})
	if len(out) > in.Limit {
		out = out[:in.Limit]
	}

	for i, row := range out {
		row.NextAttemptAt = in.LeaseUntil
		row.ClaimGeneration++
		out[i] = row
		q.s.adjustments[row.ID] = row
	}

	return out, nil
}

func (q adjustmentTxQ) AuthorizeRecoveryDispatch(_ context.Context, id model.MerchantSettlementAdjustmentID, generation int64, now time.Time) (bool, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()
	row, ok := q.s.adjustments[id]
	if !ok || row.ClaimGeneration != generation || row.State != model.MerchantRecoveryPending || !row.NextAttemptAt.After(now) ||
		q.s.contracts[row.ContractID].Status != model.ActiveContractStatus {
		return false, nil
	}

	row.DispatchAuthorizedAt = &now
	row.State = model.MerchantRecoveryUnresolved
	q.s.adjustments[id] = row
	return true, nil
}

func (q adjustmentTxQ) SuppressInvalidPendingRecoveries(_ context.Context, id model.MerchantSettlementPlanID, now time.Time) error {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()
	var exposure, pending uint64
	for _, row := range q.s.adjustments {
		if row.PlanID != id {
			continue
		}
		if row.DispatchAuthorizedAt != nil && row.State != model.MerchantRecoveryFailed {
			exposure += row.RecoveryDeltaAmountMinor
		}
		if row.State == model.MerchantRecoveryPending {
			pending += row.RecoveryDeltaAmountMinor
		}
	}

	plan := q.s.plans[id]
	for key, row := range q.s.adjustments {
		if row.PlanID != id || row.State != model.MerchantRecoveryPending {
			continue
		}
		status := q.s.contracts[row.ContractID].Status
		if status == model.CancelingContractStatus || status == model.CanceledContractStatus ||
			pending > plan.RecoverableAmountMinor-min(exposure, plan.RecoverableAmountMinor) {
			row.State = model.MerchantRecoveryManualReview
			row.UpdatedAt = now
			q.s.adjustments[key] = row
		}
	}
	return nil
}

func (q adjustmentTxQ) ResolveRecovery(_ context.Context, in repo.ResolveMerchantRecovery) (bool, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.adjustments[in.ID]
	if !ok || row.ClaimGeneration != in.ClaimGeneration || !row.NextAttemptAt.After(in.Now) {
		return false, nil
	}

	row.State = in.State
	row.FinancialAdjustmentID = in.FinancialAdjustmentID
	row.AuthoritativeResultRef = in.AuthoritativeResultRef
	row.AuthoritativeOccurredAt = in.AuthoritativeOccurredAt
	row.NextAttemptAt = in.NextAttemptAt
	row.UpdatedAt = in.Now
	q.s.adjustments[row.ID] = row
	return true, nil
}

func (q adjustmentTxQ) InsertRefund(_ context.Context, row model.AuthoritativeMerchantRefund) (bool, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	for _, prior := range q.s.refunds {
		if sameRefundIdentity(prior, row) {
			return false, nil
		}
	}

	q.s.refunds[row.EventID] = row
	return true, nil
}
func (q adjustmentTxQ) FindRefund(_ context.Context, row model.AuthoritativeMerchantRefund) (model.AuthoritativeMerchantRefund, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	for _, prior := range q.s.refunds {
		if sameRefundIdentity(prior, row) {
			return prior, nil
		}
	}

	return model.AuthoritativeMerchantRefund{}, notFound()
}
func sameRefundIdentity(a, b model.AuthoritativeMerchantRefund) bool {
	return a.EventID == b.EventID || a.RefundID == b.RefundID ||
		a.FinancialRefundRef == b.FinancialRefundRef ||
		(a.ContractID == b.ContractID && a.Revision == b.Revision)
}
func (q adjustmentTxQ) DueRefunds(_ context.Context, now time.Time, limit int) ([]model.AuthoritativeMerchantRefund, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	var out []model.AuthoritativeMerchantRefund
	for _, row := range q.s.refunds {
		if row.AppliedAt != nil || row.NextAttemptAt.After(now) {
			continue
		}

		ready := row.Revision == 1
		for _, prior := range q.s.refunds {
			ready = ready || (prior.ContractID == row.ContractID && prior.Revision == row.Revision-1 && prior.AppliedAt != nil)
		}

		if ready {
			out = append(out, row)
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].EventID < out[j].EventID })
	if len(out) > limit {
		out = out[:limit]
	}

	return out, nil
}
func (q adjustmentTxQ) LockRefund(_ context.Context, id string) (model.AuthoritativeMerchantRefund, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.refunds[id]
	if !ok {
		return row, notFound()
	}

	return row, nil
}
func (q adjustmentTxQ) MarkRefund(_ context.Context, in repo.MarkMerchantRefund) error {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	row, ok := q.s.refunds[in.EventID]
	if ok && row.AppliedAt == nil {
		row.AppliedAt = in.AppliedAt
		row.NextAttemptAt = in.NextAttemptAt
		q.s.refunds[in.EventID] = row
	}

	return nil
}

func (q adjustmentTxQ) SummaryByPlanID(_ context.Context, id model.MerchantSettlementPlanID) (model.MerchantSettlementAdjustmentSummary, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	var out model.MerchantSettlementAdjustmentSummary
	for _, row := range q.s.adjustments {
		if row.PlanID != id {
			continue
		}

		if !strings.HasPrefix(row.CommandKey, "late_settlement:") && (out.Latest == nil ||
			row.RevisedGrossAmountMinor < out.Latest.RevisedGrossAmountMinor) {
			out.Latest = &row
		}

		if row.DispatchAuthorizedAt != nil {
			out.RequestedAmountMinor += row.RecoveryDeltaAmountMinor
			out.CancellationRequiresReview = out.CancellationRequiresReview || row.State != model.MerchantRecoveryFailed
			if row.State != model.MerchantRecoveryFailed {
				out.DispatchedExposureAmountMinor += row.RecoveryDeltaAmountMinor
			}
		}

		if row.State == model.MerchantRecoveryPending {
			out.PendingAmountMinor += row.RecoveryDeltaAmountMinor
		}

		out.NeedsReview = out.NeedsReview || row.State == model.MerchantRecoveryManualReview

		if row.FinancialAdjustmentID != nil && row.State != model.MerchantRecoveryFailed {
			out.AcceptedAmountMinor += row.RecoveryDeltaAmountMinor
		}

		if row.State == model.MerchantRecoverySucceeded {
			out.SucceededAmountMinor += row.RecoveryDeltaAmountMinor
		}
	}

	raw := q.s.plans[id].RecoverableAmountMinor
	if raw > out.SucceededAmountMinor {
		out.OutstandingAmountMinor = raw - out.SucceededAmountMinor
	}

	return out, nil
}

package merchantsettlementuc

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// SettlementFinancialPosition is the shared current economic position of the validated schedule.
// An unresolved instruction is not an authoritative payout or a retryable balance.
type SettlementFinancialPosition struct {
	AuthoritativelyPaidAmountMinor  uint64
	ScheduledAmountMinor            uint64
	UnresolvedAmountMinor           uint64
	ResidualPayableAmountMinor      uint64
	HistoricalPaidAmountMinor       uint64
	ReversedAmountMinor             uint64
	EffectiveRecoverableAmountMinor uint64
	// Allocated is confirmed FC allocation; unallocated excludes ambiguous dispatch.
	AllocatedAmountMinor                     uint64
	UnallocatedAmountMinor                   uint64
	AllocationUncertaintyAmountMinor         uint64
	OutstandingMerchantObligationAmountMinor uint64
	AlreadyRecoveredAmountMinor              uint64
	GrossOverpaymentAmountMinor              uint64
	NeedsReview                              bool
}

// InstallmentPayoutView expresses current FC payout truth independently of
// the immutable commercial/dispatch history. An acceptance is not a payment.
type InstallmentPayoutView struct {
	Status      string
	ChangedAt   *time.Time
	NeedsReview bool
}

func CurrentInstallmentPayout(row model.MerchantSettlementInstallment) InstallmentPayoutView {
	out := InstallmentPayoutView{NeedsReview: row.PayoutStatusConflict || strings.HasPrefix(derefString(row.LastErrorCode), "manual_review")}
	if len(row.PayoutStatusEvidence) > 0 {
		var evidence extmerchantsettlement.PayoutStatusObservation
		if err := json.Unmarshal(row.PayoutStatusEvidence, &evidence); err != nil || !evidence.IsValid() || evidence.ChangedAt == nil {
			out.Status = "unknown"
			out.NeedsReview = true
			return out
		}
		out.Status = string(evidence.Status)
		out.ChangedAt = evidence.ChangedAt
		switch evidence.Status {
		case extmerchantsettlement.PayoutFailed, extmerchantsettlement.PayoutCancelled, extmerchantsettlement.PayoutReversed:
			out.NeedsReview = true
		}
		return out
	}
	switch row.Status {
	case model.PendingMerchantSettlementInstallmentStatus, model.AdjustedMerchantSettlementInstallmentStatus:
		out.Status = "scheduled"
	case model.ClaimedMerchantSettlementInstallmentStatus:
		out.Status = "awaiting_dispatch"
	case model.SentMerchantSettlementInstallmentStatus:
		if row.FinancialSettlementAllocationID != nil {
			out.Status = "accepted"
		} else {
			out.Status = "awaiting_acceptance"
		}
	case model.SucceededMerchantSettlementInstallmentStatus:
		out.Status = "succeeded"
		out.ChangedAt = row.SucceededAt
	case model.FailedMerchantSettlementInstallmentStatus:
		out.Status = "failed"
		out.ChangedAt = row.FailedAt
		out.NeedsReview = true
	case model.CanceledMerchantSettlementInstallmentStatus:
		out.Status = "not_dispatched_cancelled"
	default:
		out.Status = "unknown"
		out.NeedsReview = true
	}
	return out
}

// SettlementPayoutView is the public read projection of the common financial position.
type SettlementPayoutView = SettlementFinancialPosition

// settlementFinancialPosition preserves the frozen allocation capacity and
// historical success independently of the current economic disposition.
// An FC reversal never creates a new scheduled share.
func settlementFinancialPosition(
	plan model.MerchantSettlementPlan,
	rows []model.MerchantSettlementInstallment,
	summary model.MerchantSettlementAdjustmentSummary,
	canceled bool,
) (SettlementFinancialPosition, error) {
	const op = "merchantsettlementuc.settlementFinancialPosition"
	var out SettlementFinancialPosition
	var err error
	add := func(target *uint64, amount uint64) {
		if err == nil {
			*target, err = model.AddAmountMinor(*target, amount)
		}
	}
	for _, row := range rows {
		current := CurrentInstallmentPayout(row)
		out.NeedsReview = out.NeedsReview || current.NeedsReview
		if current.Status == string(extmerchantsettlement.PayoutReversed) {
			add(&out.ReversedAmountMinor, row.AmountMinor)
		}

		if row.FinancialSettlementAllocationID != nil {
			add(&out.AllocatedAmountMinor, row.AmountMinor)
		} else if row.Status == model.SentMerchantSettlementInstallmentStatus ||
			row.Status == model.SucceededMerchantSettlementInstallmentStatus ||
			row.Status == model.FailedMerchantSettlementInstallmentStatus {
			// Without a receipt the share cannot be proved unallocated.
			add(&out.AllocationUncertaintyAmountMinor, row.AmountMinor)
		}

		switch row.Status {
		case model.SucceededMerchantSettlementInstallmentStatus:
			add(&out.HistoricalPaidAmountMinor, row.AmountMinor)
			if current.Status == string(extmerchantsettlement.PayoutSucceeded) {
				add(&out.AuthoritativelyPaidAmountMinor, row.AmountMinor)
			} else if current.Status != string(extmerchantsettlement.PayoutReversed) {
				return SettlementFinancialPosition{}, fmt.Errorf("%s: invalid current evidence of historical success", op)
			}

		case model.PendingMerchantSettlementInstallmentStatus, model.AdjustedMerchantSettlementInstallmentStatus, model.ClaimedMerchantSettlementInstallmentStatus:
			add(&out.ScheduledAmountMinor, row.AmountMinor)

		case model.SentMerchantSettlementInstallmentStatus:
			add(&out.UnresolvedAmountMinor, row.AmountMinor)
		}
	}
	if err != nil {
		return SettlementFinancialPosition{}, fmt.Errorf("%s: summarize installments: %w", op, err)
	}

	capacity := plan.NetSettlementAmountMinor
	used, err := model.AddAmountMinor(out.AllocatedAmountMinor, out.AllocationUncertaintyAmountMinor)
	if err != nil || used > capacity {
		return SettlementFinancialPosition{}, fmt.Errorf("%s: allocated capacity exceeds frozen net", op)
	}

	out.UnallocatedAmountMinor = capacity - used
	net := capacity
	if summary.Latest != nil {
		net = summary.Latest.RevisedNetAmountMinor
	}
	if canceled {
		net = 0
	}

	out.AlreadyRecoveredAmountMinor = summary.SucceededAmountMinor
	if out.AuthoritativelyPaidAmountMinor >= net {
		out.GrossOverpaymentAmountMinor = out.AuthoritativelyPaidAmountMinor - net
		out.EffectiveRecoverableAmountMinor = out.GrossOverpaymentAmountMinor - min(out.GrossOverpaymentAmountMinor, out.AlreadyRecoveredAmountMinor)
		out.OutstandingMerchantObligationAmountMinor = out.AlreadyRecoveredAmountMinor - min(out.AlreadyRecoveredAmountMinor, out.GrossOverpaymentAmountMinor)
	} else {
		out.OutstandingMerchantObligationAmountMinor, err = model.AddAmountMinor(net-out.AuthoritativelyPaidAmountMinor, out.AlreadyRecoveredAmountMinor)
		if err != nil {
			return SettlementFinancialPosition{}, fmt.Errorf("%s: outstanding obligation: %w", op, err)
		}
	}

	remaining := out.OutstandingMerchantObligationAmountMinor
	if !canceled {
		remaining -= min(remaining, out.ScheduledAmountMinor)
		remaining -= min(remaining, out.UnresolvedAmountMinor)
	}
	out.ResidualPayableAmountMinor = remaining
	out.NeedsReview = out.NeedsReview || remaining > 0 || summary.NeedsReview

	return out, nil
}

package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// SettlementPlanView is a settlement plan together with its installments
// ordered by sequence.
type SettlementPlanView struct {
	// Plan is the frozen settlement plan header.
	Plan model.MerchantSettlementPlan

	// ContractStatus reports commercial cancellation independently of historical payout.
	ContractStatus model.ContractStatus

	// Payout separates confirmed payments from the remaining and unresolved obligations.
	Payout SettlementPayoutView

	// Installments are the plan's scheduled shares ordered by sequence. It is
	// never nil; a plan without installments yields an empty slice.
	Installments []model.MerchantSettlementInstallment

	// Adjustments summarizes the latest revision and authoritative recovery in the same snapshot.
	Adjustments model.MerchantSettlementAdjustmentSummary
}

// SettlementPayoutView is a read-only projection of the validated payout schedule.
// An unresolved instruction is not an authoritative payout or a retryable balance.
type SettlementPayoutView struct {
	AuthoritativelyPaidAmountMinor  uint64
	ScheduledAmountMinor            uint64
	UnresolvedAmountMinor           uint64
	ResidualPayableAmountMinor      uint64
	HistoricalPaidAmountMinor       uint64
	ReversedAmountMinor             uint64
	EffectiveRecoverableAmountMinor uint64
	NeedsReview                     bool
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
		if err := json.Unmarshal(row.PayoutStatusEvidence, &evidence); err != nil || !evidence.IsValid() {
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

func (v SettlementPlanView) payout() SettlementPayoutView {
	var payout SettlementPayoutView

	for _, row := range v.Installments {
		current := CurrentInstallmentPayout(row)
		payout.NeedsReview = payout.NeedsReview || current.NeedsReview
		if current.Status == string(extmerchantsettlement.PayoutReversed) {
			payout.ReversedAmountMinor += row.AmountMinor
		}
		switch row.Status {
		case model.SucceededMerchantSettlementInstallmentStatus:
			payout.HistoricalPaidAmountMinor += row.AmountMinor
			if current.Status == string(extmerchantsettlement.PayoutSucceeded) {
				payout.AuthoritativelyPaidAmountMinor += row.AmountMinor
			}

		case model.PendingMerchantSettlementInstallmentStatus,
			model.ClaimedMerchantSettlementInstallmentStatus,
			model.AdjustedMerchantSettlementInstallmentStatus:
			payout.ScheduledAmountMinor += row.AmountMinor

		case model.SentMerchantSettlementInstallmentStatus:
			payout.UnresolvedAmountMinor += row.AmountMinor
		}
	}

	if v.ContractStatus.IsCanceled() || v.Plan.Status == model.CanceledMerchantSettlementPlanStatus {
		payout.EffectiveRecoverableAmountMinor = payout.AuthoritativelyPaidAmountMinor
		return payout
	}

	net := v.Plan.NetSettlementAmountMinor
	if latest := v.Adjustments.Latest; latest != nil {
		net = latest.RevisedNetAmountMinor
	}

	remaining := net - min(net, payout.AuthoritativelyPaidAmountMinor)
	remaining -= min(remaining, payout.ScheduledAmountMinor)
	payout.ResidualPayableAmountMinor = remaining - min(remaining, payout.UnresolvedAmountMinor)
	payout.EffectiveRecoverableAmountMinor = payout.AuthoritativelyPaidAmountMinor - min(net, payout.AuthoritativelyPaidAmountMinor)
	payout.NeedsReview = payout.NeedsReview || payout.ResidualPayableAmountMinor > 0

	return payout
}

// Reader serves read-only merchant commission and settlement plan queries.
//
// Historical reads remain available independently of payout worker settings.
type Reader struct {
	pool            repo.Pool
	commission      repo.MerchantCommission
	plan            repo.MerchantSettlementPlan
	installment     repo.MerchantSettlementInstallment
	adjustment      repo.MerchantSettlementAdjustment
	contract        repo.Contract
	merchantProfile repo.MerchantProfile
}

// NewReader constructs the read-only commission and settlement query use case.
func NewReader(
	pool repo.Pool,
	commission repo.MerchantCommission,
	plan repo.MerchantSettlementPlan,
	installment repo.MerchantSettlementInstallment,
	adjustment repo.MerchantSettlementAdjustment,
	contract repo.Contract,
	merchantProfile repo.MerchantProfile,
) (*Reader, error) {
	const op = "merchantsettlementuc.NewReader"

	if nilDependency(pool) {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if nilDependency(commission) || nilDependency(plan) || nilDependency(installment) || nilDependency(adjustment) {
		return nil, fmt.Errorf("%s: commission, plan, installment, and adjustment repositories are required", op)
	}

	if nilDependency(contract) || nilDependency(merchantProfile) {
		return nil, fmt.Errorf("%s: contract and merchant profile repositories are required", op)
	}

	return &Reader{
		pool:            pool,
		commission:      commission,
		plan:            plan,
		installment:     installment,
		adjustment:      adjustment,
		contract:        contract,
		merchantProfile: merchantProfile,
	}, nil
}

// GetCommissionByContractID returns the commission of any contract (admin
// scope). A missing contract is CONTRACT_NOT_FOUND; a contract without a
// commission is a resource-not-found for the commission.
func (r *Reader) GetCommissionByContractID(
	ctx context.Context,
	contractID model.ContractID,
) (model.MerchantCommission, error) {
	const op = "merchantsettlementuc.Reader.GetCommissionByContractID"

	if contractID.IsZero() {
		return model.MerchantCommission{}, contractIDRequiredError()
	}

	commission, err := r.getCommission(ctx, nil, contractID)
	if err != nil {
		return model.MerchantCommission{}, fmt.Errorf("%s: %w", op, err)
	}

	return commission, nil
}

// GetCommissionByContractIDForMerchant returns the commission of a contract
// owned by the merchant identified by externalMerchantID. A contract of another
// merchant is reported as CONTRACT_NOT_FOUND so that its existence is not
// disclosed.
func (r *Reader) GetCommissionByContractIDForMerchant(
	ctx context.Context,
	externalMerchantID model.ExternalMerchantID,
	contractID model.ContractID,
) (model.MerchantCommission, error) {
	const op = "merchantsettlementuc.Reader.GetCommissionByContractIDForMerchant"

	if externalMerchantID.IsZero() {
		return model.MerchantCommission{}, merchantIDRequiredError()
	}

	if contractID.IsZero() {
		return model.MerchantCommission{}, contractIDRequiredError()
	}

	commission, err := r.getCommission(ctx, &externalMerchantID, contractID)
	if err != nil {
		return model.MerchantCommission{}, fmt.Errorf("%s: %w", op, err)
	}

	return commission, nil
}

// GetSettlementPlanByContractID returns the settlement plan with its
// installments for any contract (admin scope). A contract without a plan is a
// resource-not-found for the plan; a plan without installments returns an empty
// installment list.
func (r *Reader) GetSettlementPlanByContractID(
	ctx context.Context,
	contractID model.ContractID,
) (SettlementPlanView, error) {
	const op = "merchantsettlementuc.Reader.GetSettlementPlanByContractID"

	if contractID.IsZero() {
		return SettlementPlanView{}, contractIDRequiredError()
	}

	view, err := r.getSettlementPlan(ctx, nil, contractID)
	if err != nil {
		return SettlementPlanView{}, fmt.Errorf("%s: %w", op, err)
	}

	return view, nil
}

// GetSettlementPlanByContractIDForMerchant returns the settlement plan with
// installments of a contract owned by the merchant identified by
// externalMerchantID. Contracts of other merchants are reported as
// CONTRACT_NOT_FOUND.
func (r *Reader) GetSettlementPlanByContractIDForMerchant(
	ctx context.Context,
	externalMerchantID model.ExternalMerchantID,
	contractID model.ContractID,
) (SettlementPlanView, error) {
	const op = "merchantsettlementuc.Reader.GetSettlementPlanByContractIDForMerchant"

	if externalMerchantID.IsZero() {
		return SettlementPlanView{}, merchantIDRequiredError()
	}

	if contractID.IsZero() {
		return SettlementPlanView{}, contractIDRequiredError()
	}

	view, err := r.getSettlementPlan(ctx, &externalMerchantID, contractID)
	if err != nil {
		return SettlementPlanView{}, fmt.Errorf("%s: %w", op, err)
	}

	return view, nil
}

func (r *Reader) getCommission(
	ctx context.Context,
	externalMerchantID *model.ExternalMerchantID,
	contractID model.ContractID,
) (model.MerchantCommission, error) {
	const op = "merchantsettlementuc.Reader.getCommission"

	var commission model.MerchantCommission

	err := r.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, scopeErr := r.visibleContract(ctx, tx, externalMerchantID, contractID)
			if scopeErr != nil {
				return scopeErr
			}

			commissionQ := r.commission.Tx(tx)
			found, getErr := commissionQ.GetByContractID(ctx, contractID)
			if getErr != nil {
				if cerr.IsCode(getErr, cerr.CodeResourceNotFound) {
					return commissionNotFoundError(getErr)
				}

				return fmt.Errorf("%s: get commission: %w", op, getErr)
			}

			commission = found

			return nil
		})
	})
	if err != nil {
		return model.MerchantCommission{}, err
	}

	return commission, nil
}

func (r *Reader) getSettlementPlan(
	ctx context.Context,
	externalMerchantID *model.ExternalMerchantID,
	contractID model.ContractID,
) (SettlementPlanView, error) {
	const op = "merchantsettlementuc.Reader.getSettlementPlan"

	var view SettlementPlanView

	err := r.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			contract, scopeErr := r.visibleContract(ctx, tx, externalMerchantID, contractID)
			if scopeErr != nil {
				return scopeErr
			}

			planQ := r.plan.Tx(tx)
			plan, getErr := planQ.GetByContractID(ctx, contractID)
			if getErr != nil {
				if cerr.IsCode(getErr, cerr.CodeResourceNotFound) {
					return settlementPlanNotFoundError(getErr)
				}

				return fmt.Errorf("%s: get plan: %w", op, getErr)
			}

			installmentQ := r.installment.Tx(tx)
			installments, listErr := installmentQ.ListByPlanID(ctx, plan.ID)
			if listErr != nil {
				return fmt.Errorf("%s: list installments: %w", op, listErr)
			}

			if installments == nil {
				installments = []model.MerchantSettlementInstallment{}
			}

			adjustmentQ := r.adjustment.Tx(tx)
			adjustments, summaryErr := adjustmentQ.SummaryByPlanID(ctx, plan.ID)
			if summaryErr != nil {
				return fmt.Errorf("%s: summarize settlement adjustments: %w", op, summaryErr)
			}

			view = SettlementPlanView{
				Plan:           plan,
				ContractStatus: contract.Status,
				Installments:   installments,
				Adjustments:    adjustments,
			}
			view.Payout = view.payout()

			return nil
		})
	})
	if err != nil {
		return SettlementPlanView{}, err
	}

	return view, nil
}

// visibleContract verifies that the contract exists and, when
// externalMerchantID is non-nil, belongs to that merchant. Every failure mode
// that would reveal another merchant's contract collapses to CONTRACT_NOT_FOUND.
func (r *Reader) visibleContract(
	ctx context.Context,
	tx repo.Tx,
	externalMerchantID *model.ExternalMerchantID,
	contractID model.ContractID,
) (model.Contract, error) {
	const op = "merchantsettlementuc.Reader.visibleContract"

	contractQ := r.contract.Tx(tx)
	contract, err := contractQ.GetByID(ctx, contractID)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.Contract{}, contractNotFoundError(err)
		}

		return model.Contract{}, fmt.Errorf("%s: get contract: %w", op, err)
	}

	if externalMerchantID == nil {
		return contract, nil
	}

	merchantProfileQ := r.merchantProfile.Tx(tx)
	profile, err := merchantProfileQ.GetByMerchantID(ctx, *externalMerchantID)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.Contract{}, contractNotFoundError(err)
		}

		return model.Contract{}, fmt.Errorf("%s: get merchant profile: %w", op, err)
	}

	if contract.MerchantProfileID != profile.ID {
		return model.Contract{}, contractNotFoundError(nil)
	}

	return contract, nil
}

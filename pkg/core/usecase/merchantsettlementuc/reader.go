package merchantsettlementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// SettlementPlanView is a settlement plan together with its installments
// ordered by sequence.
type SettlementPlanView struct {
	// Plan is the frozen settlement plan header.
	Plan model.MerchantSettlementPlan

	// Installments are the plan's scheduled shares ordered by sequence. It is
	// never nil; a plan without installments yields an empty slice.
	Installments []model.MerchantSettlementInstallment
}

// Reader serves read-only merchant commission and settlement plan queries.
//
// It is independent of the activation and payout Settings so that history stays
// readable even while assessment is disabled.
type Reader struct {
	pool            repo.Pool
	commission      repo.MerchantCommission
	plan            repo.MerchantSettlementPlan
	installment     repo.MerchantSettlementInstallment
	contract        repo.Contract
	merchantProfile repo.MerchantProfile
}

// NewReader constructs the read-only commission and settlement query use case.
func NewReader(
	pool repo.Pool,
	commission repo.MerchantCommission,
	plan repo.MerchantSettlementPlan,
	installment repo.MerchantSettlementInstallment,
	contract repo.Contract,
	merchantProfile repo.MerchantProfile,
) (*Reader, error) {
	const op = "merchantsettlementuc.NewReader"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if commission == nil || plan == nil || installment == nil {
		return nil, fmt.Errorf("%s: commission, plan, and installment repositories are required", op)
	}

	if contract == nil || merchantProfile == nil {
		return nil, fmt.Errorf("%s: contract and merchant profile repositories are required", op)
	}

	return &Reader{
		pool:            pool,
		commission:      commission,
		plan:            plan,
		installment:     installment,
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
		scopeErr := r.ensureContractVisible(ctx, conn, externalMerchantID, contractID)
		if scopeErr != nil {
			return scopeErr
		}

		commissionQ := r.commission.Conn(conn)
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
		scopeErr := r.ensureContractVisible(ctx, conn, externalMerchantID, contractID)
		if scopeErr != nil {
			return scopeErr
		}

		planQ := r.plan.Conn(conn)
		plan, getErr := planQ.GetByContractID(ctx, contractID)
		if getErr != nil {
			if cerr.IsCode(getErr, cerr.CodeResourceNotFound) {
				return settlementPlanNotFoundError(getErr)
			}

			return fmt.Errorf("%s: get plan: %w", op, getErr)
		}

		installmentQ := r.installment.Conn(conn)
		installments, listErr := installmentQ.ListByPlanID(ctx, plan.ID)
		if listErr != nil {
			return fmt.Errorf("%s: list installments: %w", op, listErr)
		}

		if installments == nil {
			installments = []model.MerchantSettlementInstallment{}
		}

		view = SettlementPlanView{Plan: plan, Installments: installments}

		return nil
	})
	if err != nil {
		return SettlementPlanView{}, err
	}

	return view, nil
}

// ensureContractVisible verifies that the contract exists and, when
// externalMerchantID is non-nil, belongs to that merchant. Every failure mode
// that would reveal another merchant's contract collapses to CONTRACT_NOT_FOUND.
func (r *Reader) ensureContractVisible(
	ctx context.Context,
	conn repo.Conn,
	externalMerchantID *model.ExternalMerchantID,
	contractID model.ContractID,
) error {
	const op = "merchantsettlementuc.Reader.ensureContractVisible"

	contractQ := r.contract.Conn(conn)
	contract, err := contractQ.GetByID(ctx, contractID)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return contractNotFoundError(err)
		}

		return fmt.Errorf("%s: get contract: %w", op, err)
	}

	if externalMerchantID == nil {
		return nil
	}

	merchantProfileQ := r.merchantProfile.Conn(conn)
	profile, err := merchantProfileQ.GetByMerchantID(ctx, *externalMerchantID)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return contractNotFoundError(err)
		}

		return fmt.Errorf("%s: get merchant profile: %w", op, err)
	}

	if contract.MerchantProfileID != profile.ID {
		return contractNotFoundError(nil)
	}

	return nil
}

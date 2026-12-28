package customeraccountuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GetContractInstallments returns the authenticated customer's contract summary and installment list.
//
// Contracts that do not exist or belong to another customer both return
// not-found (missing customer is mapped to ContractNotFound).
//
// NextPayable identifies the earliest unpaid schedule installment by
// installment_order. Later installments are not payable until earlier ones are paid.
func (uc *UseCase) GetContractInstallments(
	ctx context.Context,
	input GetContractInstallmentsInput,
) (GetContractInstallmentsOutput, error) {
	const op = "customeraccountuc.UseCase.GetContractInstallments"

	if input.ContractID.IsZero() {
		return GetContractInstallmentsOutput{}, contractIDRequiredError()
	}

	if input.ExternalSubjectID.IsZero() {
		return GetContractInstallmentsOutput{}, externalSubjectIDRequiredError()
	}

	var output GetContractInstallmentsOutput

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			profileQ := uc.customerProfile.Conn(conn)
			contractQ := uc.contract.Conn(conn)
			installmentQ := uc.installment.Conn(conn)
			installmentChargeQ := uc.installmentCharge.Conn(conn)

			profile, err := profileQ.GetByExternalSubjectID(ctx, input.ExternalSubjectID)
			if err != nil {
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return contractNotFoundError(err)
				}

				return err
			}

			contract, err := contractQ.GetByIDAndCustomerID(
				ctx,
				input.ContractID,
				profile.ID,
			)
			if err != nil {
				return err
			}

			installments, err := installmentQ.ListByContractID(ctx, contract.ID)
			if err != nil {
				return err
			}

			if contract.InstallmentCount > 0 && len(installments) == 0 {
				return cerr.InternalError(fmt.Errorf(
					"%s: contract %s expects %d installments but none were found", op, contract.ID,
					contract.InstallmentCount,
				))
			}

			views := make([]InstallmentView, 0, len(installments))
			for _, installment := range installments {
				views = append(views, InstallmentView{
					ID:               installment.ID,
					InstallmentOrder: installment.InstallmentOrder,
					TotalAmountMinor: installment.TotalAmountMinor,
					Currency:         installment.Currency,
					DueAt:            installment.DueAt,
					Status:           installment.Status,
					PaidAt:           installment.PaidAt,
				})
			}

			var nextPayable *NextPayableInstallmentView
			if contract.Status.IsActive() {
				var nextErr error
				nextPayable, nextErr = buildNextPayable(ctx, installmentChargeQ, installments)
				if nextErr != nil {
					return nextErr
				}
			}

			output = GetContractInstallmentsOutput{
				ContractID:           contract.ID,
				RequestedAmountMinor: contract.RequestedAmountMinor,
				Currency:             contract.Currency,
				CreditKind:           model.EffectiveCreditKind(contract.CreditKind),
				FinancingPlan:        contractFinancingPlan(contract),
				InstallmentCount:     contract.InstallmentCount,
				Status:               contract.Status,
				CreatedAt:            contract.CreatedAt,
				NextPayable:          nextPayable,
				Installments:         views,
			}

			return nil
		},
	)
	if err != nil {
		return GetContractInstallmentsOutput{}, err
	}

	return output, nil
}

func buildNextPayable(
	ctx context.Context,
	installmentChargeQ repo.InstallmentChargeConnQueryer,
	installments []model.Installment,
) (*NextPayableInstallmentView, error) {
	next, ok := model.NextPayableInSequence(installments)
	if !ok {
		return nil, nil
	}

	charges, err := installmentChargeQ.ListByInstallmentIDs(ctx, []model.InstallmentID{next.ID})
	if err != nil {
		return nil, err
	}

	payableAmount, payableOK, payableErr := model.CustomerPayableAmount(next, charges)
	if payableErr != nil {
		return nil, payableErr
	}

	if !payableOK {
		payableAmount = 0
	}

	return &NextPayableInstallmentView{
		ID:                 next.ID,
		InstallmentOrder:   next.InstallmentOrder,
		PayableAmountMinor: payableAmount,
		Currency:           next.Currency,
		DueAt:              next.DueAt,
		Status:             next.Status,
	}, nil
}

// GetContractInstallmentsInput identifies the authenticated external customer and target contract.
//
// ExternalSubjectID is the Identity Service subject ID (x-auth-subject-id /
// customer_profiles.external_subject_id), not customer_profiles.id and not
// ExternalCustomerID.
type GetContractInstallmentsInput struct {
	// ExternalSubjectID is the Identity Service subject mapped to customer_profiles.external_subject_id.
	ExternalSubjectID model.ExternalSubjectID
	// ContractID identifies the contract.
	ContractID model.ContractID
}

// GetContractInstallmentsOutput carries the contract order summary and installment schedule.
type GetContractInstallmentsOutput struct {
	// ContractID identifies the contract.
	ContractID model.ContractID
	// RequestedAmountMinor is the requested amount in minor currency units.
	RequestedAmountMinor uint64
	// Currency is the ISO currency for monetary amounts.
	Currency model.Currency
	// CreditKind identifies the independent credit account that financed the contract.
	CreditKind model.CreditKind
	// FinancingPlan is the immutable plan sold on this contract.
	FinancingPlan model.FinancingPlanPresentation

	// InstallmentCount is the number of installments in the schedule.
	InstallmentCount int
	// Status is the current lifecycle status.
	Status model.ContractStatus
	// CreatedAt is when the record was created.
	CreatedAt time.Time
	// NextPayable describes the next payable installment when one exists.
	NextPayable *NextPayableInstallmentView
	// Installments lists the installment views or records.
	Installments []InstallmentView
}

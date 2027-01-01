package businesspartnerobligationuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListInput selects the obligations of one business partner.
type ListInput struct {
	// BusinessPartnerID is the partner whose obligations are listed.
	BusinessPartnerID model.BusinessPartnerID

	// Access tells how the caller is bound to the partner.
	Access Access

	// ActorSubjectID is the authenticated caller. It is required for
	// PartnerOperatorAccess.
	ActorSubjectID model.SubjectID

	// Page is the keyset window over contracts, newest first.
	Page pagination.KeysetRequest
}

// Obligation is one contract the partner stood behind and its unpaid
// installments.
type Obligation struct {
	// Link is the historical partner ↔ contract link.
	Link model.BusinessPartnerContractLink

	// Installments are the unpaid installments ordered by installment order.
	// A completed contract has none.
	Installments []ObligationInstallment
}

// ObligationInstallment is one unpaid installment and what paying it costs.
type ObligationInstallment struct {
	// Installment is the installment row.
	Installment model.Installment

	// PayableAmountMinor is the cash amount a payment collects now,
	// including customer-payable charges. It is zero when Payable is false.
	PayableAmountMinor uint64

	// Payable reports whether the installment has positive cash economics.
	// An installment that needs a financial adjustment first is not payable.
	Payable bool
}

// List returns the obligations of the contracts the partner historically
// stood behind, newest contract first. Membership termination and guarantee
// expiry never hide an obligation. An empty result is a successful empty
// list.
func (uc *UseCase) List(ctx context.Context, input ListInput) ([]Obligation, error) {
	const op = "businesspartnerobligationuc.UseCase.List"

	if err := validateCaller(input.BusinessPartnerID, input.Access, input.ActorSubjectID); err != nil {
		return nil, err
	}

	now := uc.clock.Now().UTC()
	obligations := []Obligation{}

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		if err := uc.authorize(
			ctx,
			conn,
			input.BusinessPartnerID,
			input.Access,
			input.ActorSubjectID,
			now,
		); err != nil {
			return err
		}

		obligationQ := uc.obligations.Conn(conn)
		installmentQ := uc.installments.Conn(conn)
		installmentChargeQ := uc.installmentCharge.Conn(conn)

		links, err := obligationQ.ListContractLinks(ctx, input.BusinessPartnerID, input.Page)
		if err != nil {
			return fmt.Errorf("%s: list contract links: %w", op, err)
		}

		if len(links) == 0 {
			return nil
		}

		contractIDs := make([]model.ContractID, 0, len(links))
		for _, link := range links {
			contractIDs = append(contractIDs, link.ContractID)
		}

		installments, err := installmentQ.ListUnpaidByContractIDs(ctx, contractIDs)
		if err != nil {
			return fmt.Errorf("%s: list unpaid installments: %w", op, err)
		}

		installmentIDs := make([]model.InstallmentID, 0, len(installments))
		for _, installment := range installments {
			installmentIDs = append(installmentIDs, installment.ID)
		}

		charges, err := installmentChargeQ.ListByInstallmentIDs(ctx, installmentIDs)
		if err != nil {
			return fmt.Errorf("%s: list installment charges: %w", op, err)
		}

		obligations = buildObligations(links, installments, charges)

		return nil
	})
	if err != nil {
		return nil, err
	}

	return obligations, nil
}

func buildObligations(
	links []model.BusinessPartnerContractLink,
	installments []model.Installment,
	charges []model.InstallmentCharge,
) []Obligation {
	chargesByInstallment := make(map[model.InstallmentID][]model.InstallmentCharge, len(installments))
	for _, charge := range charges {
		chargesByInstallment[charge.InstallmentID] = append(chargesByInstallment[charge.InstallmentID], charge)
	}

	installmentsByContract := make(map[model.ContractID][]ObligationInstallment, len(links))
	for _, installment := range installments {
		if installment.ContractID == nil {
			continue
		}

		item := ObligationInstallment{Installment: installment}

		cash := model.ClassifyCustomerCash(installment, chargesByInstallment[installment.ID])
		if cash.Kind == model.PositiveCashObligation {
			item.PayableAmountMinor = cash.AmountMinor
			item.Payable = true
		}

		contractID := *installment.ContractID
		installmentsByContract[contractID] = append(installmentsByContract[contractID], item)
	}

	obligations := make([]Obligation, 0, len(links))
	for _, link := range links {
		items := installmentsByContract[link.ContractID]
		if items == nil {
			items = []ObligationInstallment{}
		}

		obligations = append(obligations, Obligation{
			Link:         link,
			Installments: items,
		})
	}

	return obligations
}

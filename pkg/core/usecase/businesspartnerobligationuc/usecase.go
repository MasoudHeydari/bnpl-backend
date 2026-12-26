package businesspartnerobligationuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/installmentrepaymentuc"
)

// Repayment starts installment repayment payment attempts.
type Repayment interface {
	// CreatePaymentAttempt starts or replays one installment repayment.
	CreatePaymentAttempt(
		ctx context.Context,
		input installmentrepaymentuc.CreatePaymentAttemptInput,
	) (installmentrepaymentuc.CreatePaymentAttemptOutput, error)
}

// UseCase lists and pays business partner obligations.
type UseCase struct {
	pool              repo.Pool
	partners          repo.BusinessPartner
	obligations       repo.BusinessPartnerObligation
	installments      repo.Installment
	installmentCharge repo.InstallmentCharge
	authorities       repo.SigningAuthority
	repayment         Repayment
	clock             clock.Clock
}

// New constructs the business partner obligation use case.
func New(
	pool repo.Pool,
	partners repo.BusinessPartner,
	obligations repo.BusinessPartnerObligation,
	installments repo.Installment,
	installmentCharge repo.InstallmentCharge,
	authorities repo.SigningAuthority,
	repayment Repayment,
	clk clock.Clock,
) (*UseCase, error) {
	const op = "businesspartnerobligationuc.New"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if partners == nil {
		return nil, fmt.Errorf("%s: business partner repository is required", op)
	}

	if obligations == nil {
		return nil, fmt.Errorf("%s: business partner obligation repository is required", op)
	}

	if installments == nil {
		return nil, fmt.Errorf("%s: installment repository is required", op)
	}

	if installmentCharge == nil {
		return nil, fmt.Errorf("%s: installment charge repository is required", op)
	}

	if authorities == nil {
		return nil, fmt.Errorf("%s: signing authority repository is required", op)
	}

	if repayment == nil {
		return nil, fmt.Errorf("%s: installment repayment is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	return &UseCase{
		pool:              pool,
		partners:          partners,
		obligations:       obligations,
		installments:      installments,
		installmentCharge: installmentCharge,
		authorities:       authorities,
		repayment:         repayment,
		clock:             clk,
	}, nil
}

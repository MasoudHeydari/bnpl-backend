package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GetAgreement returns an agreement and its acceptances.
func (uc *UseCase) GetAgreement(ctx context.Context, id model.AgreementID) (Detail, error) {
	const op = "agreementuc.UseCase.GetAgreement"

	if id.IsZero() {
		return Detail{}, cerr.InvalidArgument(fmt.Errorf("%s: agreement id is required", op))
	}

	var out Detail

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		agreementQ := uc.agreements.Conn(conn)

		agreement, err := agreementQ.GetByID(ctx, id)
		if err != nil {
			return fmt.Errorf("%s: get agreement: %w", op, err)
		}

		acceptances, err := agreementQ.ListAcceptances(ctx, id)
		if err != nil {
			return fmt.Errorf("%s: list acceptances: %w", op, err)
		}

		if acceptances == nil {
			acceptances = []model.AgreementAcceptance{}
		}

		out = Detail{Agreement: agreement, Acceptances: acceptances}

		return nil
	})
	if err != nil {
		return Detail{}, err
	}

	return out, nil
}

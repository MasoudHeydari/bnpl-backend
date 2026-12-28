package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListAgreements returns agreements matching the filter. An empty result is a
// successful empty list.
func (uc *UseCase) ListAgreements(
	ctx context.Context,
	filter repo.AgreementListFilter,
) ([]model.Agreement, error) {
	const op = "agreementuc.UseCase.ListAgreements"

	var out []model.Agreement

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		agreementQ := uc.agreements.Conn(conn)

		var err error

		out, err = agreementQ.List(ctx, filter)
		if err != nil {
			return fmt.Errorf("%s: list agreements: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	if out == nil {
		out = []model.Agreement{}
	}

	return out, nil
}

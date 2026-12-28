package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListTemplates returns templates ordered by code. An empty result is a
// successful empty list.
func (uc *UseCase) ListTemplates(
	ctx context.Context,
	filter repo.AgreementTemplateListFilter,
) ([]model.AgreementTemplate, error) {
	const op = "agreementuc.UseCase.ListTemplates"

	var out []model.AgreementTemplate

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		agreementQ := uc.agreements.Conn(conn)

		var err error

		out, err = agreementQ.ListTemplates(ctx, filter)
		if err != nil {
			return fmt.Errorf("%s: list templates: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	if out == nil {
		out = []model.AgreementTemplate{}
	}

	return out, nil
}

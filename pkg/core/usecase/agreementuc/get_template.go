package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GetTemplate returns a template by id.
func (uc *UseCase) GetTemplate(
	ctx context.Context,
	id model.AgreementTemplateID,
) (model.AgreementTemplate, error) {
	const op = "agreementuc.UseCase.GetTemplate"

	if id.IsZero() {
		return model.AgreementTemplate{}, cerr.InvalidArgument(fmt.Errorf("%s: template id is required", op))
	}

	var out model.AgreementTemplate

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		agreementQ := uc.agreements.Conn(conn)

		var err error

		out, err = agreementQ.GetTemplateByID(ctx, id)
		if err != nil {
			return fmt.Errorf("%s: get template: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return model.AgreementTemplate{}, err
	}

	return out, nil
}

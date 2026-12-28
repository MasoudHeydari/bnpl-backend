package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListTemplateVersions returns every version of a template. An empty result is
// a successful empty list.
func (uc *UseCase) ListTemplateVersions(
	ctx context.Context,
	id model.AgreementTemplateID,
) ([]model.AgreementTemplateVersion, error) {
	const op = "agreementuc.UseCase.ListTemplateVersions"

	if id.IsZero() {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: template id is required", op))
	}

	var out []model.AgreementTemplateVersion

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		agreementQ := uc.agreements.Conn(conn)

		var err error

		out, err = agreementQ.ListTemplateVersions(ctx, id)
		if err != nil {
			return fmt.Errorf("%s: list template versions: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	if out == nil {
		out = []model.AgreementTemplateVersion{}
	}

	return out, nil
}

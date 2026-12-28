package agreementuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// GetSigningAuthority returns one version to an authorized platform reader.
func (uc *UseCase) GetSigningAuthority(ctx context.Context, id model.SigningAuthorityID) (model.SigningAuthority, error) {
	if _, err := authorityAdmin(ctx, permission.SigningAuthoritiesReadAny); err != nil {
		return model.SigningAuthority{}, err
	}

	return uc.getSigningAuthority(ctx, id)
}

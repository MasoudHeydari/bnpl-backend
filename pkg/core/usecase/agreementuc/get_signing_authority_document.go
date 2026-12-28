package agreementuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// GetSigningAuthorityDocument reads a private, hash-verified supporting document.
func (uc *UseCase) GetSigningAuthorityDocument(ctx context.Context, id model.SigningAuthorityID) ([]byte, string, error) {
	a, err := uc.GetSigningAuthority(ctx, id)
	if err != nil {
		return nil, "", err
	}

	content, err := uc.readAuthorityEvidence(ctx, a)
	return content, a.EvidenceSHA256, err
}

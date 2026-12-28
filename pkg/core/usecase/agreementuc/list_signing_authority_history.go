package agreementuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListSigningAuthorityHistory returns current and historical records for an exact party.
func (uc *UseCase) ListSigningAuthorityHistory(ctx context.Context, party model.AgreementPartyType, id uuid.UUID) (items []model.SigningAuthority, err error) {
	if _, err := authorityAdmin(ctx, permission.SigningAuthoritiesReadAny); err != nil {
		return nil, err
	}

	if !party.IsValid() || id == uuid.Nil {
		return nil, cerr.InvalidArgument(fmt.Errorf("valid authority party is required"))
	}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var err error
		signingAuthoritiesQ3 := uc.signingAuthorities.Conn(conn)
		items, err = signingAuthoritiesQ3.ListByParty(ctx, party, id, "")
		return err
	})
	if items == nil && err == nil {
		items = []model.SigningAuthority{}
	}

	return items, err
}

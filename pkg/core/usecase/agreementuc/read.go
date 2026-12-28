package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Detail is an agreement together with its signer acceptances.
type Detail struct {
	// Agreement is the agreement.
	Agreement model.Agreement

	// Acceptances are the signer acceptances ordered by acceptance time.
	Acceptances []model.AgreementAcceptance
}

// authorizePartnerRead binds a business partner reader to an approved local
// authority associated with that partner. Platform operators instead require
// read-any. A path parameter or storage key alone confers no authorization.
func (uc *UseCase) authorizePartnerRead(ctx context.Context, id model.BusinessPartnerID) (bool, error) {
	auth, ok := permission.FromContext(ctx)
	if !ok || auth.SubjectID.IsZero() {
		return false, cerr.Unauthorized(fmt.Errorf("authenticated agreement reader required"))
	}

	if auth.HasAnyPermission(permission.AgreementsReadAny) {
		return true, nil
	}

	if id.IsZero() || !auth.HasAnyPermission(permission.AgreementsReadBusinessPartner) {
		return false, cerr.Forbidden(fmt.Errorf("business partner agreement permission required"))
	}

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		signingAuthoritiesQ := uc.signingAuthorities.Conn(conn)
		authority, err := signingAuthoritiesQ.FindApprovedForSigner(
			ctx,
			auth.SubjectID,
			model.BusinessPartnerAgreementPartyType,
			id.UUID(),
			uc.clock.Now().UTC(),
		)
		if err != nil {
			return err
		}

		if !authority.HasPartyBinding(auth.SubjectID, model.BusinessPartnerAgreementPartyType, id.UUID(), uc.clock.Now().UTC()) {
			return cerr.ResourceNotFound(fmt.Errorf("partner agreement not found"))
		}

		return nil
	})
	return false, err
}

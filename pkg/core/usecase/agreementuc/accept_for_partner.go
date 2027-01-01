package agreementuc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// AcceptForPartner accepts the exact agreement for a partner. The path's
// requested partner is not a trusted identity; local legal authority binds
// a new signature, and an existing receipt binds only that prior signer.
func (uc *UseCase) AcceptForPartner(ctx context.Context, partner model.BusinessPartnerID, in AcceptInput) (Output, error) {
	in.partyType, in.partyID = model.BusinessPartnerAgreementPartyType, partner.UUID()
	return uc.Accept(ctx, in)
}

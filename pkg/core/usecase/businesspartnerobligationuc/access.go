package businesspartnerobligationuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Access tells how the caller is bound to the business partner. The gateway
// permission is checked before the use case runs; Access adds the partner
// binding the permission alone cannot express.
type Access string

const (
	// PlatformAccess is a platform administrator. The administrative
	// permission is the only gate; no partner binding is required.
	PlatformAccess Access = "platform"

	// PartnerOperatorAccess is an operator acting for the partner. The
	// operator must hold an approved signing authority for the partner that
	// is valid now.
	PartnerOperatorAccess Access = "partner_operator"
)

// IsValid reports whether the access mode is known.
func (a Access) IsValid() bool {
	switch a {
	case PlatformAccess, PartnerOperatorAccess:
		return true

	default:
		return false
	}
}

// authorize checks the partner binding of the caller and that the partner
// exists. An operator without authority learns nothing about the partner, so
// the authority check runs before the existence check.
func (uc *UseCase) authorize(
	ctx context.Context,
	conn repo.Conn,
	partnerID model.BusinessPartnerID,
	access Access,
	actor model.SubjectID,
	now time.Time,
) error {
	const op = "businesspartnerobligationuc.UseCase.authorize"

	if access == PartnerOperatorAccess {
		if err := uc.authorizeOperator(ctx, conn, partnerID, actor, now); err != nil {
			return err
		}
	}

	partnerQ := uc.partners.Conn(conn)

	if _, err := partnerQ.GetByID(ctx, partnerID); err != nil {
		return fmt.Errorf("%s: get business partner: %w", op, err)
	}

	return nil
}

// authorizeOperator requires an approved, currently valid signing authority
// of the operator for the partner. It is the only BNPL-side binding between
// an Identity subject and a business partner, so a missing binding fails
// closed.
func (uc *UseCase) authorizeOperator(
	ctx context.Context,
	conn repo.Conn,
	partnerID model.BusinessPartnerID,
	actor model.SubjectID,
	now time.Time,
) error {
	const op = "businesspartnerobligationuc.UseCase.authorizeOperator"

	authorityQ := uc.authorities.Conn(conn)

	authority, err := authorityQ.FindApprovedForSigner(
		ctx,
		actor,
		model.BusinessPartnerAgreementPartyType,
		partnerID.UUID(),
		now,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return cerr.Forbidden(
				fmt.Errorf("%s: operator has no approved authority for the business partner", op),
			)
		}

		return fmt.Errorf("%s: find signing authority: %w", op, err)
	}

	if !authority.HasPartyBinding(actor, model.BusinessPartnerAgreementPartyType, partnerID.UUID(), now) {
		return cerr.Forbidden(
			fmt.Errorf("%s: operator authority is not valid for the business partner", op),
		)
	}

	return nil
}

func validateCaller(partnerID model.BusinessPartnerID, access Access, actor model.SubjectID) error {
	const op = "businesspartnerobligationuc.validateCaller"

	if partnerID.IsZero() {
		return cerr.InvalidArgument(fmt.Errorf("%s: business partner id is required", op))
	}

	if !access.IsValid() {
		return cerr.InternalError(fmt.Errorf("%s: unknown access %q", op, access))
	}

	if access == PartnerOperatorAccess && actor.IsZero() {
		return cerr.Unauthorized(fmt.Errorf("%s: operator subject is required", op))
	}

	return nil
}

package agreementuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ReviewAuthorityInput identifies the exact version and intended review action.
type ReviewAuthorityInput struct {
	CommandID   uuid.UUID
	AuthorityID model.SigningAuthorityID
	Action      SigningAuthorityAction
}

// ReviewSigningAuthority records a validated review action exactly once.
func (uc *UseCase) ReviewSigningAuthority(ctx context.Context, in ReviewAuthorityInput) (model.SigningAuthority, error) {
	actor, err := authorityAdmin(ctx, permission.SigningAuthoritiesReviewAny)
	if err != nil {
		return model.SigningAuthority{}, err
	}

	if in.CommandID == uuid.Nil || in.AuthorityID.IsZero() || !in.Action.valid() {
		return model.SigningAuthority{}, cerr.InvalidArgument(fmt.Errorf("command, authority and supported action are required"))
	}

	intent := struct {
		Actor authorityAdminIdentity
		Input ReviewAuthorityInput
	}{actor, in}
	const operation = "signing_authority.review.v1"
	if prior, found, err := commandreceipt.Read[model.SigningAuthority](
		ctx,
		uc.pool,
		uc.commandReceipts,
		in.CommandID,
		operation,
		intent,
	); err != nil || found {
		return prior, err
	}

	// Object storage access is outside the mutation transaction. The exact
	// immutable version is reloaded and checked after acquiring its row lock.
	authority, err := uc.getSigningAuthority(ctx, in.AuthorityID)
	if err != nil {
		return model.SigningAuthority{}, err
	}

	if in.Action == ValidateSigningAuthority || in.Action == ApproveSigningAuthority {
		if _, err := uc.readAuthorityEvidence(ctx, authority); err != nil {
			return model.SigningAuthority{}, err
		}
	}

	out, _, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		in.CommandID,
		operation,
		intent,
		func(ctx context.Context, tx repo.Tx) (model.SigningAuthority, error) {
			return uc.reviewAuthorityLocked(
				ctx,
				tx,
				actor.Subject,
				authority,
				in.Action,
			)
		},
	)
	return out, err
}

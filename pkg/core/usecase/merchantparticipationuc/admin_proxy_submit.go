package merchantparticipationuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// AdminProxySubmitInput is an administrator submission on behalf of a merchant.
//
// It is a separate flow from SubmitInput: the request records actor_kind=admin
// and the real admin subject as the submitter. The target merchant is named
// explicitly because the admin's own subject is not a merchant identity.
type AdminProxySubmitInput struct {
	// Auth is the trusted gateway authentication context of the administrator.
	Auth permission.AuthContext

	// ExternalMerchantID is the merchant the admin submits for.
	ExternalMerchantID model.ExternalMerchantID

	// CommandID makes the submission idempotent.
	CommandID uuid.UUID

	// IdempotencyKey is an optional caller-supplied key. Empty derives the key
	// from CommandID.
	IdempotencyKey string

	// Payload is the requested commercial scope.
	Payload model.MerchantParticipationRequestPayload
}

// AdminProxySubmit records a participation request submitted by an
// administrator on behalf of a merchant.
//
// It is a separate flow from Submit: the request records actor_kind=admin and
// the real admin subject as submitter, and the target merchant is the explicit
// input rather than the admin's own subject.
func (uc *UseCase) AdminProxySubmit(ctx context.Context, input AdminProxySubmitInput) (SubmitOutput, error) {
	const op = "merchantparticipationuc.UseCase.AdminProxySubmit"

	adminID, err := reviewerFromAuth(op, input.Auth)
	if err != nil {
		return SubmitOutput{}, err
	}

	if !input.Auth.HasAnyPermission(permission.MerchantParticipationsSubmitAny) {
		return SubmitOutput{}, cerr.Forbidden(fmt.Errorf("%s: administrator proxy permission is required", op))
	}

	if input.ExternalMerchantID.IsZero() {
		return SubmitOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: external merchant id is required", op))
	}

	return uc.submit(ctx, submission{
		merchantID:     input.ExternalMerchantID,
		submittedBy:    adminID,
		tenant:         input.Auth.TenantID,
		contextID:      input.Auth.ContextID,
		actorKind:      model.MerchantParticipationActorAdmin,
		commandID:      input.CommandID,
		idempotencyKey: input.IdempotencyKey,
		payload:        input.Payload,
	})
}

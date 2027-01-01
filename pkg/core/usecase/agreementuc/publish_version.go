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

// PublishVersionInput identifies the draft version to publish.
type PublishVersionInput struct {
	// CommandID is retained across retries of this command.
	CommandID uuid.UUID

	// Scope contains the authenticated tenant and context, not body data.
	Scope permission.AuthContext

	// TemplateID identifies the owning template.
	TemplateID model.AgreementTemplateID

	// Version is the draft version number.
	Version int

	// Actor is the authenticated administrator publishing the version.
	Actor model.SubjectID
}

// PublishVersion makes a draft version immutable. Publishing an already
// published version, or a version of a retired template, is a conflict.
// Publication does not change which version new agreements use;
// ActivateTemplate does.
func (uc *UseCase) PublishVersion(
	ctx context.Context,
	input PublishVersionInput,
) (model.AgreementTemplateVersion, error) {
	const op = "agreementuc.UseCase.PublishVersion"

	if input.TemplateID.IsZero() || input.Version <= 0 {
		return model.AgreementTemplateVersion{}, cerr.InvalidArgument(
			fmt.Errorf("%s: template id and a positive version are required", op),
		)
	}

	if input.Actor.IsZero() {
		return model.AgreementTemplateVersion{}, cerr.InvalidArgument(fmt.Errorf("%s: actor is required", op))
	}

	// Credentials are not request data and permissions must not affect the
	// fingerprint. The gateway authorizes every attempt independently.
	input.Scope = permission.AuthContext{TenantID: input.Scope.TenantID, ContextID: input.Scope.ContextID}

	published, _, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		input.CommandID,
		"agreement_template.publishversion.v1",
		input,
		func(ctx context.Context, tx repo.Tx) (model.AgreementTemplateVersion, error) {
			agreementQ := uc.agreements.Tx(tx)

			templateRow, err := agreementQ.LockTemplateByID(ctx, input.TemplateID)
			if err != nil {
				return model.AgreementTemplateVersion{}, fmt.Errorf("%s: lock template: %w", op, err)
			}

			if templateRow.Status == model.RetiredAgreementTemplateStatus {
				return model.AgreementTemplateVersion{}, cerr.Conflict(fmt.Errorf("%s: template is retired", op))
			}

			version, err := agreementQ.LockTemplateVersion(ctx, templateRow.ID, input.Version)
			if err != nil {
				return model.AgreementTemplateVersion{}, fmt.Errorf("%s: lock version: %w", op, err)
			}

			next, err := version.Publish(input.Actor, uc.clock.Now())
			if err != nil {
				return model.AgreementTemplateVersion{}, mapDomainError(fmt.Errorf("%s: %w", op, err))
			}

			published, err := agreementQ.MarkTemplateVersionPublished(ctx, version.ID, *next.PublishedAt, *next.PublishedBy)
			if err != nil {
				return model.AgreementTemplateVersion{}, fmt.Errorf("%s: mark version published: %w", op, err)
			}

			return published, nil
		},
	)
	if err != nil {
		return model.AgreementTemplateVersion{}, err
	}

	return published, nil
}

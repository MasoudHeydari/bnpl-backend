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

// ActivateTemplateInput identifies the published version a template should use.
type ActivateTemplateInput struct {
	// Actor is the authenticated administrator.
	Actor model.SubjectID

	// CommandID is retained across retries of this command.
	CommandID uuid.UUID

	// Scope contains the authenticated tenant and context, not body data.
	Scope permission.AuthContext

	// TemplateID identifies the template.
	TemplateID model.AgreementTemplateID

	// Version is the published version number to make current.
	Version int
}

// ActivateTemplate makes a published version the template's current version
// and marks the template active. It can be repeated to move an active
// template to a newer published version. Retired templates and unpublished
// versions are conflicts. Existing agreements are never affected.
func (uc *UseCase) ActivateTemplate(
	ctx context.Context,
	input ActivateTemplateInput,
) (model.AgreementTemplate, error) {
	const op = "agreementuc.UseCase.ActivateTemplate"

	if input.TemplateID.IsZero() || input.Version <= 0 {
		return model.AgreementTemplate{}, cerr.InvalidArgument(
			fmt.Errorf("%s: template id and a positive version are required", op),
		)
	}

	if input.Actor.IsZero() {
		return model.AgreementTemplate{}, cerr.InvalidArgument(fmt.Errorf("%s: actor is required", op))
	}

	// Credentials are not request data and permissions must not affect the
	// fingerprint. The gateway authorizes every attempt independently.
	input.Scope = permission.AuthContext{TenantID: input.Scope.TenantID, ContextID: input.Scope.ContextID}

	activated, _, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		input.CommandID,
		"agreement_template.activatetemplate.v1",
		input,
		func(ctx context.Context, tx repo.Tx) (model.AgreementTemplate, error) {
			agreementQ := uc.agreements.Tx(tx)

			templateRow, err := agreementQ.LockTemplateByID(ctx, input.TemplateID)
			if err != nil {
				return model.AgreementTemplate{}, fmt.Errorf("%s: lock template: %w", op, err)
			}

			if templateRow.Status == model.RetiredAgreementTemplateStatus {
				return model.AgreementTemplate{}, cerr.Conflict(fmt.Errorf("%s: template is retired", op))
			}

			version, err := agreementQ.GetTemplateVersion(ctx, templateRow.ID, input.Version)
			if err != nil {
				return model.AgreementTemplate{}, fmt.Errorf("%s: get version: %w", op, err)
			}

			if !version.IsPublished() {
				return model.AgreementTemplate{}, cerr.Conflict(fmt.Errorf("%s: version %d is not published", op, input.Version))
			}

			if templateRow.Status == model.ActiveAgreementTemplateStatus &&
				templateRow.CurrentVersion == input.Version {
				return templateRow, nil
			}

			activated, err := agreementQ.UpdateTemplateLifecycle(
				ctx,
				templateRow.ID,
				templateRow.Name,
				model.ActiveAgreementTemplateStatus,
				input.Version,
				uc.clock.Now(),
			)
			if err != nil {
				return model.AgreementTemplate{}, fmt.Errorf("%s: update template lifecycle: %w", op, err)
			}

			return activated, nil
		},
	)
	if err != nil {
		return model.AgreementTemplate{}, err
	}

	return activated, nil
}

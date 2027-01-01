package agreementuc

import (
	"context"
	"fmt"
	"html/template"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CreateVersionInput describes a new draft template version.
type CreateVersionInput struct {
	// CommandID is retained across retries of this command.
	CommandID uuid.UUID

	// Scope contains the authenticated tenant and context, not body data.
	Scope permission.AuthContext

	// TemplateID identifies the owning template.
	TemplateID model.AgreementTemplateID

	// HTMLBody is the html/template source rendered with the agreement data.
	HTMLBody string

	// Actor is the authenticated administrator creating the version.
	Actor model.SubjectID
}

// CreateVersion stores the next draft version of a template. The body must
// parse as an html/template; a retired template is a conflict.
func (uc *UseCase) CreateVersion(
	ctx context.Context,
	input CreateVersionInput,
) (model.AgreementTemplateVersion, error) {
	const op = "agreementuc.UseCase.CreateVersion"

	if input.TemplateID.IsZero() {
		return model.AgreementTemplateVersion{}, cerr.InvalidArgument(
			fmt.Errorf("%s: template id is required", op),
		)
	}

	if input.Actor.IsZero() {
		return model.AgreementTemplateVersion{}, cerr.InvalidArgument(fmt.Errorf("%s: actor is required", op))
	}

	if len(input.HTMLBody) > MaxTemplateHTMLBytes || !utf8.ValidString(input.HTMLBody) {
		return model.AgreementTemplateVersion{}, cerr.InvalidArgument(
			fmt.Errorf("%s: html body must be valid UTF-8 of at most %d bytes", op, MaxTemplateHTMLBytes),
		)
	}

	if strings.TrimSpace(input.HTMLBody) == "" {
		return model.AgreementTemplateVersion{}, cerr.InvalidArgument(
			fmt.Errorf("%s: html body is required", op),
		)
	}

	_, err := template.New("agreement").Option("missingkey=error").Parse(input.HTMLBody)
	if err != nil {
		return model.AgreementTemplateVersion{}, cerr.InvalidArgument(
			fmt.Errorf("%s: html body does not parse as a template: %w", op, err),
		)
	}

	// Credentials are not request data and permissions must not affect the
	// fingerprint. The gateway authorizes every attempt independently.
	input.Scope = permission.AuthContext{TenantID: input.Scope.TenantID, ContextID: input.Scope.ContextID}

	created, _, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		input.CommandID,
		"agreement_template.createversion.v1",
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

			created, err := agreementQ.CreateTemplateVersion(ctx, repo.CreateAgreementTemplateVersionParams{
				TemplateID: templateRow.ID,
				HTMLBody:   input.HTMLBody,
				CreatedBy:  input.Actor,
				CreatedAt:  uc.clock.Now(),
			})
			if err != nil {
				return model.AgreementTemplateVersion{}, fmt.Errorf("%s: create version: %w", op, err)
			}

			return created, nil
		},
	)
	if err != nil {
		return model.AgreementTemplateVersion{}, err
	}

	return created, nil
}

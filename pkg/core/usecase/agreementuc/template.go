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

// MaxTemplateHTMLBytes bounds one template version body.
const MaxTemplateHTMLBytes = 512 << 10

// CreateTemplateInput describes a new Agreement Template.
type CreateTemplateInput struct {
	// CommandID is retained across retries of this command.
	CommandID uuid.UUID

	// Scope contains the authenticated tenant and context, not body data.
	Scope permission.AuthContext

	// Code is the unique stable machine code.
	Code string

	// AgreementType is the legal purpose of agreements built from the template.
	AgreementType model.AgreementType

	// Name is the human-readable template name.
	Name string

	// Actor is the authenticated administrator creating the template.
	Actor model.SubjectID
}

// CreateTemplate stores a new draft template. It has no version and cannot be
// used for agreements until a version is published and the template is
// activated. A duplicate code is reported as a conflict.
func (uc *UseCase) CreateTemplate(
	ctx context.Context,
	input CreateTemplateInput,
) (model.AgreementTemplate, error) {
	const op = "agreementuc.UseCase.CreateTemplate"

	if input.AgreementType.IsMerchantOnboardingV1() {
		return model.AgreementTemplate{}, cerr.InvalidArgument(fmt.Errorf("%s: %w", op, model.ErrInvalidAgreementType))
	}

	now := uc.clock.Now()

	candidate := model.AgreementTemplate{
		Code:          strings.TrimSpace(input.Code),
		AgreementType: input.AgreementType,
		Name:          strings.TrimSpace(input.Name),
		Status:        model.DraftAgreementTemplateStatus,
		CreatedBy:     input.Actor,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	err := candidate.Validate()
	if err != nil {
		return model.AgreementTemplate{}, mapDomainError(fmt.Errorf("%s: %w", op, err))
	}

	input.Code, input.Name = candidate.Code, candidate.Name

	// Credentials are not request data and permissions must not affect the
	// fingerprint. The gateway authorizes every attempt independently.
	input.Scope = permission.AuthContext{TenantID: input.Scope.TenantID, ContextID: input.Scope.ContextID}

	created, _, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		input.CommandID,
		"agreement_template.createtemplate.v1",
		input,
		func(ctx context.Context, tx repo.Tx) (model.AgreementTemplate, error) {
			agreementQ := uc.agreements.Tx(tx)

			created, err := agreementQ.CreateTemplate(ctx, repo.CreateAgreementTemplateParams{
				Code:          candidate.Code,
				AgreementType: candidate.AgreementType,
				Name:          candidate.Name,
				Status:        candidate.Status,
				CreatedBy:     candidate.CreatedBy,
				CreatedAt:     now,
			})
			if err != nil {
				return model.AgreementTemplate{}, fmt.Errorf("%s: create template: %w", op, err)
			}

			return created, nil
		},
	)
	if err != nil {
		return model.AgreementTemplate{}, err
	}

	return created, nil
}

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

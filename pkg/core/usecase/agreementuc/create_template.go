package agreementuc

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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

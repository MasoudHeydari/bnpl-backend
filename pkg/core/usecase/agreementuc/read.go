package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GetTemplate returns a template by id.
func (uc *UseCase) GetTemplate(
	ctx context.Context,
	id model.AgreementTemplateID,
) (model.AgreementTemplate, error) {
	const op = "agreementuc.UseCase.GetTemplate"

	if id.IsZero() {
		return model.AgreementTemplate{}, cerr.InvalidArgument(fmt.Errorf("%s: template id is required", op))
	}

	var out model.AgreementTemplate

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		agreementQ := uc.agreements.Conn(conn)

		var err error

		out, err = agreementQ.GetTemplateByID(ctx, id)
		if err != nil {
			return fmt.Errorf("%s: get template: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return model.AgreementTemplate{}, err
	}

	return out, nil
}

// ListTemplates returns templates ordered by code. An empty result is a
// successful empty list.
func (uc *UseCase) ListTemplates(
	ctx context.Context,
	filter repo.AgreementTemplateListFilter,
) ([]model.AgreementTemplate, error) {
	const op = "agreementuc.UseCase.ListTemplates"

	var out []model.AgreementTemplate

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		agreementQ := uc.agreements.Conn(conn)

		var err error

		out, err = agreementQ.ListTemplates(ctx, filter)
		if err != nil {
			return fmt.Errorf("%s: list templates: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	if out == nil {
		out = []model.AgreementTemplate{}
	}

	return out, nil
}

// ListTemplateVersions returns every version of a template. An empty result is
// a successful empty list.
func (uc *UseCase) ListTemplateVersions(
	ctx context.Context,
	id model.AgreementTemplateID,
) ([]model.AgreementTemplateVersion, error) {
	const op = "agreementuc.UseCase.ListTemplateVersions"

	if id.IsZero() {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: template id is required", op))
	}

	var out []model.AgreementTemplateVersion

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		agreementQ := uc.agreements.Conn(conn)

		var err error

		out, err = agreementQ.ListTemplateVersions(ctx, id)
		if err != nil {
			return fmt.Errorf("%s: list template versions: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	if out == nil {
		out = []model.AgreementTemplateVersion{}
	}

	return out, nil
}

// Detail is an agreement together with its signer acceptances.
type Detail struct {
	// Agreement is the agreement.
	Agreement model.Agreement

	// Acceptances are the signer acceptances ordered by acceptance time.
	Acceptances []model.AgreementAcceptance
}

// GetAgreement returns an agreement and its acceptances.
func (uc *UseCase) GetAgreement(ctx context.Context, id model.AgreementID) (Detail, error) {
	const op = "agreementuc.UseCase.GetAgreement"

	if id.IsZero() {
		return Detail{}, cerr.InvalidArgument(fmt.Errorf("%s: agreement id is required", op))
	}

	var out Detail

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		agreementQ := uc.agreements.Conn(conn)

		agreement, err := agreementQ.GetByID(ctx, id)
		if err != nil {
			return fmt.Errorf("%s: get agreement: %w", op, err)
		}

		acceptances, err := agreementQ.ListAcceptances(ctx, id)
		if err != nil {
			return fmt.Errorf("%s: list acceptances: %w", op, err)
		}

		if acceptances == nil {
			acceptances = []model.AgreementAcceptance{}
		}

		out = Detail{Agreement: agreement, Acceptances: acceptances}

		return nil
	})
	if err != nil {
		return Detail{}, err
	}

	return out, nil
}

// ListAgreements returns agreements matching the filter. An empty result is a
// successful empty list.
func (uc *UseCase) ListAgreements(
	ctx context.Context,
	filter repo.AgreementListFilter,
) ([]model.Agreement, error) {
	const op = "agreementuc.UseCase.ListAgreements"

	var out []model.Agreement

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		agreementQ := uc.agreements.Conn(conn)

		var err error

		out, err = agreementQ.List(ctx, filter)
		if err != nil {
			return fmt.Errorf("%s: list agreements: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	if out == nil {
		out = []model.Agreement{}
	}

	return out, nil
}

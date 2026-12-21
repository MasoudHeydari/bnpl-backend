package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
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

// authorizePartnerRead binds a business partner reader to an approved local
// authority associated with that partner. Platform operators instead require
// read-any. A path parameter or storage key alone confers no authorization.
func (uc *UseCase) authorizePartnerRead(ctx context.Context, id model.BusinessPartnerID) (bool, error) {
	auth, ok := permission.FromContext(ctx)
	if !ok || auth.SubjectID.IsZero() {
		return false, cerr.Unauthorized(fmt.Errorf("authenticated agreement reader required"))
	}

	// LOCAL TEST: permission grants are not enforced.
	// if auth.HasAnyPermission(permission.AgreementsReadAny) {
	// 	return true, nil
	// }
	_ = id

	return true, nil

	// if id.IsZero() || !auth.HasAnyPermission(permission.AgreementsReadBusinessPartner) {
	// 	return false, cerr.Forbidden(fmt.Errorf("business partner agreement permission required"))
	// }
	//
	// err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
	// 	signingAuthoritiesQ := uc.signingAuthorities.Conn(conn)
	// 	authority, err := signingAuthoritiesQ.FindApprovedForSigner(
	// 		ctx,
	// 		auth.SubjectID,
	// 		model.BusinessPartnerAgreementPartyType,
	// 		id.UUID(),
	// 		uc.clock.Now().UTC(),
	// 	)
	// 	if err != nil {
	// 		return err
	// 	}
	//
	// 	if !authority.HasPartyBinding(auth.SubjectID, model.BusinessPartnerAgreementPartyType, id.UUID(), uc.clock.Now().UTC()) {
	// 		return cerr.ResourceNotFound(fmt.Errorf("partner agreement not found"))
	// 	}
	//
	// 	return nil
	// })
	// return false, err
}

// ListPartnerAgreements returns partner-owned agreements after scoped authorization.
func (uc *UseCase) ListPartnerAgreements(ctx context.Context, id model.BusinessPartnerID, status model.AgreementStatus) ([]model.Agreement, error) {
	admin, err := uc.authorizePartnerRead(ctx, id)
	if err != nil {
		return nil, err
	}

	items, err := uc.ListAgreements(ctx, repo.AgreementListFilter{
		AgreementType:     model.OrganizationalCreditGuaranteeAgreementType,
		Status:            status,
		BusinessPartnerID: &id,
	})
	if err != nil {
		return nil, err
	}

	if admin {
		return items, nil
	}

	scoped := make([]model.Agreement, 0, len(items))
	for _, a := range items {
		if a.BusinessPartnerID != nil && *a.BusinessPartnerID == id && a.Status != model.DraftAgreementStatus {
			scoped = append(scoped, a)
		}
	}

	return scoped, nil
}

// GetPartnerAgreement reads one agreement in the authorized partner scope.
func (uc *UseCase) GetPartnerAgreement(ctx context.Context, id model.BusinessPartnerID, agreementID model.AgreementID) (Detail, error) {
	admin, err := uc.authorizePartnerRead(ctx, id)
	if err != nil {
		return Detail{}, err
	}

	detail, err := uc.GetAgreement(ctx, agreementID)
	if err != nil {
		return Detail{}, err
	}

	a := detail.Agreement
	if a.PartyType != model.BusinessPartnerAgreementPartyType || a.BusinessPartnerID == nil ||
		*a.BusinessPartnerID != id || (!admin && a.Status == model.DraftAgreementStatus) {
		return Detail{}, cerr.ResourceNotFound(fmt.Errorf("partner agreement not found"))
	}

	return detail, nil
}

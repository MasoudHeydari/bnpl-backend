package businesspartneruc

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CreateInput identifies the Identity organization to onboard as a business
// partner.
type CreateInput struct {
	// ExternalOrganizationID is the Identity Service organization id.
	ExternalOrganizationID model.ExternalOrganizationID
}

// CreateOutput carries the persisted business partner.
type CreateOutput struct {
	// BusinessPartner is the persisted (new or pre-existing) business partner.
	BusinessPartner model.BusinessPartner

	// Created is false when the organization was already a business partner.
	Created bool
}

// Create validates the Identity organization and persists a business partner.
//
// Identity validation runs outside the transaction. Any Identity failure, or an
// organization that is not ACTIVE, fails closed and persists nothing. Creating
// an organization that is already a business partner is idempotent and returns
// the existing row.
func (uc *UseCase) Create(ctx context.Context, input CreateInput) (CreateOutput, error) {
	const op = "businesspartneruc.UseCase.Create"

	if input.ExternalOrganizationID.IsZero() {
		return CreateOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: external organization id is required", op))
	}

	ref, err := uc.validateOrganization(ctx, op, input.ExternalOrganizationID)
	if err != nil {
		return CreateOutput{}, err
	}

	var output CreateOutput

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			partnerQ := uc.partners.Tx(tx)

			existing, err := partnerQ.LockByExternalOrganizationID(ctx, input.ExternalOrganizationID)
			if err == nil {
				output = CreateOutput{BusinessPartner: existing}

				return nil
			}

			if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return fmt.Errorf("%s: lock business partner: %w", op, err)
			}

			now := uc.clock.Now()

			partner, err := partnerQ.Create(
				ctx,
				input.ExternalOrganizationID,
				ref.DisplayName,
				model.ActiveBusinessPartnerStatus,
				now,
				now,
			)
			if err != nil {
				return fmt.Errorf("%s: create business partner: %w", op, err)
			}

			output = CreateOutput{BusinessPartner: partner, Created: true}

			return nil
		})
	})
	if err != nil {
		return CreateOutput{}, err
	}

	return output, nil
}

// validateOrganization reads the Identity organization reference and fails
// closed on every non-usable outcome.
func (uc *UseCase) validateOrganization(
	ctx context.Context,
	op string,
	externalOrganizationID model.ExternalOrganizationID,
) (identityorg.OrganizationRef, error) {
	ref, err := uc.identity.GetOrganization(ctx, externalOrganizationID)
	if err != nil {
		return identityorg.OrganizationRef{}, mapIdentityError(op, err)
	}

	if ref.ExternalID != externalOrganizationID {
		return identityorg.OrganizationRef{}, cerr.InternalError(
			fmt.Errorf("%s: identity organization identity mismatch: %w", op, identityorg.ErrBlocked),
		)
	}

	if strings.TrimSpace(ref.DisplayName) == "" {
		return identityorg.OrganizationRef{}, cerr.InternalError(
			fmt.Errorf("%s: identity organization display name is empty: %w", op, identityorg.ErrBlocked),
		)
	}

	if ref.Status != identityorg.StatusActive {
		return identityorg.OrganizationRef{}, cerr.Conflict(
			fmt.Errorf("%s: identity organization status %q is not ACTIVE", op, ref.Status),
		)
	}

	return ref, nil
}

// mapIdentityError classifies Identity failures. Everything unclassified is
// treated as an unavailable dependency, so no business partner is created.
func mapIdentityError(op string, err error) error {
	if _, ok := errors.AsType[*cerr.Error](err); ok {
		return err
	}

	switch {
	case errors.Is(err, identityorg.ErrNotFound):
		return cerr.ResourceNotFound(fmt.Errorf("%s: identity organization: %w", op, err))

	case errors.Is(err, identityorg.ErrBlocked):
		return cerr.InternalError(fmt.Errorf("%s: identity organization: %w", op, err))

	default:
		return cerr.ExternalServiceUnavailable(fmt.Errorf("%s: identity organization: %w", op, err))
	}
}

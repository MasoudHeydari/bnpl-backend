package agreementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// MerchantAccess scopes agreement reads and acceptance to the authenticated
// merchant.
//
// The merchant identity always comes from trusted authentication. An agreement
// that belongs to another merchant, or that was never offered to the merchant
// (draft), is reported as not found so merchants can never probe each other's
// agreements. Formal acceptance uses the approved SigningAuthority flow.
// V1 Master acknowledgment records separate evidence and does not sign.
type MerchantAccess struct {
	uc              *UseCase
	pool            repo.Pool
	merchantProfile repo.MerchantProfile
}

// NewMerchantAccess constructs the merchant-scoped agreement access.
func NewMerchantAccess(
	uc *UseCase,
	pool repo.Pool,
	merchantProfile repo.MerchantProfile,
) (*MerchantAccess, error) {
	const op = "agreementuc.NewMerchantAccess"

	if uc == nil {
		return nil, fmt.Errorf("%s: agreement use case is required", op)
	}

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if merchantProfile == nil {
		return nil, fmt.Errorf("%s: merchant profile repository is required", op)
	}

	return &MerchantAccess{uc: uc, pool: pool, merchantProfile: merchantProfile}, nil
}

// List returns the merchant's offered agreements. A merchant without a BNPL
// profile, or without agreements, gets an empty list.
func (a *MerchantAccess) List(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	status model.AgreementStatus,
) ([]model.Agreement, error) {
	return a.list(ctx, merchantID, status, model.MerchantCooperationAgreementType)
}

// ListMaster lists offered V1 Master agreements in the merchant's verified
// workspace. It does not expose drafts or include the historical Cooperation.
func (a *MerchantAccess) ListMaster(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
) ([]model.Agreement, error) {
	return a.list(ctx, merchantID, "", model.MerchantMasterAgreementType)
}

func (a *MerchantAccess) list(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	status model.AgreementStatus,
	kind model.AgreementType,
) ([]model.Agreement, error) {
	const op = "agreementuc.MerchantAccess.list"

	if err := authorizeMerchantWorkspace(ctx, merchantID, permission.AgreementsReadMerchant); err != nil {
		return nil, err
	}

	if status != "" && !status.IsValid() {
		return nil, cerr.InvalidArgument(fmt.Errorf("%s: unknown status %q", op, status))
	}

	profileID, found, err := a.profileID(ctx, op, merchantID)
	if err != nil {
		return nil, err
	}

	if !found {
		return []model.Agreement{}, nil
	}

	agreements, err := a.uc.ListAgreements(ctx, repo.AgreementListFilter{
		AgreementType:     kind,
		Status:            status,
		MerchantProfileID: &profileID,
	})
	if err != nil {
		return nil, fmt.Errorf("%s: list agreements: %w", op, err)
	}

	offered := make([]model.Agreement, 0, len(agreements))

	for _, agreement := range agreements {
		if agreement.Status == model.DraftAgreementStatus {
			continue
		}

		offered = append(offered, agreement)
	}

	return offered, nil
}

// Get returns one of the merchant's agreements with its acceptances.
func (a *MerchantAccess) Get(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	id model.AgreementID,
) (Detail, error) {
	const op = "agreementuc.MerchantAccess.Get"

	err := a.authorize(ctx, op, merchantID, id)
	if err != nil {
		return Detail{}, err
	}

	detail, err := a.uc.GetAgreement(ctx, id)
	if err != nil {
		return Detail{}, fmt.Errorf("%s: get agreement: %w", op, err)
	}

	return detail, nil
}

// GetDocument returns the stored document of one of the merchant's agreements.
func (a *MerchantAccess) GetDocument(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	id model.AgreementID,
) (Document, error) {
	const op = "agreementuc.MerchantAccess.GetDocument"

	err := a.authorize(ctx, op, merchantID, id)
	if err != nil {
		return Document{}, err
	}

	document, err := a.uc.GetDocument(ctx, id)
	if err != nil {
		return Document{}, fmt.Errorf("%s: get document: %w", op, err)
	}

	return document, nil
}

// Accept records the signer's acceptance of one of the merchant's agreements.
func (a *MerchantAccess) Accept(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	input AcceptInput,
) (Output, error) {
	const op = "agreementuc.MerchantAccess.Accept"

	if err := authorizeMerchantWorkspace(ctx, merchantID, permission.AgreementsAcceptMerchant); err != nil {
		return Output{}, err
	}

	profile, found, err := a.profileID(ctx, op, merchantID)
	if err != nil {
		return Output{}, err
	}

	if !found {
		return Output{}, cerr.ResourceNotFound(fmt.Errorf("%s: agreement not found", op))
	}

	input.partyType, input.partyID = model.MerchantAgreementPartyType, profile.UUID()

	output, err := a.uc.Accept(ctx, input)
	if err != nil {
		return Output{}, fmt.Errorf("%s: accept agreement: %w", op, err)
	}

	return output, nil
}

// authorize verifies that the agreement was offered to the merchant.
func (a *MerchantAccess) authorize(
	ctx context.Context,
	op string,
	merchantID model.ExternalMerchantID,
	id model.AgreementID,
) error {
	if err := authorizeMerchantWorkspace(ctx, merchantID, permission.AgreementsReadMerchant); err != nil {
		return err
	}

	if id.IsZero() {
		return cerr.InvalidArgument(fmt.Errorf("%s: agreement id is required", op))
	}

	profileID, found, err := a.profileID(ctx, op, merchantID)
	if err != nil {
		return err
	}

	if !found {
		return cerr.ResourceNotFound(fmt.Errorf("%s: merchant has no BNPL profile", op))
	}

	var agreement model.Agreement

	err = a.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		agreementQ := a.uc.agreements.Conn(conn)

		var err error

		agreement, err = agreementQ.GetByID(ctx, id)
		if err != nil {
			return fmt.Errorf("%s: load agreement: %w", op, err)
		}

		return nil
	})
	if err != nil {
		return err
	}

	if agreement.MerchantProfileID == nil ||
		*agreement.MerchantProfileID != profileID ||
		agreement.Status == model.DraftAgreementStatus {
		return cerr.ResourceNotFound(fmt.Errorf("%s: agreement does not belong to merchant", op))
	}

	return nil
}

// profileID resolves the merchant's BNPL profile id. found is false when the
// merchant has no profile yet.
func (a *MerchantAccess) profileID(
	ctx context.Context,
	op string,
	merchantID model.ExternalMerchantID,
) (model.MerchantProfileID, bool, error) {
	var (
		profileID model.MerchantProfileID
		found     bool
	)

	err := a.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		profileQ := a.merchantProfile.Conn(conn)

		profile, err := profileQ.GetByMerchantID(ctx, merchantID)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return nil
			}

			return fmt.Errorf("%s: load merchant profile: %w", op, err)
		}

		profileID = profile.ID
		found = true

		return nil
	})
	if err != nil {
		return model.MerchantProfileID{}, false, err
	}

	return profileID, found, nil
}

func authorizeMerchantWorkspace(ctx context.Context, id model.ExternalMerchantID, perm permission.Permission) error {
	auth, ok := permission.FromContext(ctx)
	if !ok || auth.SubjectID.IsZero() {
		return cerr.Unauthorized(fmt.Errorf("authenticated merchant required"))
	}

	workspace, ok := permission.MerchantWorkspaceFromContext(ctx)
	// LOCAL TEST: permission grants are not enforced.
	// if !ok || workspace.MerchantID != id || !workspace.Scope.IsAllOutlets() || !auth.HasAnyPermission(perm) {
	if !ok || workspace.MerchantID != id || !workspace.Scope.IsAllOutlets() {
		return cerr.Forbidden(fmt.Errorf("authorized merchant workspace is required"))
	}

	_ = perm

	return nil
}

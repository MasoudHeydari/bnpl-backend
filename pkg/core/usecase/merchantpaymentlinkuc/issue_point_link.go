package merchantpaymentlinkuc

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

type IssuePointLinkInput struct {
	Auth                       permission.AuthContext
	PointID                    model.MerchantAcceptancePointID
	ExpectedActivationRevision int64

	IdempotencyKey string
}

type IssuePointLinkOutput struct {
	Publication          model.PublishedMerchantPointPaymentLink
	PublicToken          string
	TokenReplayableUntil time.Time
	Replayed             bool
}

// PointLinkIssuanceSources verifies authorizations and Merchant facts for an
// informational link. Financial readiness is checked only before confirmation.
type PointLinkIssuanceSources struct {
	LockEvidence         func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope, model.PointActivationPlanSelection) (agreementuc.PointLinkPublicationEvidence, error)
	ObserveProviders     func(context.Context, model.MerchantPointPaymentLinkScope, model.MerchantAcceptancePoint) (merchantadmission.PointActivationObservation, error)
	RefreshLegal         func(context.Context, model.MerchantPointPaymentLinkScope, agreementuc.PointLinkPublicationEvidence) (agreementuc.PointActivationLegalObservation, error)
	RequireLegal         func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope, agreementuc.PointLinkPublicationEvidence, agreementuc.PointActivationLegalObservation) error
	LockEvidenceForPlans func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope, []model.PointActivationPlanSelection) ([]agreementuc.PointLinkPublicationPlanEvidence, error)
	RefreshLegalForPlans func(context.Context, model.MerchantPointPaymentLinkScope, []agreementuc.PointLinkPublicationEvidence) ([]agreementuc.PointActivationLegalPlanObservation, error)
	RequireLegalForPlans func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope, []agreementuc.PointActiveLegalPlanCheck) ([]error, error)
	CreateRoot           func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope, int64, model.MerchantPaymentLinkID, string, time.Time) (model.PublishedMerchantPointPaymentLink, error)
	CreateSuccessor      func(
		context.Context,
		repo.Tx,
		model.MerchantPointPaymentLinkScope,
		int64,
		model.PublishedMerchantPointPaymentLink,
		model.MerchantPaymentLinkID,
		string,
		time.Time,
	) (model.PublishedMerchantPointPaymentLink, error)
	ReadDeliveryToken func(context.Context, repo.Tx, model.MerchantPointPaymentLinkScope, int64, model.MerchantPaymentLinkID, time.Time) (string, error)
	ReadPublication   func(context.Context, repo.Tx, string, time.Time) (model.PublishedMerchantPointPaymentLink, error)
}

// IssuePointLink creates a new, explicit publication. Existing shadow links
// are never upgraded. Issuance is informational and does not authorize checkout confirmation.
func (uc *UseCase) IssuePointLink(
	ctx context.Context,
	sources PointLinkIssuanceSources,
	input IssuePointLinkInput,
) (IssuePointLinkOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.IssuePointLink"

	workspace, err := pointLinkIssuanceWorkspace(ctx, input)
	if err != nil {
		return IssuePointLinkOutput{}, err
	}

	if !sources.configured() {
		return IssuePointLinkOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: point checkout publication is not configured", op))
	}

	var scope model.MerchantPointPaymentLinkScope
	var local agreementuc.PointLinkPublicationEvidence
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			profilesQ := uc.merchantProfile.Tx(tx)
			profile, err := profilesQ.LockByMerchantID(ctx, workspace.MerchantID)
			if err != nil {
				return err
			}

			scope = model.MerchantPointPaymentLinkScope{
				MerchantProfileID: profile.ID, ExternalMerchantID: workspace.MerchantID, AcceptancePointID: input.PointID,
			}
			local, err = lockPointIssuanceEvidence(ctx, tx, sources, scope, input.ExpectedActivationRevision, model.PointActivationPlanSelection{})
			return err
		})
	})
	if err != nil {
		return IssuePointLinkOutput{}, fmt.Errorf("%s: inspect current readiness: %w", op, err)
	}

	observed, err := sources.ObserveProviders(ctx, scope, local.Local.Point)
	if err != nil {
		return IssuePointLinkOutput{}, fmt.Errorf("%s: refresh point provider facts: %w", op, err)
	}

	legal, err := sources.RefreshLegal(ctx, scope, local)
	if err != nil {
		return IssuePointLinkOutput{}, fmt.Errorf("%s: refresh point contracting party: %w", op, err)
	}

	version, _ := observed.MerchantRevision()
	if version <= 0 || version != legal.MerchantVersion() || observed.ContractingSubject().IsZero() ||
		observed.ContractingSubject() != legal.ContractingSubject() {
		return IssuePointLinkOutput{}, paymentLinkCreateNotAllowedError(fmt.Errorf("%s: merchant or contracting party changed between checks", op))
	}

	var result IssuePointLinkOutput
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			current, err := lockPointIssuanceEvidence(ctx, tx, sources, scope, input.ExpectedActivationRevision, model.PointActivationPlanSelection{})
			if err != nil {
				return err
			}

			if !reflect.DeepEqual(current.Activation, local.Activation) {
				return paymentLinkCreateNotAllowedError(fmt.Errorf("%s: activation evidence changed", op))
			}

			if err := sources.RequireLegal(ctx, tx, scope, current, legal); err != nil {
				return err
			}

			now := uc.clock.Now().UTC()
			if err := observed.ValidateCommercialPublicationFor(scope, current.Local.Point, current.Activation, now); err != nil {
				return err
			}

			result, err = uc.deliverPointLink(ctx, tx, sources, scope, input, now)
			return err
		})
	})
	if err != nil {
		return IssuePointLinkOutput{}, fmt.Errorf("%s: publish point link: %w", op, err)
	}

	return result, nil
}

func pointLinkIssuanceWorkspace(ctx context.Context, in IssuePointLinkInput) (permission.MerchantWorkspace, error) {
	const op = "merchantpaymentlinkuc.pointLinkIssuanceWorkspace"

	if in.Auth.SubjectID.IsZero() {
		return permission.MerchantWorkspace{}, cerr.Unauthorized(fmt.Errorf("%s: authenticated merchant actor is required", op))
	}

	workspace, ok := permission.MerchantWorkspaceFromContext(ctx)
	if !ok || !workspace.Scope.IsAllOutlets() || in.Auth.TenantID.IsZero() || in.Auth.ContextID.IsZero() ||
		!in.Auth.HasAnyPermission(permission.MerchantPaymentLinksManageMerchant) {
		return permission.MerchantWorkspace{}, cerr.Forbidden(fmt.Errorf("%s: authorized merchant-wide workspace is required", op))
	}

	if in.PointID.IsZero() || in.ExpectedActivationRevision <= 0 {
		return permission.MerchantWorkspace{}, cerr.InvalidArgument(fmt.Errorf("%s: point and active lifecycle revision are required", op))
	}

	if err := validateIdempotencyKey(in.IdempotencyKey); err != nil {
		return permission.MerchantWorkspace{}, err
	}

	return workspace, nil
}

func lockPointIssuanceEvidence(
	ctx context.Context,
	tx repo.Tx,
	sources PointLinkIssuanceSources,
	scope model.MerchantPointPaymentLinkScope,
	expectedRevision int64,
	selection model.PointActivationPlanSelection,
) (agreementuc.PointLinkPublicationEvidence, error) {
	if selection != (model.PointActivationPlanSelection{}) && !selection.IsValid() {
		return agreementuc.PointLinkPublicationEvidence{}, paymentLinkCreateNotAllowedError(fmt.Errorf("invalid plan evidence selector"))
	}

	current, err := sources.LockEvidence(ctx, tx, scope, selection)
	if err != nil {
		return agreementuc.PointLinkPublicationEvidence{}, err
	}

	if current.Local.Point.LifecycleRevision != expectedRevision {
		return agreementuc.PointLinkPublicationEvidence{}, paymentLinkCreateNotAllowedError(fmt.Errorf("active point revision changed"))
	}

	return current, nil
}

func (uc *UseCase) deliverPointLink(
	ctx context.Context,
	tx repo.Tx,
	sources PointLinkIssuanceSources,
	scope model.MerchantPointPaymentLinkScope,
	input IssuePointLinkInput,
	now time.Time,
) (IssuePointLinkOutput, error) {
	links := uc.paymentLink.Tx(tx)
	key := createKeyPrefix + input.IdempotencyKey
	fingerprint := pointPublicationFingerprint(scope, input.ExpectedActivationRevision)
	delivery, err := links.GetIssuanceDeliveryByMerchantIdempotencyKey(ctx, scope.ExternalMerchantID, key)
	if err == nil {
		if delivery.RequestFingerprint != fingerprint {
			return IssuePointLinkOutput{}, idempotencyConflictError(fmt.Errorf("issuance key does not identify this point revision"))
		}

		if !now.Before(delivery.ExpiresAt) {
			return IssuePointLinkOutput{}, issuanceReplayUnavailableError(fmt.Errorf("point token delivery expired"))
		}

		token, err := sources.ReadDeliveryToken(ctx, tx, scope, input.ExpectedActivationRevision, delivery.LinkID, now)
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return IssuePointLinkOutput{}, issuanceReplayUnavailableError(err)
		}

		if err != nil {
			return IssuePointLinkOutput{}, err
		}

		publication, err := sources.ReadPublication(ctx, tx, token, now)
		if err != nil {
			return IssuePointLinkOutput{}, err
		}

		if publication.Scope != scope || publication.ActivationRevision != input.ExpectedActivationRevision ||
			publication.Link.ID != delivery.LinkID || publication.Link.RootLinkID != delivery.RootLinkID {
			return IssuePointLinkOutput{}, issuanceReplayUnavailableError(fmt.Errorf("issuance delivery no longer identifies the exact publication"))
		}

		return IssuePointLinkOutput{
			Publication: publication, PublicToken: token, TokenReplayableUntil: delivery.ExpiresAt, Replayed: true,
		}, nil
	}

	if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return IssuePointLinkOutput{}, err
	}

	token, err := uc.newPublicToken()
	if err != nil {
		return IssuePointLinkOutput{}, err
	}

	publication, err := sources.CreateRoot(
		ctx,
		tx,
		scope,
		input.ExpectedActivationRevision,
		newLinkID(),
		token,
		now,
	)
	if err != nil {
		return IssuePointLinkOutput{}, err
	}

	expiry := now.Add(uc.cfg.IssuanceDeliveryTTL)
	_, err = links.CreateIssuanceDelivery(ctx, model.MerchantPaymentLinkIssuanceDelivery{
		RootLinkID: publication.Link.RootLinkID, LinkID: publication.Link.ID, ExternalMerchantID: scope.ExternalMerchantID,
		IdempotencyKey: key, RequestFingerprint: fingerprint, ExpiresAt: expiry, CreatedAt: now,
	})
	if err != nil {
		return IssuePointLinkOutput{}, err
	}

	return IssuePointLinkOutput{Publication: publication, PublicToken: token, TokenReplayableUntil: expiry}, nil
}

func pointPublicationFingerprint(scope model.MerchantPointPaymentLinkScope, revision int64) string {
	return fmt.Sprintf("%s|public-point|%s|%s|%d",
		fingerprintVersion, scope.MerchantProfileID, scope.AcceptancePointID, revision,
	)
}

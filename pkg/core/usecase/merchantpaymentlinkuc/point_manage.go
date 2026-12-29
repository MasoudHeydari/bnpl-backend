package merchantpaymentlinkuc

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// UsePointIssuanceSources binds the same publication policy used by IssuePointLink
// so published Point rotation revalidates commercial, legal, channel and revision
// evidence. Production composition leaves this unset and Point rotation fails closed.
func (uc *UseCase) UsePointIssuanceSources(sources PointLinkIssuanceSources) {
	uc.pointIssuance = sources
}

func (s PointLinkIssuanceSources) configured() bool {
	return s.LockEvidence != nil && s.ObserveProviders != nil && s.RefreshLegal != nil &&
		s.RequireLegal != nil && s.CreateRoot != nil && s.CreateSuccessor != nil &&
		s.ReadDeliveryToken != nil && s.ReadPublication != nil
}

func (uc *UseCase) revokePublishedPointLink(
	ctx context.Context,
	tx repo.Tx,
	seed model.ManagedMerchantPaymentLink,
) (RevokeOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.revokePublishedPointLink"

	scope, err := pointScopeFromManaged(seed)
	if err != nil {
		return RevokeOutput{}, err
	}

	profilesQ := uc.merchantProfile.Tx(tx)
	profile, err := profilesQ.LockByID(ctx, scope.MerchantProfileID)
	if err != nil {
		return RevokeOutput{}, err
	}

	if profile.ExternalMerchantID != scope.ExternalMerchantID {
		return RevokeOutput{}, linkOwnershipError(fmt.Errorf("%s: merchant profile does not match point scope", op))
	}

	linksQ := uc.paymentLink.Tx(tx)
	pointLinksQ, ok := linksQ.(repo.MerchantPointPaymentLinkTxQueryer)
	if !ok {
		return RevokeOutput{}, fmt.Errorf("%s: point payment link storage unavailable", op)
	}

	if _, err = pointLinksQ.LockPointVersion(ctx, scope, seed.RootLinkID); err != nil {
		return RevokeOutput{}, err
	}

	if _, err = pointLinksQ.LockPointLiveVersions(ctx, scope, seed.RootLinkID); err != nil {
		return RevokeOutput{}, err
	}

	now := uc.clock.Now().UTC()
	revokedIDs, err := pointLinksQ.RevokePointRoot(ctx, scope, seed.RootLinkID, now)
	if err != nil {
		return RevokeOutput{}, err
	}

	if len(revokedIDs) == 0 {
		return RevokeOutput{}, noActiveLinkError(fmt.Errorf("%s: no live version or prior revocation", op))
	}

	history, err := linksQ.ListManagedHistoryByRoot(ctx, seed.RootLinkID)
	if err != nil {
		return RevokeOutput{}, err
	}

	revokedAt := time.Time{}
	for _, version := range history {
		if version.Status != model.RevokedMerchantPaymentLinkStatus {
			continue
		}

		if revokedAt.IsZero() || version.UpdatedAt.After(revokedAt) {
			revokedAt = version.UpdatedAt.UTC()
		}
	}

	if revokedAt.IsZero() {
		return RevokeOutput{}, noActiveLinkError(fmt.Errorf("%s: revoked history is missing", op))
	}

	return RevokeOutput{RootLinkID: seed.RootLinkID, RevokedIDs: revokedIDs, RevokedAt: revokedAt}, nil
}

func (uc *UseCase) rotatePublishedPointLink(
	ctx context.Context,
	input RotateInput,
	seed model.ManagedMerchantPaymentLink,
	grace time.Duration,
) (RotateOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.rotatePublishedPointLink"

	if !uc.pointIssuance.configured() {
		return RotateOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: published point rotation is not configured", op))
	}

	if input.Auth.SubjectID.IsZero() {
		return RotateOutput{}, cerr.Unauthorized(fmt.Errorf("%s: authenticated merchant actor is required", op))
	}

	workspace, ok := permission.MerchantWorkspaceFromContext(ctx)
	if !ok || !workspace.Scope.IsAllOutlets() || workspace.MerchantID != input.ExternalMerchantID {
		return RotateOutput{}, cerr.Forbidden(fmt.Errorf("%s: authorized merchant-wide workspace is required", op))
	}

	scope, err := pointScopeFromManaged(seed)
	if err != nil {
		return RotateOutput{}, err
	}

	if seed.PointActivationRevision == nil {
		return RotateOutput{}, paymentLinkCreateNotAllowedError(fmt.Errorf("%s: published activation revision is missing", op))
	}

	revision := *seed.PointActivationRevision
	var local agreementuc.PointLinkPublicationEvidence
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			current, lockErr := lockPointIssuanceEvidence(ctx, tx, uc.pointIssuance, scope, revision, seed.PointPlan)
			if lockErr != nil {
				return lockErr
			}

			local = current
			return nil
		})
	})
	if err != nil {
		return RotateOutput{}, fmt.Errorf("%s: inspect current readiness: %w", op, err)
	}

	observed, err := uc.pointIssuance.ObserveProviders(ctx, scope, local.Local.Point)
	if err != nil {
		return RotateOutput{}, fmt.Errorf("%s: refresh point provider facts: %w", op, err)
	}

	legal, err := uc.pointIssuance.RefreshLegal(ctx, scope, local)
	if err != nil {
		return RotateOutput{}, fmt.Errorf("%s: refresh point contracting party: %w", op, err)
	}

	version, _ := observed.MerchantRevision()
	if version <= 0 || version != legal.MerchantVersion() || observed.ContractingSubject().IsZero() ||
		observed.ContractingSubject() != legal.ContractingSubject() {
		return RotateOutput{}, paymentLinkCreateNotAllowedError(fmt.Errorf("%s: merchant or contracting party changed between checks", op))
	}

	var output RotateOutput
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			current, lockErr := lockPointIssuanceEvidence(ctx, tx, uc.pointIssuance, scope, revision, seed.PointPlan)
			if lockErr != nil {
				return lockErr
			}

			if !reflect.DeepEqual(current.Activation, local.Activation) {
				return paymentLinkCreateNotAllowedError(fmt.Errorf("%s: activation evidence changed", op))
			}

			if requireErr := uc.pointIssuance.RequireLegal(ctx, tx, scope, current, legal); requireErr != nil {
				return requireErr
			}

			now := uc.clock.Now().UTC()
			if validateErr := observed.ValidateCommercialPublicationFor(scope, current.Local.Point, current.Activation, now); validateErr != nil {
				return validateErr
			}

			rotated, rotateErr := uc.rotatePublishedPointLinkTx(ctx, tx, scope, revision, seed, input.IdempotencyKey, grace, now)
			if rotateErr != nil {
				return rotateErr
			}

			output = rotated
			return nil
		})
	})
	if err != nil {
		return RotateOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	return output, nil
}

func (uc *UseCase) rotatePublishedPointLinkTx(
	ctx context.Context,
	tx repo.Tx,
	scope model.MerchantPointPaymentLinkScope,
	revision int64,
	seed model.ManagedMerchantPaymentLink,
	key string,
	grace time.Duration,
	now time.Time,
) (RotateOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.rotatePublishedPointLinkTx"

	linksQ := uc.paymentLink.Tx(tx)
	pointLinksQ, ok := linksQ.(repo.MerchantPointPaymentLinkTxQueryer)
	if !ok {
		return RotateOutput{}, fmt.Errorf("%s: point payment link storage unavailable", op)
	}

	if _, err := pointLinksQ.LockPointVersion(ctx, scope, seed.RootLinkID); err != nil {
		return RotateOutput{}, err
	}

	versions, err := pointLinksQ.LockPointLiveVersions(ctx, scope, seed.RootLinkID)
	if err != nil {
		return RotateOutput{}, err
	}

	storedKey := rotateKeyPrefix + key
	fingerprint := rotateFingerprint(scope.ExternalMerchantID, seed.RootLinkID, grace)
	delivery, err := linksQ.GetIssuanceDeliveryByRootIdempotencyKey(ctx, seed.RootLinkID, storedKey)
	switch {
	case err == nil:
		if delivery.RequestFingerprint != fingerprint {
			return RotateOutput{}, idempotencyConflictError(fmt.Errorf("%s: idempotency key was used for a different request", op))
		}

		if !now.Before(delivery.ExpiresAt) {
			return RotateOutput{}, issuanceReplayUnavailableError(fmt.Errorf("%s: delivery expired", op))
		}

		managed, loadErr := linksQ.GetManagedByID(ctx, delivery.LinkID)
		if loadErr != nil {
			return RotateOutput{}, loadErr
		}

		if managed.Status != model.ActiveMerchantPaymentLinkStatus || !managed.IsAcceptableAt(now) {
			return RotateOutput{}, issuanceReplayUnavailableError(fmt.Errorf("%s: rotated version is no longer active", op))
		}

		token, tokenErr := uc.pointIssuance.ReadDeliveryToken(ctx, tx, scope, revision, managed.ID, now)
		if tokenErr != nil {
			return RotateOutput{}, tokenErr
		}

		if _, consumeErr := linksQ.MarkIssuanceDeliveryConsumed(ctx, delivery.ID, now); consumeErr != nil {
			return RotateOutput{}, consumeErr
		}

		var retiring *RetiringLink
		if managed.PreviousLinkID != nil {
			previous, prevErr := linksQ.GetManagedByID(ctx, *managed.PreviousLinkID)
			if prevErr != nil {
				return RotateOutput{}, prevErr
			}

			if previous.ValidUntil != nil && previous.ValidUntil.After(managed.ValidFrom) {
				retiring = &RetiringLink{LinkID: previous.ID, Version: previous.Version, ValidUntil: *previous.ValidUntil}
			}
		}

		pointID := scope.AcceptancePointID
		return RotateOutput{
			LinkID: managed.ID, RootLinkID: managed.RootLinkID, ExternalMerchantID: managed.ExternalMerchantID,
			Version: managed.Version, Status: managed.Status, PublicToken: token, ValidFrom: managed.ValidFrom,
			Retiring: retiring, ExpiresAt: delivery.ExpiresAt, Replayed: true,
			PointID: &pointID, ActivationRevision: revision, PointPlan: managed.PointPlan,
		}, nil

	case !cerr.IsCode(err, cerr.CodeResourceNotFound):
		return RotateOutput{}, err
	}

	var active model.MerchantPointPaymentLink
	var previousPublished model.PublishedMerchantPointPaymentLink
	for _, version := range versions {
		switch version.Status {
		case model.RetiringMerchantPaymentLinkStatus:
			if version.ValidUntil == nil || now.Before(*version.ValidUntil) {
				return RotateOutput{}, rotationInProgressError(fmt.Errorf("%s: previous rotation still inside grace", op))
			}

			expireErr := pointLinksQ.TransitionPointVersion(
				ctx,
				scope,
				version.ID,
				model.RetiringMerchantPaymentLinkStatus,
				model.ExpiredMerchantPaymentLinkStatus,
				nil,
				now,
			)
			if expireErr != nil {
				return RotateOutput{}, expireErr
			}

		case model.ActiveMerchantPaymentLinkStatus:
			active = version
			previousPublished = model.PublishedMerchantPointPaymentLink{
				Scope: scope, Link: version, ActivationRevision: revision, ValidFrom: seed.ValidFrom, Plan: seed.PointPlan,
			}
		}
	}

	if active.ID.IsZero() {
		return RotateOutput{}, noActiveLinkError(fmt.Errorf("%s: point root has no active version", op))
	}

	token, err := uc.newPublicToken()
	if err != nil {
		return RotateOutput{}, err
	}

	deadline := now.Add(grace)
	err = pointLinksQ.TransitionPointVersion(
		ctx,
		scope,
		active.ID,
		model.ActiveMerchantPaymentLinkStatus,
		model.RetiringMerchantPaymentLinkStatus,
		&deadline,
		now,
	)
	if err != nil {
		return RotateOutput{}, err
	}

	var retiringOut *RetiringLink
	if grace == 0 {
		err = pointLinksQ.TransitionPointVersion(
			ctx,
			scope,
			active.ID,
			model.RetiringMerchantPaymentLinkStatus,
			model.ExpiredMerchantPaymentLinkStatus,
			nil,
			now,
		)
		if err != nil {
			return RotateOutput{}, err
		}
	} else {
		retiringOut = &RetiringLink{LinkID: active.ID, Version: active.Version, ValidUntil: deadline}
	}

	created, err := uc.createPublishedPointSuccessor(ctx, tx, scope, revision, previousPublished, token, now)
	if err != nil {
		return RotateOutput{}, err
	}

	_, err = linksQ.CreateIssuanceDelivery(ctx, model.MerchantPaymentLinkIssuanceDelivery{
		RootLinkID: created.Link.RootLinkID, LinkID: created.Link.ID, ExternalMerchantID: scope.ExternalMerchantID,
		IdempotencyKey: storedKey, RequestFingerprint: fingerprint, ExpiresAt: now.Add(uc.cfg.IssuanceDeliveryTTL), CreatedAt: now,
	})
	if err != nil {
		return RotateOutput{}, err
	}

	pointID := scope.AcceptancePointID
	return RotateOutput{
		LinkID: created.Link.ID, RootLinkID: created.Link.RootLinkID, ExternalMerchantID: scope.ExternalMerchantID,
		Version: created.Link.Version, Status: created.Link.Status, PublicToken: token, ValidFrom: created.ValidFrom,
		Retiring: retiringOut, ExpiresAt: now.Add(uc.cfg.IssuanceDeliveryTTL),
		PointID: &pointID, ActivationRevision: revision, PointPlan: created.Plan,
	}, nil
}

func (uc *UseCase) createPublishedPointSuccessor(
	ctx context.Context,
	tx repo.Tx,
	scope model.MerchantPointPaymentLinkScope,
	revision int64,
	previous model.PublishedMerchantPointPaymentLink,
	token string,
	now time.Time,
) (model.PublishedMerchantPointPaymentLink, error) {
	if uc.pointIssuance.CreateSuccessor == nil {
		return model.PublishedMerchantPointPaymentLink{}, fmt.Errorf("published point successor storage unavailable")
	}

	return uc.pointIssuance.CreateSuccessor(ctx, tx, scope, revision, previous, newLinkID(), token, now)
}

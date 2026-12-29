package merchantpaymentlinkuc

import (
	"context"
	"fmt"
	"reflect"

	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// pointPublicationObservation shares only an external Point observation within
// one Wizard read. Each plan still obtains and revalidates its own legal proof,
// consent, policies and current activation under the original short locks.
type pointPublicationObservation struct {
	scope    model.MerchantPointPaymentLinkScope
	point    model.MerchantAcceptancePoint
	observed merchantadmission.PointActivationObservation
	ready    bool
}

func (uc *UseCase) evaluatePointPublicationCommercial(
	ctx context.Context,
	workspace permission.MerchantWorkspace,
	pointID model.MerchantAcceptancePointID,
	expectedRevision int64,
	selection model.PointActivationPlanSelection,
	common *pointPublicationObservation,
) error {
	const op = "merchantpaymentlinkuc.UseCase.evaluatePointPublicationCommercial"

	var scope model.MerchantPointPaymentLinkScope
	var local agreementuc.PointLinkPublicationEvidence
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			profilesQ := uc.merchantProfile.Tx(tx)
			profile, lockErr := profilesQ.LockByMerchantID(ctx, workspace.MerchantID)
			if lockErr != nil {
				return lockErr
			}

			scope = model.MerchantPointPaymentLinkScope{
				MerchantProfileID: profile.ID, ExternalMerchantID: workspace.MerchantID, AcceptancePointID: pointID,
			}
			current, evidenceErr := lockPointIssuanceEvidence(ctx, tx, uc.pointIssuance, scope, expectedRevision, selection)
			if evidenceErr != nil {
				return evidenceErr
			}

			local = current
			return nil
		})
	})
	if err != nil {
		return fmt.Errorf("%s: inspect current readiness: %w", op, err)
	}

	if !common.ready || common.scope != scope || !reflect.DeepEqual(common.point, local.Local.Point) {
		common.ready = false
		observed, err := uc.pointIssuance.ObserveProviders(ctx, scope, local.Local.Point)
		if err != nil {
			return fmt.Errorf("%s: refresh point provider facts: %w", op, err)
		}

		common.scope = scope
		common.point = local.Local.Point
		common.observed = observed
		common.ready = true
	}

	observed := common.observed
	legal, err := uc.pointIssuance.RefreshLegal(ctx, scope, local)
	if err != nil {
		// Do not share a possibly stale observation after a failed legal refresh.
		common.ready = false
		return fmt.Errorf("%s: refresh point contracting party: %w", op, err)
	}

	version, _ := observed.MerchantRevision()
	if version <= 0 || version != legal.MerchantVersion() || observed.ContractingSubject().IsZero() ||
		observed.ContractingSubject() != legal.ContractingSubject() {
		common.ready = false
		return paymentLinkCreateNotAllowedError(fmt.Errorf("%s: merchant or contracting party changed between checks", op))
	}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			current, lockErr := lockPointIssuanceEvidence(ctx, tx, uc.pointIssuance, scope, expectedRevision, selection)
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
			return observed.ValidateCommercialPublicationFor(scope, current.Local.Point, current.Activation, now)
		})
	})
	if err != nil {
		common.ready = false
	}

	return err
}

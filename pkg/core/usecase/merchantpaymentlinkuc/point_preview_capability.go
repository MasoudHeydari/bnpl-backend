package merchantpaymentlinkuc

import (
	"context"
	"fmt"
	"reflect"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// evaluatePointPublicationPlans performs two short local transactions around
// the shared remote observations. It never carries issuance authority into a
// command: every plan is checked against its own exact current legal proof.
func (uc *UseCase) evaluatePointPublicationPlans(
	ctx context.Context,
	workspace permission.MerchantWorkspace,
	pointID model.MerchantAcceptancePointID,
	expectedRevision int64,
	selections []model.PointActivationPlanSelection,
) ([]error, error) {
	const op = "merchantpaymentlinkuc.UseCase.evaluatePointPublicationPlans"
	results := make([]error, len(selections))
	if len(selections) == 0 {
		return results, nil
	}

	var scope model.MerchantPointPaymentLinkScope
	var local []agreementuc.PointLinkPublicationPlanEvidence
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var err error
			scope, local, err = uc.lockReadPointPublicationPlans(ctx, tx, workspace.MerchantID, pointID, expectedRevision, selections)
			return err
		})
	})
	if err != nil {
		return nil, fmt.Errorf("%s: inspect current readiness: %w", op, err)
	}

	readPlans := make([]agreementuc.PointLinkPublicationEvidence, 0, len(selections))
	readIndices := make([]int, 0, len(selections))
	for i, plan := range local {
		results[i] = plan.Err
		if plan.Err != nil {
			continue
		}
		if len(readPlans) > 0 && !reflect.DeepEqual(readPlans[0].Local.Point, plan.Evidence.Local.Point) {
			results[i] = paymentLinkCreateNotAllowedError(fmt.Errorf("%s: point evidence changed", op))
			continue
		}
		readPlans = append(readPlans, plan.Evidence)
		readIndices = append(readIndices, i)
	}
	if len(readPlans) == 0 {
		return results, nil
	}

	observed, err := uc.pointIssuance.ObserveProviders(ctx, scope, readPlans[0].Local.Point)
	if err != nil {
		return nil, fmt.Errorf("%s: refresh point provider facts: %w", op, err)
	}

	proofs, err := uc.pointIssuance.RefreshLegalForPlans(ctx, scope, readPlans)
	if err != nil {
		return nil, fmt.Errorf("%s: refresh point contracting parties: %w", op, err)
	}
	if len(proofs) != len(readPlans) {
		return nil, cerr.InternalError(fmt.Errorf("%s: missing scoped legal observation", op))
	}

	valid := make([]model.PointActivationPlanSelection, 0, len(readPlans))
	validIndices := make([]int, 0, len(readPlans))
	validProofs := make([]agreementuc.PointActivationLegalObservation, 0, len(readPlans))
	version, _ := observed.MerchantRevision()
	for i, proof := range proofs {
		index := readIndices[i]
		if proof.Err != nil {
			results[index] = proof.Err
			continue
		}

		if version <= 0 || version != proof.Proof.MerchantVersion() || observed.ContractingSubject().IsZero() ||
			observed.ContractingSubject() != proof.Proof.ContractingSubject() {
			results[index] = paymentLinkCreateNotAllowedError(fmt.Errorf("%s: merchant or contracting party changed", op))
			continue
		}
		valid = append(valid, selections[index])
		validIndices = append(validIndices, index)
		validProofs = append(validProofs, proof.Proof)
	}
	if len(valid) == 0 {
		return results, nil
	}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			currentScope, current, err := uc.lockReadPointPublicationPlans(ctx, tx, workspace.MerchantID, pointID, expectedRevision, valid)
			if err != nil {
				return err
			}
			if scope != currentScope {
				return paymentLinkCreateNotAllowedError(fmt.Errorf("%s: point owner changed", op))
			}

			checks := make([]agreementuc.PointActiveLegalPlanCheck, 0, len(current))
			checkIndices := make([]int, 0, len(current))
			for i, plan := range current {
				index := validIndices[i]
				if plan.Err != nil {
					results[index] = plan.Err
					continue
				}
				if !reflect.DeepEqual(plan.Evidence.Activation, local[index].Evidence.Activation) {
					results[index] = paymentLinkCreateNotAllowedError(fmt.Errorf("%s: activation evidence changed", op))
					continue
				}
				checks = append(checks, agreementuc.PointActiveLegalPlanCheck{Evidence: plan.Evidence, Proof: validProofs[i]})
				checkIndices = append(checkIndices, index)
			}
			legal, err := uc.pointIssuance.RequireLegalForPlans(ctx, tx, scope, checks)
			if err != nil {
				return err
			}
			if len(legal) != len(checks) {
				return cerr.InternalError(fmt.Errorf("%s: incomplete final legal checks", op))
			}
			for i, err := range legal {
				index := checkIndices[i]
				if err != nil {
					results[index] = err
					continue
				}

				results[index] = observed.ValidateCommercialPublicationFor(scope, checks[i].Evidence.Local.Point, checks[i].Evidence.Activation, uc.clock.Now().UTC())
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	return results, nil
}

func (uc *UseCase) lockReadPointPublicationPlans(
	ctx context.Context,
	tx repo.Tx,
	merchant model.ExternalMerchantID,
	pointID model.MerchantAcceptancePointID,
	expectedRevision int64,
	selections []model.PointActivationPlanSelection,
) (model.MerchantPointPaymentLinkScope, []agreementuc.PointLinkPublicationPlanEvidence, error) {
	profilesQ := uc.merchantProfile.Tx(tx)
	profile, err := profilesQ.LockByMerchantID(ctx, merchant)
	if err != nil {
		return model.MerchantPointPaymentLinkScope{}, nil, err
	}

	scope := model.MerchantPointPaymentLinkScope{
		MerchantProfileID: profile.ID, ExternalMerchantID: merchant, AcceptancePointID: pointID,
	}
	plans, err := uc.pointIssuance.LockEvidenceForPlans(ctx, tx, scope, selections)
	if err != nil {
		return model.MerchantPointPaymentLinkScope{}, nil, err
	}
	if len(plans) != len(selections) {
		return model.MerchantPointPaymentLinkScope{}, nil, cerr.InternalError(fmt.Errorf("missing exact plan publication evidence"))
	}

	for i := range plans {
		if plans[i].Err == nil && plans[i].Evidence.Local.Point.LifecycleRevision != expectedRevision {
			plans[i].Err = paymentLinkCreateNotAllowedError(fmt.Errorf("active point revision changed"))
		}
	}

	return scope, plans, nil
}

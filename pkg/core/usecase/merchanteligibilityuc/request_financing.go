package merchanteligibilityuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// FinancingOutput is the merchant's financing eligibility after a request.
type FinancingOutput struct {
	// Eligibility is the stored eligibility.
	Eligibility model.MerchantFinancingEligibility

	// Replayed reports that an equivalent open request already existed.
	Replayed bool
}

// RequestFinancingInput is a merchant request for a financing plan.
//
// The merchant target comes from the trusted workspace in context.
type RequestFinancingInput struct {
	// Auth is the trusted gateway authentication context of the merchant.
	Auth permission.AuthContext

	// PlanCode is the financing plan code being requested.
	PlanCode string

	// VersionID is the exact published version displayed to the merchant.
	VersionID model.FinancingPlanVersionID
	// CommandID is retained across retries of this specific request.
	CommandID uuid.UUID
}

// RequestFinancing records a request for the exact version the merchant saw.
// The command receipt is checked before any mutable profile or plan state.
func (uc *UseCase) RequestFinancing(ctx context.Context, input RequestFinancingInput) (FinancingOutput, error) {
	const op = "merchanteligibilityuc.UseCase.RequestFinancing"
	workspace, err := requireMerchantWorkspace(ctx, input.Auth, permission.MerchantFinancingEligibilitiesRequestMerchant, true)
	if err != nil {
		return FinancingOutput{}, err
	}

	if err := model.ValidateFinancingPlanCode(input.PlanCode); err != nil {
		return FinancingOutput{}, cerr.InvalidArgument(err)
	}

	if input.VersionID.IsZero() {
		return FinancingOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: financing_plan_version_id is required", op))
	}

	intent := struct {
		Actor    model.SubjectID
		Merchant model.ExternalMerchantID
		Code     string
		Version  model.FinancingPlanVersionID
	}{input.Auth.SubjectID, workspace.MerchantID, input.PlanCode, input.VersionID}

	output, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		input.CommandID,
		"merchant.financing.request",
		intent,
		func(ctx context.Context, tx repo.Tx) (FinancingOutput, error) {
			profileQ := uc.merchantProfile.Tx(tx)
			planQ := uc.financingPlan.Tx(tx)
			profile, err := profileQ.LockByMerchantID(ctx, workspace.MerchantID)
			if err != nil {
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return FinancingOutput{}, cerr.Conflict(fmt.Errorf("%s: participation must be approved first", op))
				}

				return FinancingOutput{}, err
			}

			if profile.Status.IsTerminal() {
				return FinancingOutput{}, cerr.Conflict(fmt.Errorf("%s: merchant cannot request financing eligibility", op))
			}

			lookup, err := planQ.GetByCode(ctx, input.PlanCode)
			if err != nil {
				return FinancingOutput{}, err
			}

			plan, version, err := lockCurrentPlanVersion(ctx, planQ, lookup.ID, input.VersionID)
			if err != nil {
				return FinancingOutput{}, err
			}

			if !model.CatalogRuleForFinancingPlan(plan, version).Requestable {
				return FinancingOutput{}, cerr.Conflict(fmt.Errorf("%s: financing plan %q is not requestable", op, plan.Code))
			}

			q := uc.financingEligible.Tx(tx)
			now := uc.clock.Now().UTC()
			existing, err := q.LockByMerchantAndPlanVersion(ctx, profile.ID, plan.ID, version.ID)
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				created, err := q.Create(
					ctx,
					profile.ID,
					plan.ID,
					version.ID,
					model.RequestedEligibilityStatus,
					now,
				)
				return FinancingOutput{Eligibility: canonicalFinancingEligibility(created)}, err
			}

			if err != nil {
				return FinancingOutput{}, err
			}

			switch existing.Status {
			case model.RequestedEligibilityStatus:
				return FinancingOutput{Eligibility: canonicalFinancingEligibility(existing), Replayed: true}, nil

			case model.RejectedEligibilityStatus, model.RevokedEligibilityStatus:
				reopened, err := q.UpdateStatus(
					ctx,
					existing.ID,
					model.RequestedEligibilityStatus,
					existing.LastDecisionID,
					nil,
					now,
				)
				return FinancingOutput{Eligibility: canonicalFinancingEligibility(reopened)}, err

			default:
				return FinancingOutput{}, cerr.Conflict(fmt.Errorf("%s: exact version eligibility is already %s", op, existing.Status))
			}
		},
	)
	output.Replayed = output.Replayed || replayed
	return output, err
}

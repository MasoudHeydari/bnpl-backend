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

// DecideFinancingInput is an administrator decision on a merchant financing
// eligibility.
type DecideFinancingInput struct {
	// Auth is the trusted gateway authentication context of the administrator.
	Auth permission.AuthContext

	// MerchantProfileID identifies the merchant profile.
	MerchantProfileID model.MerchantProfileID

	// FinancingPlanID identifies the financing plan.
	FinancingPlanID model.FinancingPlanID

	// VersionID identifies the exact reviewed commercial version.
	VersionID model.FinancingPlanVersionID

	// Action is the decision.
	Action Action

	// CommandID makes the decision idempotent.
	CommandID uuid.UUID

	// ReasonCodes are optional stable reason codes added to the Decision.
	ReasonCodes []string
}

// DecideFinancingOutput is the result of a financing decision.
type DecideFinancingOutput struct {
	// Eligibility is the eligibility after the decision.
	Eligibility model.MerchantFinancingEligibility

	// Decision is the recorded Decision.
	Decision model.Decision

	// Replayed reports that the command was already applied.
	Replayed bool
}

// DecideFinancing records an accountable decision about the exact request
// version. A delayed approval for a superseded version cannot enable the new
// version. Old version revocations remain allowed and historized.
func (uc *UseCase) DecideFinancing(ctx context.Context, input DecideFinancingInput) (DecideFinancingOutput, error) {
	const op = "merchanteligibilityuc.UseCase.DecideFinancing"
	admin, err := adminFromAuth(op, input.Auth)
	if err != nil {
		return DecideFinancingOutput{}, err
	}

	if input.MerchantProfileID.IsZero() || input.FinancingPlanID.IsZero() || input.VersionID.IsZero() {
		return DecideFinancingOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: merchant, financing plan and version ids are required", op))
	}

	spec, ok := input.Action.spec()
	if !ok {
		return DecideFinancingOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: unknown action %q", op, input.Action))
	}

	identity, err := uc.identity(
		op,
		"financing",
		input.Action,
		input.MerchantProfileID.String()+"/"+input.FinancingPlanID.String()+"/"+input.VersionID.String(),
		input.CommandID,
		input.ReasonCodes,
	)
	if err != nil {
		return DecideFinancingOutput{}, err
	}

	intent := struct {
		Actor    model.SubjectID
		Merchant model.MerchantProfileID
		Plan     model.FinancingPlanID
		Version  model.FinancingPlanVersionID
		Action   Action
		Reasons  []string
	}{admin, input.MerchantProfileID, input.FinancingPlanID, input.VersionID, input.Action, identity.reasons}

	output, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		input.CommandID,
		"merchant.financing.decide",
		intent,
		func(ctx context.Context, tx repo.Tx) (DecideFinancingOutput, error) {
			merchantProfileQ := uc.merchantProfile.Tx(tx)
			profile, err := merchantProfileQ.LockByID(ctx, input.MerchantProfileID)
			if err != nil {
				return DecideFinancingOutput{}, err
			}

			var reviewed model.FinancingPlanVersion
			var approvedPlan model.FinancingPlan
			planQ := uc.financingPlan.Tx(tx)
			if input.Action == ApproveAction {
				if profile.Status.IsTerminal() {
					return DecideFinancingOutput{}, cerr.Conflict(fmt.Errorf("%s: terminated merchant cannot be approved", op))
				}

				approvedPlan, reviewed, err = lockCurrentPlanVersion(ctx, planQ, input.FinancingPlanID, input.VersionID)
			} else {
				// A historical version remains auditable and revocable after the
				// plan pointer moves. No mutable plan terms are needed to govern it.
				reviewed, err = planQ.GetVersion(ctx, input.FinancingPlanID, input.VersionID)
			}

			if err != nil {
				return DecideFinancingOutput{}, err
			}

			q := uc.financingEligible.Tx(tx)
			now := uc.clock.Now().UTC()
			row, err := q.LockByMerchantAndPlanVersion(ctx, input.MerchantProfileID, input.FinancingPlanID, input.VersionID)
			// A visible plan can intentionally omit merchant self-service, as the
			// seeded monthly product does. Trusted staff can provision its exact
			// active version explicitly; request and approval share this commit.
			rule := model.CatalogRuleForFinancingPlan(approvedPlan, reviewed)
			if cerr.IsCode(err, cerr.CodeResourceNotFound) && input.Action == ApproveAction && rule.Visible && !rule.Requestable {
				row, err = q.Create(
					ctx,
					input.MerchantProfileID,
					input.FinancingPlanID,
					input.VersionID,
					model.RequestedEligibilityStatus,
					now,
				)
			}

			if err != nil {
				return DecideFinancingOutput{}, err
			}

			if err := row.Status.ValidateTransitionTo(spec.status); err != nil {
				return DecideFinancingOutput{}, transitionError(op, err)
			}

			reasons := append([]string{spec.financingReason}, identity.reasons...)
			decisionsQ := uc.decisions.Tx(tx)
			decision, err := recordDecision(
				ctx,
				decisionsQ,
				model.MerchantFinancingEligibilityDecisionTargetType,
				row.ID.UUID(),
				spec,
				reasons,
				admin,
				identity,
				now,
				row.LastDecisionID,
			)
			if err != nil {
				return DecideFinancingOutput{}, err
			}

			evidenceQ := uc.evidence.Tx(tx)
			if err := recordFinancingDecisionEvidence(
				ctx,
				evidenceQ,
				decision,
				row,
				reviewed,
				spec.status,
			); err != nil {
				return DecideFinancingOutput{}, err
			}

			updated, err := q.UpdateStatus(
				ctx,
				row.ID,
				spec.status,
				&decision.ID,
				&now,
				now,
			)
			if err != nil {
				return DecideFinancingOutput{}, err
			}

			decision.CreatedAt, decision.DecidedAt = decision.CreatedAt.UTC(), decision.DecidedAt.UTC()
			return DecideFinancingOutput{Eligibility: canonicalFinancingEligibility(updated), Decision: decision}, nil
		},
	)
	output.Replayed = replayed
	return output, err
}

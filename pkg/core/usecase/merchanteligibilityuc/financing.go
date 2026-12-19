package merchanteligibilityuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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

func lockCurrentPlanVersion(
	ctx context.Context,
	q repo.FinancingPlanTxQueryer,
	id model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.FinancingPlan, model.FinancingPlanVersion, error) {
	plan, err := q.LockByID(ctx, id)
	if err != nil {
		return model.FinancingPlan{}, model.FinancingPlanVersion{}, err
	}

	version, err := q.GetVersion(ctx, plan.ID, versionID)
	if err != nil {
		return model.FinancingPlan{}, model.FinancingPlanVersion{}, err
	}

	if plan.Status != model.ActiveFinancingPlanStatus || version.Version != plan.CurrentVersion || !version.IsPublished() || !plan.CreditKind.IsEnabled() {
		return model.FinancingPlan{}, model.FinancingPlanVersion{}, cerr.Conflict(fmt.Errorf("exact plan version is no longer active and published"))
	}

	if err := version.ValidateExecutableCheckoutSchedule(plan.CreditKind); err != nil {
		if errors.Is(err, model.ErrFinancingPlanScheduleUnsupported) {
			return model.FinancingPlan{}, model.FinancingPlanVersion{}, cerr.Conflict(err)
		}

		return model.FinancingPlan{}, model.FinancingPlanVersion{}, cerr.InternalError(err)
	}

	return plan, version, nil
}

func canonicalFinancingEligibility(row model.MerchantFinancingEligibility) model.MerchantFinancingEligibility {
	row.RequestedAt, row.CreatedAt, row.UpdatedAt = row.RequestedAt.UTC(), row.CreatedAt.UTC(), row.UpdatedAt.UTC()
	if row.DecidedAt != nil {
		utc := row.DecidedAt.UTC()
		row.DecidedAt = &utc
	}

	return row
}

func recordFinancingDecisionEvidence(
	ctx context.Context,
	q repo.ManagedPolicyTx,
	d model.Decision,
	row model.MerchantFinancingEligibility,
	version model.FinancingPlanVersion,
	next model.EligibilityStatus,
) error {
	const op = "merchanteligibilityuc.recordFinancingDecisionEvidence"

	if version.ID != row.FinancingPlanVersionID || version.PlanID != row.FinancingPlanID || !version.IsPublished() {
		return fmt.Errorf("eligibility evidence requires the exact published plan version")
	}

	schedule, err := version.Schedule()
	if err != nil {
		return err
	}

	raw, err := json.Marshal(struct {
		MerchantProfileID      model.MerchantProfileID      `json:"merchant_profile_id"`
		FinancingPlanID        model.FinancingPlanID        `json:"financing_plan_id"`
		VersionID              model.FinancingPlanVersionID `json:"financing_plan_version_id"`
		Version                int                          `json:"version"`
		InstallmentCount       int                          `json:"installment_count"`
		InitialPaymentRequired bool                         `json:"initial_payment_required"`
		Schedule               model.FinancingSchedule      `json:"schedule"`
		PreviousStatus         model.EligibilityStatus      `json:"previous_status"`
		NewStatus              model.EligibilityStatus      `json:"new_status"`
	}{row.MerchantProfileID, row.FinancingPlanID, version.ID, version.Version, version.InstallmentCount, version.InitialPaymentRequired, schedule, row.Status, next})
	if err != nil {
		return err
	}

	outcome := "passed"
	if d.Outcome == model.DeniedDecisionOutcome {
		outcome = "failed"
	}

	for i, code := range d.ReasonCodes {
		if err := q.InsertDecisionReason(ctx, model.DecisionReason{
			DecisionID: d.ID, Sequence: i + 1, Code: code, RuleCode: "merchant_financing_version",
			RuleVersion: decisionPolicyVersion, Outcome: outcome, Evidence: raw, CreatedAt: d.DecidedAt.UTC(),
		}); err != nil {
			return fmt.Errorf("%s: persist exact financing eligibility evidence: %w", op, err)
		}
	}

	return nil
}

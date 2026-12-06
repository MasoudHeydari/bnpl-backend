package merchanteligibilityuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RequestFinancing records a merchant request for a financing plan.
//
// Only requestable plans may be requested (pay-in-4 today; monthly plans are
// visible but not requestable). A request is never auto-approved. Requesting
// again while a request is open is idempotent; requesting an approved or
// suspended eligibility is a conflict; a rejected or revoked eligibility
// reopens as requested.
func (uc *UseCase) RequestFinancing(ctx context.Context, input RequestFinancingInput) (FinancingOutput, error) {
	const op = "merchanteligibilityuc.UseCase.RequestFinancing"

	merchantID, err := merchantFromAuth(op, input.Auth)
	if err != nil {
		return FinancingOutput{}, err
	}

	err = model.ValidateFinancingPlanCode(input.PlanCode)
	if err != nil {
		return FinancingOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: %w", op, err))
	}

	var output FinancingOutput

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			profileQ := uc.merchantProfile.Tx(tx)
			planQ := uc.financingPlan.Tx(tx)
			eligibilityQ := uc.financingEligible.Tx(tx)

			profile, err := requireRequestableProfile(ctx, profileQ, merchantID)
			if err != nil {
				return err
			}

			plan, err := planQ.GetByCode(ctx, input.PlanCode)
			if err != nil {
				return fmt.Errorf("%s: load financing plan: %w", op, err)
			}

			version, err := planQ.GetVersionByNumber(ctx, plan.ID, plan.CurrentVersion)
			if err != nil {
				return fmt.Errorf("%s: load financing plan version: %w", op, err)
			}

			rule := model.CatalogRuleForFinancingPlan(plan, version.InstallmentCount)
			if !rule.Requestable {
				return cerr.Conflict(fmt.Errorf("%s: financing plan %q is not requestable", op, plan.Code))
			}

			now := uc.clock.Now().UTC()

			existing, err := eligibilityQ.LockByMerchantAndPlan(ctx, profile.ID, plan.ID)
			if err != nil {
				if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return fmt.Errorf("%s: lock eligibility: %w", op, err)
				}

				created, createErr := eligibilityQ.Create(
					ctx,
					profile.ID,
					plan.ID,
					model.RequestedEligibilityStatus,
					now,
				)
				if createErr != nil {
					return fmt.Errorf("%s: create eligibility: %w", op, createErr)
				}

				output = FinancingOutput{Eligibility: created}

				return nil
			}

			switch existing.Status {
			case model.RequestedEligibilityStatus:
				output = FinancingOutput{Eligibility: existing, Replayed: true}

				return nil

			case model.RejectedEligibilityStatus, model.RevokedEligibilityStatus:
				reopened, updateErr := eligibilityQ.UpdateStatus(
					ctx,
					existing.ID,
					model.RequestedEligibilityStatus,
					existing.LastDecisionID,
					nil,
					now,
				)
				if updateErr != nil {
					return fmt.Errorf("%s: reopen eligibility: %w", op, updateErr)
				}

				output = FinancingOutput{Eligibility: reopened}

				return nil

			default:
				return cerr.Conflict(
					fmt.Errorf("%s: financing eligibility is already %s", op, existing.Status),
				)
			}
		})
	})
	if err != nil {
		return FinancingOutput{}, err
	}

	return output, nil
}

// DecideFinancing records an administrator decision (approve, reject, suspend,
// or revoke) on a merchant financing eligibility with an immutable Decision.
//
// Approval never activates credit sales by itself. The command is idempotent
// per command id.
func (uc *UseCase) DecideFinancing(
	ctx context.Context,
	input DecideFinancingInput,
) (DecideFinancingOutput, error) {
	const op = "merchanteligibilityuc.UseCase.DecideFinancing"

	admin, err := adminFromAuth(op, input.Auth)
	if err != nil {
		return DecideFinancingOutput{}, err
	}

	if input.MerchantProfileID.IsZero() || input.FinancingPlanID.IsZero() {
		return DecideFinancingOutput{}, cerr.InvalidArgument(
			fmt.Errorf("%s: merchant profile id and financing plan id are required", op),
		)
	}

	spec, ok := input.Action.spec()
	if !ok {
		return DecideFinancingOutput{}, cerr.InvalidArgument(fmt.Errorf("%s: unknown action %q", op, input.Action))
	}

	identity, err := uc.identity(
		op,
		"financing",
		input.Action,
		input.MerchantProfileID.String()+"/"+input.FinancingPlanID.String(),
		input.CommandID,
		input.ReasonCodes,
	)
	if err != nil {
		return DecideFinancingOutput{}, err
	}

	var output DecideFinancingOutput

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			eligibilityQ := uc.financingEligible.Tx(tx)
			decisionQ := uc.decisions.Tx(tx)

			eligibility, err := eligibilityQ.LockByMerchantAndPlan(ctx, input.MerchantProfileID, input.FinancingPlanID)
			if err != nil {
				return fmt.Errorf("%s: lock eligibility: %w", op, err)
			}

			replay, found, err := findDecisionReplay(ctx, decisionQ, identity)
			if err != nil {
				return err
			}

			if found {
				output = DecideFinancingOutput{Eligibility: eligibility, Decision: replay, Replayed: true}

				return nil
			}

			err = eligibility.Status.ValidateTransitionTo(spec.status)
			if err != nil {
				return transitionError(op, err)
			}

			now := uc.clock.Now().UTC()

			reasonCodes := append([]string{spec.financingReason}, identity.reasons...)

			decision, err := recordDecision(
				ctx,
				decisionQ,
				model.MerchantFinancingEligibilityDecisionTargetType,
				eligibility.ID.UUID(),
				spec,
				reasonCodes,
				admin,
				identity,
				now,
			)
			if err != nil {
				return fmt.Errorf("%s: %w", op, err)
			}

			updated, err := eligibilityQ.UpdateStatus(ctx, eligibility.ID, spec.status, &decision.ID, &now, now)
			if err != nil {
				return fmt.Errorf("%s: update eligibility: %w", op, err)
			}

			output = DecideFinancingOutput{Eligibility: updated, Decision: decision}

			return nil
		})
	})
	if err != nil {
		return DecideFinancingOutput{}, err
	}

	return output, nil
}

package merchanteligibilityuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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

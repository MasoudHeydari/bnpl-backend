package policymanagementuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	reminderv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/repaymentreminder/v1"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func buildHistoricalEvaluator[T any](ctx context.Context, r *Runtime, q repo.Queryer, family string, ref policy.Ref, location *time.Location) (T, error) {
	var zero T
	v, err := r.Historical(ctx, q, family, ref)
	if err != nil {
		return zero, err
	}

	selected, err := dynamicpolicy.BuildEvaluator[T](
		r.registry,
		dynamicpolicy.EvaluatorKey{
			Code: family, SchemaVersion: v.SchemaVersion, EvaluatorVersion: v.EvaluatorVersion,
		},
		ref,
		v.Configuration,
		location,
	)
	if err != nil {
		return zero, cerr.ServiceUnavailable(fmt.Errorf("build historical policy %s: %w", ref, err))
	}

	return selected, nil
}

// CurrentRepaymentReminder honors the exact assignment generation even when a
// more recent contract is deployed. Reminder terms are not repayment terms.
func (r *Runtime) CurrentRepaymentReminder(ctx context.Context, tx repo.Tx) (reminderv1.Evaluator, error) {
	c, err := r.Resolve(ctx, tx, reminderv1.FamilyCode, nil)
	if err != nil {
		return nil, err
	}

	return dynamicpolicy.BuildCandidate[reminderv1.Evaluator](r.registry, c, nil)
}

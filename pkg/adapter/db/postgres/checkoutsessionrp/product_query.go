package checkoutsessionrp

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ReplaceSelectedCreditKindAndInvalidateEvaluation persists customer credit-kind
// selection under compare-and-swap fencing.
//
// First selection (unset selected_credit_kind): sets kind without bumping generation.
// Replacement (different kind): sets kind, clears decision_id, and increments
// evaluation_generation exactly once. Same-kind no-ops must be handled by the
// caller before this UPDATE.
//
// The caller must already hold the checkout row lock in the same transaction.
func ReplaceSelectedCreditKindAndInvalidateEvaluation[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.CheckoutSessionID,
	kind model.CreditKind,
	expectedGeneration int,
	expectedDecisionID *model.DecisionID,
	now time.Time,
) (model.CheckoutSession, error) {
	const op = "checkoutsessionrp.ReplaceSelectedCreditKindAndInvalidateEvaluation"

	if !kind.IsValid() {
		return model.CheckoutSession{}, cerr.InvalidArgument(
			fmt.Errorf("%s: invalid credit kind %q", op, kind),
		)
	}

	if expectedGeneration < 1 {
		return model.CheckoutSession{}, cerr.InvalidArgument(
			fmt.Errorf("%s: expected evaluation generation must be >= 1", op),
		)
	}

	if err := postgres.RequiredTime("updated_at", now); err != nil {
		return model.CheckoutSession{}, err
	}

	// First selection: selected_credit_kind IS NULL → set kind, keep generation.
	// Replacement: selected_credit_kind IS DISTINCT FROM $2 → set kind, clear
	// Decision, bump generation once. Same-kind rows do not match (caller
	// short-circuits).
	const query = `
UPDATE checkout_sessions
SET selected_credit_kind = $2,
    decision_id = CASE
      WHEN selected_credit_kind IS NOT NULL AND selected_credit_kind IS DISTINCT FROM $2 THEN NULL
      ELSE decision_id
    END,
    evaluation_generation = CASE
      WHEN selected_credit_kind IS NOT NULL AND selected_credit_kind IS DISTINCT FROM $2 THEN evaluation_generation + 1
      ELSE evaluation_generation
    END,
    updated_at = $3
WHERE merchant_acceptance_point_id IS NULL AND id = $1
  AND status = $4
  AND evaluation_generation = $5
  AND decision_id IS NOT DISTINCT FROM $6::uuid
  AND contract_id IS NULL
  AND confirmation_attempt_id IS NULL
  AND (
    selected_credit_kind IS NULL
    OR selected_credit_kind IS DISTINCT FROM $2
  )
RETURNING` + checkoutSessionColumns

	row, err := postgres.QueryOne[model.CheckoutSession](
		ctx,
		q,
		"replace checkout selected credit kind and invalidate evaluation",
		query,
		id,
		kind,
		now,
		model.OpenCheckoutSessionStatus,
		expectedGeneration,
		expectedDecisionID,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.CheckoutSession{}, cerr.Conflict(fmt.Errorf(
				"%s: checkout credit kind selection is no longer allowed",
				op,
			))
		}

		return model.CheckoutSession{}, err
	}

	return row, nil
}

// SetPreferredCreditKind records or clears the advisory merchant preference on
// an open session. Empty kind clears the preference. Selection state is left
// untouched.
func SetPreferredCreditKind[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.CheckoutSessionID,
	kind model.CreditKind,
	now time.Time,
) (model.CheckoutSession, error) {
	const op = "checkoutsessionrp.SetPreferredCreditKind"

	if kind != "" && !kind.IsValid() {
		return model.CheckoutSession{}, cerr.InvalidArgument(
			fmt.Errorf("%s: invalid preferred credit kind %q", op, kind),
		)
	}

	if err := postgres.RequiredTime("updated_at", now); err != nil {
		return model.CheckoutSession{}, err
	}

	const query = `
UPDATE checkout_sessions
SET preferred_credit_kind = $2,
    updated_at = $3
WHERE merchant_acceptance_point_id IS NULL AND id = $1
  AND status = $4
RETURNING` + checkoutSessionColumns

	row, err := postgres.QueryOne[model.CheckoutSession](
		ctx,
		q,
		"set checkout preferred credit kind",
		query,
		id,
		kind,
		now,
		model.OpenCheckoutSessionStatus,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.CheckoutSession{}, cerr.Conflict(fmt.Errorf(
				"%s: checkout preferred credit kind update is no longer allowed",
				op,
			))
		}

		return model.CheckoutSession{}, err
	}

	return row, nil
}

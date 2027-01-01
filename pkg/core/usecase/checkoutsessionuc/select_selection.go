package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// SelectSelectionInput is the hosted customer credit-kind selection that
// creates the Decision/Offer for the chosen product.
type SelectSelectionInput struct {
	// Token is the public checkout session token from the hosted URL.
	Token model.CheckoutSessionToken
	// CreditKind is the customer-selected kind.
	CreditKind model.CreditKind
	// ExpectedEvaluationGeneration fences concurrent / delayed retries.
	ExpectedEvaluationGeneration int
}

// SelectSelectionOutput returns the session after selection and the prepared
// Offer bound to the resulting evaluation generation.
type SelectSelectionOutput struct {
	PointPlan            model.PointActivationPlanSelection
	Session              model.CheckoutSession
	EvaluationGeneration int
	Offer                Offer
}

func (i SelectSelectionInput) validate() error {
	if err := validateCheckoutSessionToken(i.Token); err != nil {
		return err
	}

	if !i.CreditKind.IsValid() {
		return validationError("INVALID", "credit_kind", "error.credit_kind_invalid")
	}

	if i.ExpectedEvaluationGeneration < 1 {
		return validationError(
			"REQUIRED",
			"expected_evaluation_generation",
			"error.expected_evaluation_generation_required",
		)
	}

	return nil
}

// SelectSelection records SelectedCreditKind, resolves financing, and creates
// the Decision/Offer. Same-kind PUT is idempotent. A different kind on an
// still-editable open session clears Decision linkage and advances
// evaluation_generation exactly once.
func (uc *UseCase) SelectSelection(
	ctx context.Context,
	input SelectSelectionInput,
) (SelectSelectionOutput, error) {
	const op = "checkoutsessionuc.UseCase.SelectSelection"

	if err := input.validate(); err != nil {
		return SelectSelectionOutput{}, err
	}

	session, err := uc.selectCustomerCreditKind(
		ctx,
		input.Token,
		input.CreditKind,
		input.ExpectedEvaluationGeneration,
	)
	if err != nil {
		return SelectSelectionOutput{}, err
	}

	prepared, offer, prepErr := uc.prepareExternalOffer(ctx, session)
	if prepErr != nil {
		return SelectSelectionOutput{}, prepErr
	}

	if prepared.DecisionID == nil || prepared.DecisionID.IsZero() {
		if offer.Outcome == DeniedOfferOutcome {
			return SelectSelectionOutput{
				Session:              prepared,
				EvaluationGeneration: prepared.EvaluationGeneration,
				Offer:                offer,
			}, nil
		}

		return SelectSelectionOutput{}, checkoutOfferNotReadyError(
			fmt.Errorf("%s: selection did not produce a financing decision", op),
		)
	}

	if offer.Outcome == ApprovedOfferOutcome {
		uc.observer.OfferPrepared(ctx, prepared.ID, *prepared.DecisionID)
	}

	return SelectSelectionOutput{
		Session:              prepared,
		EvaluationGeneration: prepared.EvaluationGeneration,
		Offer:                offer,
	}, nil
}

func (uc *UseCase) selectCustomerCreditKind(
	ctx context.Context,
	token model.CheckoutSessionToken,
	kind model.CreditKind,
	expectedGeneration int,
) (session model.CheckoutSession, err error) {
	const op = "checkoutsessionuc.UseCase.selectCustomerCreditKind"

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			checkoutSessionQ := uc.checkoutSession.Tx(tx)
			locked, lockErr := uc.lockExternalSession(ctx, tx, token)
			if lockErr != nil {
				return lockErr
			}

			if locked.Origin != model.ExternalPartnerCheckoutSessionOrigin {
				return checkoutSessionNotFoundError(fmt.Errorf(
					"%s: checkout origin is %q", op, locked.Origin,
				))
			}

			if locked.Status != model.OpenCheckoutSessionStatus {
				return checkoutSessionNotContinuableError(fmt.Errorf(
					"%s: checkout status %q", op, locked.Status,
				))
			}

			if locked.ContractID != nil && !locked.ContractID.IsZero() {
				return checkoutSessionNotContinuableError(fmt.Errorf(
					"%s: checkout already linked to a contract", op,
				))
			}

			if locked.ConfirmationAttemptID != nil && !locked.ConfirmationAttemptID.IsZero() {
				return checkoutConfirmationInProgressError(fmt.Errorf(
					"%s: confirmation owns the checkout", op,
				))
			}

			now := uc.clock.Now().UTC()
			if locked.IsExpiredAt(now) {
				return checkoutSessionExpiredError()
			}

			if locked.CustomerID == nil || locked.CustomerID.IsZero() {
				return checkoutCreditPurchaseUnavailableForPhoneError(fmt.Errorf(
					"%s: customer identity is not resolved", op,
				))
			}

			// Same-kind idempotent replay: preserve generation and Decision.
			if locked.SelectedCreditKind == kind {
				session = locked
				return nil
			}

			if locked.EvaluationGeneration != expectedGeneration {
				return checkoutCreditKindSelectionStaleError(fmt.Errorf(
					"%s: expected evaluation generation %d but session is at %d",
					op,
					expectedGeneration,
					locked.EvaluationGeneration,
				))
			}

			selected, replaceErr := checkoutSessionQ.ReplaceSelectedCreditKindAndInvalidateEvaluation(
				ctx,
				locked.ID,
				kind,
				expectedGeneration,
				locked.DecisionID,
				now,
			)
			if replaceErr != nil {
				if cerr.IsCode(replaceErr, cerr.CodeConflict) {
					return checkoutCreditKindSelectionStaleError(replaceErr)
				}

				return replaceErr
			}

			session = selected
			return nil
		})
	})

	return session, err
}

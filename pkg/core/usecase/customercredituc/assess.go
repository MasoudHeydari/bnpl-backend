package customercredituc

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/external/creditassessment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// AssessInitialLimit is a managed-policy preview, not a grant or a risk-based
// assessment. CreditRequest processing never calls it; actual risk scoring
// must consume and validate provider signals before it can be enabled.
func (uc *UseCase) AssessInitialLimit(
	ctx context.Context,
	input InitialLimitAssessmentInput,
) (InitialLimitAssessmentResult, error) {
	var selected initialcreditlimit.Policy
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var e error
			selected, e = uc.managedRuntime.CurrentInitialCredit(
				ctx,
				tx,
				model.PayInInstallmentsCreditKind,
				model.IRRCurrency,
				model.DefaultCreditAllocationScope,
				model.CreditOwnerID{},
			)
			return e
		})
	})
	if err != nil {
		return InitialLimitAssessmentResult{}, err
	}

	return uc.assessInitialLimitWithPolicy(ctx, input, selected)
}

func (uc *UseCase) assessInitialLimitWithPolicy(
	ctx context.Context,
	input InitialLimitAssessmentInput,
	selected initialcreditlimit.Policy,
) (InitialLimitAssessmentResult, error) {
	uc.observer.AssessmentStarted(ctx, input.CustomerID)

	_, err := uc.creditAssessmentClient.FetchSignals(
		ctx,
		creditassessment.FetchSignalsInput{
			CustomerID:         input.CustomerID,
			ExternalCustomerID: input.ExternalCustomerID,
			Jurisdiction:       input.Jurisdiction,
			RequestedAt:        input.RequestedAt,
		},
	)
	if err != nil {
		return InitialLimitAssessmentResult{}, err
	}

	terms := selected.Terms()
	amount := terms.DefaultAmountMinor
	if amount > terms.MaxAmountMinor {
		amount = terms.MaxAmountMinor
	}

	uc.observer.AssessmentCompleted(ctx, input.CustomerID, model.LimitSetDecisionOutcome)

	return InitialLimitAssessmentResult{
		Outcome:       model.LimitSetDecisionOutcome,
		AmountMinor:   amount,
		Currency:      terms.Currency,
		ValidFor:      terms.ValidFor,
		PolicyID:      selected.Ref().ID,
		PolicyVersion: selected.Ref().Version,
		ReasonCodes:   []string{terms.ApprovalReasonCode},
	}, nil
}

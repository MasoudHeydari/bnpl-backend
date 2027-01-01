package collectionsuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// AssessCustomerOutput reports the assessment outcome for one customer.
type AssessCustomerOutput struct {
	CustomerID            model.CustomerID
	Transition            AssessTransition
	EpisodeID             *model.DefaultEpisodeID
	OpeningDecisionID     *model.DecisionID
	ClosingDecisionID     *model.DecisionID
	HasPaymentUncertainty bool
}

// AssessCustomer evaluates and, when needed, persists default entry or recovery
// for one customer inside a single transaction.
func (uc *UseCase) AssessCustomer(
	ctx context.Context,
	customerID model.CustomerID,
) (AssessCustomerOutput, error) {
	const op = "collectionsuc.UseCase.AssessCustomer"

	if customerID.IsZero() {
		return AssessCustomerOutput{}, cerr.InternalError(fmt.Errorf("%s: customer id is required", op))
	}

	now := uc.clock.Now().UTC()
	var output AssessCustomerOutput
	output.CustomerID = customerID

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			result, assessErr := uc.assessCustomerTx(ctx, tx, customerID, now)
			if assessErr != nil {
				return assessErr
			}

			output = result
			return nil
		})
	})
	if err != nil {
		return AssessCustomerOutput{}, err
	}

	return output, nil
}

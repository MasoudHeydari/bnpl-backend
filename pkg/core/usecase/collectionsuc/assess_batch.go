package collectionsuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// AssessBatchOutput reports one periodic collections assessment run.
type AssessBatchOutput struct {
	AssessedCount  int
	DefaultedCount int
	RecoveredCount int
	SkippedCount   int
	FailedCount    int
}

// AssessBatch evaluates collections state for the next keyset page of candidates.
func (uc *UseCase) AssessBatch(ctx context.Context) (AssessBatchOutput, error) {
	const op = "collectionsuc.UseCase.AssessBatch"

	started := uc.clock.Now().UTC()
	var output AssessBatchOutput
	var customerFailures []error
	afterCustomerID := model.CustomerID{}

	for {
		var customerIDs []model.CustomerID

		err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			installmentQ := uc.installment.Conn(conn)
			rows, listErr := installmentQ.ListCollectionsAssessmentCustomerPage(
				ctx,
				started,
				afterCustomerID,
				uc.batchSize,
			)
			if listErr != nil {
				return listErr
			}

			customerIDs = rows
			return nil
		})
		if err != nil {
			uc.businessMetrics.CollectionsAssessmentJobCompleted(ctx, "failure")
			uc.businessMetrics.CollectionsAssessmentJobDuration(ctx, uc.clock.Now().UTC().Sub(started))
			return output, fmt.Errorf("%s: list assessment candidates: %w", op, err)
		}

		if len(customerIDs) == 0 {
			break
		}

		for _, customerID := range customerIDs {
			result, assessErr := uc.AssessCustomer(ctx, customerID)
			output.AssessedCount++

			if assessErr != nil {
				output.FailedCount++
				if uc.onAssessmentFailure != nil {
					uc.onAssessmentFailure(ctx, customerID, assessErr)
				}

				if len(customerFailures) < 10 {
					customerFailures = append(customerFailures, fmt.Errorf(
						"customer_id=%s: %w",
						customerID.String(),
						assessErr,
					))
				}

				continue
			}

			switch result.Transition {
			case AssessTransitionDefaulted:
				output.DefaultedCount++

			case AssessTransitionRecovered:
				output.RecoveredCount++

			default:
				output.SkippedCount++
			}
		}

		afterCustomerID = customerIDs[len(customerIDs)-1]
		if len(customerIDs) < uc.batchSize {
			break
		}
	}

	outcome := AssessBatchOutcomeLabel(output.AssessedCount, output.FailedCount)

	uc.businessMetrics.CollectionsAssessmentJobCompleted(ctx, outcome)
	uc.businessMetrics.CollectionsAssessmentJobDuration(ctx, uc.clock.Now().UTC().Sub(started))
	uc.businessMetrics.CollectionsAssessmentCustomersObserved(ctx, output.AssessedCount)
	uc.businessMetrics.CollectionsDefaulted(ctx, output.DefaultedCount)
	uc.businessMetrics.CollectionsRecovered(ctx, output.RecoveredCount)
	uc.businessMetrics.CollectionsAssessmentSkipped(ctx, output.SkippedCount)

	if len(customerFailures) > 0 {
		return output, fmt.Errorf("%s: %d customer assessments failed (first %d): %w", op, output.FailedCount, len(customerFailures), errors.Join(customerFailures...))
	}

	return output, nil
}

package repaymentreminderuc

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/shortlinkdestination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// DispatchOutput reports one reminder dispatch run.
type DispatchOutput struct {
	// CandidateCount is the number of installment candidates loaded.
	CandidateCount int

	// EligibleCustomerCount is the number of distinct customers evaluated.
	EligibleCustomerCount int

	// CreatedCount is the number of reminder requests persisted.
	CreatedCount int

	// SkippedCount is the number of customers skipped by policy or dedupe.
	SkippedCount int
}

// Dispatch evaluates due schedules and persists reminder outbox events.
//
// Customers are processed in deterministic keyset pages so every eligible
// customer-day is eventually examined even when unpaid installments remain in
// earlier pages across repeated scheduler executions.
func (uc *UseCase) Dispatch(ctx context.Context) (DispatchOutput, error) {
	const op = "repaymentreminderuc.UseCase.Dispatch"

	if strings.TrimSpace(uc.publicHost) == "" {
		return DispatchOutput{}, fmt.Errorf("%s: public host is required for reminder short links", op)
	}

	if err := shortlinkdestination.ValidatePublicHost(uc.publicHost); err != nil {
		return DispatchOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	if strings.TrimSpace(uc.repaymentDestination) == "" {
		return DispatchOutput{}, fmt.Errorf("%s: repayment destination url is required for reminder short links", op)
	}

	started := uc.clock.Now().UTC()
	loc := uc.clock.BusinessLocation()
	nowLocal := started.In(loc)
	businessDate := time.Date(
		nowLocal.Year(),
		nowLocal.Month(),
		nowLocal.Day(),
		0, 0, 0, 0,
		loc,
	)

	// Candidate discovery is intentionally broader than today's exact reminder
	// eligibility. An installment can require a notification before its due
	// date (Pre-Due lead), on its due date, or during its contractual grace
	// period / active default episode.
	//
	// Past bound: look back through the operational MaxInstallmentGracePeriodDays
	// floor so historical grace snapshots and active default episodes remain
	// discoverable. The SQL predicate also keeps longer persisted grace windows
	// and active default episodes even when due_at falls before that floor.
	//
	// Future bound: include installments due up to the largest registered
	// Checkout Policy Reminder.LeadDays. Repository queries use a half-open
	// interval [dueAtFrom, dueAtTo), so LeadDays=3 requires an exclusive upper
	// bound at the start of local day D+(LeadDays+1).
	//
	// The discovery envelope is not authorization to send. Each candidate is
	// evaluated against its originating Checkout Policy terms during the
	// customer-scoped transaction using current payment and default facts.
	dueFromLocal := businessDate.AddDate(0, 0, -int(model.MaxInstallmentGracePeriodDays))
	dueToLocal := businessDate.AddDate(0, 0, int(uc.maxReminderLeadDays)+1)
	dueAtFrom := dueFromLocal.UTC()
	dueAtTo := dueToLocal.UTC()

	var output DispatchOutput
	afterCustomerID := model.CustomerID{}

	for {
		var candidates []repo.ReminderCandidate

		err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			installmentQ := uc.installment.Conn(conn)
			rows, listErr := installmentQ.ListReminderCandidatePage(
				ctx,
				dueAtFrom,
				dueAtTo,
				businessDate,
				afterCustomerID,
				uc.batchSize,
				loc.String(),
			)
			if listErr != nil {
				return listErr
			}

			candidates = rows
			return nil
		})
		if err != nil {
			uc.businessMetrics.RepaymentReminderJobCompleted(ctx, "failure")
			uc.businessMetrics.RepaymentReminderJobDuration(ctx, uc.clock.Now().UTC().Sub(started))
			return output, fmt.Errorf("%s: list candidates: %w", op, err)
		}

		if len(candidates) == 0 {
			break
		}

		output.CandidateCount += len(candidates)
		uc.businessMetrics.RepaymentReminderCandidatesObserved(ctx, len(candidates))

		grouped := groupCandidatesByCustomer(candidates)
		pageCustomerCount := len(grouped)
		output.EligibleCustomerCount += pageCustomerCount
		uc.businessMetrics.RepaymentReminderEligibleCustomersObserved(ctx, pageCustomerCount)

		// Page by customer so every candidate installment already returned by
		// ListReminderCandidatePage is evaluated together. Multiple independent
		// notifications may be created for one customer/day; priority only
		// orders processing. Final send authority remains persistNotification.
		customerIDs := make([]model.CustomerID, 0, pageCustomerCount)
		for customerID := range grouped {
			customerIDs = append(customerIDs, customerID)
		}

		sortCustomerIDs(customerIDs)

		for _, customerID := range customerIDs {
			group := grouped[customerID]
			createdCount, skippedCount, dispatchErr := uc.dispatchCustomer(
				ctx,
				nowLocal,
				businessDate,
				customerID,
				group,
			)
			if dispatchErr != nil {
				uc.businessMetrics.RepaymentReminderJobCompleted(ctx, "failure")
				uc.businessMetrics.RepaymentReminderJobDuration(ctx, uc.clock.Now().UTC().Sub(started))
				return output, fmt.Errorf("%s: dispatch customer: %w", op, dispatchErr)
			}

			output.CreatedCount += createdCount
			output.SkippedCount += skippedCount
		}

		afterCustomerID = customerIDs[len(customerIDs)-1]
		if pageCustomerCount < uc.batchSize {
			break
		}
	}

	uc.businessMetrics.RepaymentReminderJobCompleted(ctx, "success")
	uc.businessMetrics.RepaymentReminderJobDuration(ctx, uc.clock.Now().UTC().Sub(started))

	return output, nil
}

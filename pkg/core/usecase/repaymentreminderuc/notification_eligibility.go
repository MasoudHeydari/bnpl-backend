package repaymentreminderuc

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	reminderv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/repaymentreminder/v1"
	notificationv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/defaultnotification/v1"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// loadEligibleNotifications turns discovery candidates into independent
// NotificationDecisions. Candidates already carry installment rows and
// HasUnresolvedPayment from ListReminderCandidatePage; they are not re-queried
// here. That discovery data is advisory only — persistNotification revalidates
// under locks before ShortLink/Reminder/Outbox commit.
//
// Default eligibility still runs through DefaultNoticeOnTx. An active Default
// Episode may authorize installment IDs that are not ordinary due-date
// reminders, so Default is never derived only from group.Candidates.
func (uc *UseCase) loadEligibleNotifications(
	ctx context.Context,
	nowLocal time.Time,
	businessDate time.Time,
	customerID model.CustomerID,
	candidates []repo.ReminderCandidate,
) ([]reminderv1.NotificationDecision, error) {
	const op = "repaymentreminderuc.UseCase.loadEligibleNotifications"

	var decisions []reminderv1.NotificationDecision
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			decisionQ := uc.decision.Tx(tx)

			rows := make([]model.Installment, 0, len(candidates))
			for _, candidate := range candidates {
				if candidate.Installment.CustomerID != customerID {
					continue
				}

				rows = append(rows, candidate.Installment)
			}

			leadByDecision, leadErr := uc.reminderLeadDaysByDecision(ctx, tx, decisionQ, rows)
			if leadErr != nil {
				return leadErr
			}

			facts := make([]reminderv1.InstallmentFact, 0, len(candidates))
			for _, candidate := range candidates {
				row := candidate.Installment
				if row.CustomerID != customerID {
					continue
				}

				facts = append(facts, reminderv1.InstallmentFact{
					InstallmentID:        row.ID,
					DueAt:                row.DueAt,
					GracePeriodDays:      row.GracePeriodDays,
					LeadDays:             leadByDecision[row.DecisionID],
					Status:               row.Status,
					HasUnresolvedPayment: candidate.HasUnresolvedPayment,
				})
			}

			selected, configured, e := uc.reminderPolicy(ctx, tx)
			if e != nil {
				return e
			}

			if configured {
				decisions = selected.EvaluateAll(nowLocal, businessDate, facts)
			}

			// Reserved remains informational for observability inside
			// DefaultNoticeOnTx; it must not suppress independently eligible
			// ordinary reminders. Each Default-triggering installment gets its
			// own semantic identity under the episode.
			notice, noticeErr := uc.defaultNotice.DefaultNoticeOnTx(ctx, tx, customerID, nowLocal)
			if noticeErr != nil {
				return noticeErr
			}

			if !notice.Eligible {
				return nil
			}

			episodeID := notice.EpisodeID
			for _, installmentID := range notice.InstallmentIDs {
				if installmentID.IsZero() {
					continue
				}

				decisions = append(decisions, reminderv1.NotificationDecision{
					InstallmentID: installmentID,
					ReminderType:  model.DefaultReminderType,
					TemplateID:    notificationv1.TemplateID,
					BusinessDate:  businessDate,
					PolicyVersion: notificationv1.PolicyVersion,
					EpisodeID:     &episodeID,
				})
			}

			sort.SliceStable(decisions, func(i, j int) bool {
				pi := decisions[i].ReminderType.Priority()
				pj := decisions[j].ReminderType.Priority()
				if pi != pj {
					return pi > pj
				}

				return decisions[i].InstallmentID.String() < decisions[j].InstallmentID.String()
			})

			return nil
		})
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return decisions, nil
}

// notificationStillEligible rechecks one candidate under the persistence
// transaction's locks. A negative result skips the insert; it does not
// suppress any other installment's independent notification.
func (uc *UseCase) notificationStillEligible(
	ctx context.Context,
	tx repo.Tx,
	customerID model.CustomerID,
	decision reminderv1.NotificationDecision,
) (bool, error) {
	const op = "repaymentreminderuc.UseCase.notificationStillEligible"

	// Lock order:
	//   Default path: Customer Profile (via DefaultNoticeOnTx) → Installment
	//   Ordinary path: Contract → Installment
	//
	// Contract → Installment matches cancellation (after customer) and
	// installment payment settlement. Never lock Installment then Contract:
	// cancel/settlement would deadlock. Ordinary reminders do not take the
	// customer lock; DefaultNoticeOnTx does. Taking Installment then Customer
	// deadlocks with collections assessment.
	loc := uc.clock.BusinessLocation()
	nowLocal := uc.clock.Now().In(loc)
	businessDate := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)

	if decision.ReminderType == model.DefaultReminderType {
		if decision.EpisodeID == nil {
			return false, nil
		}

		notice, noticeErr := uc.defaultNotice.DefaultNoticeOnTx(ctx, tx, customerID, nowLocal)
		if noticeErr != nil {
			return false, noticeErr
		}

		if !notice.Eligible || notice.EpisodeID != *decision.EpisodeID {
			return false, nil
		}

		installmentQ := uc.installment.Tx(tx)
		locked, err := installmentQ.LockByID(ctx, decision.InstallmentID)
		if err != nil {
			return false, fmt.Errorf("%s: lock installment: %w", op, err)
		}

		if locked.CustomerID != customerID || locked.Status.IsTerminal() {
			return false, nil
		}

		for _, id := range notice.InstallmentIDs {
			if id == locked.ID {
				return true, nil
			}
		}

		return false, nil
	}

	// Ordinary Pre-Due / DueToday / Grace* require a currently active Contract.
	// Discovery may still surface canceling-contract installments when an
	// active Default Episode exists; that path must not authorize ordinary SMS.
	//
	// READ COMMITTED: an unlocked installment read only discovers ContractID.
	// Status authority comes from locking Contract before Installment so a
	// concurrent cancel that already holds the contract row either blocks us
	// until canceling is visible, or waits behind our lock until we suppress
	// or commit against a still-active contract.
	installmentQ := uc.installment.Tx(tx)
	unlocked, err := installmentQ.GetByID(ctx, decision.InstallmentID)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return false, nil
		}

		return false, fmt.Errorf("%s: load installment: %w", op, err)
	}

	if unlocked.CustomerID != customerID || unlocked.Status.IsTerminal() {
		return false, nil
	}

	if unlocked.ContractID == nil || unlocked.ContractID.IsZero() {
		return false, nil
	}

	contractID := *unlocked.ContractID
	contractQ := uc.contract.Tx(tx)
	contractRow, err := contractQ.LockByID(ctx, contractID)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return false, nil
		}

		return false, fmt.Errorf("%s: lock contract: %w", op, err)
	}

	if contractRow.CustomerID != customerID {
		return false, nil
	}

	if !contractRow.Status.IsActive() {
		return false, nil
	}

	locked, err := installmentQ.LockByID(ctx, decision.InstallmentID)
	if err != nil {
		return false, fmt.Errorf("%s: lock installment: %w", op, err)
	}

	if locked.CustomerID != customerID || locked.Status.IsTerminal() {
		return false, nil
	}

	if locked.ContractID == nil || *locked.ContractID != contractID {
		return false, nil
	}

	paymentAttemptQ := uc.paymentAttempt.Tx(tx)
	pendingIDs, err := paymentAttemptQ.ListInstallmentIDsWithUnresolvedRepayment(
		ctx,
		customerID,
		[]model.InstallmentID{locked.ID},
	)
	if err != nil {
		return false, fmt.Errorf("%s: list unresolved payments: %w", op, err)
	}

	pending := len(pendingIDs) > 0

	if pending {
		return false, nil
	}

	decisionQ := uc.decision.Tx(tx)
	leadByDecision, leadErr := uc.reminderLeadDaysByDecision(ctx, tx, decisionQ, []model.Installment{locked})
	if leadErr != nil {
		return false, leadErr
	}

	facts := []reminderv1.InstallmentFact{{
		InstallmentID:        locked.ID,
		DueAt:                locked.DueAt,
		GracePeriodDays:      locked.GracePeriodDays,
		LeadDays:             leadByDecision[locked.DecisionID],
		Status:               locked.Status,
		HasUnresolvedPayment: pending,
	}}
	selected, configured, e := uc.reminderPolicy(ctx, tx)
	if e != nil {
		return false, e
	}

	if !configured {
		return false, nil
	}

	for _, next := range selected.EvaluateAll(nowLocal, businessDate, facts) {
		if next.InstallmentID == decision.InstallmentID &&
			next.ReminderType == decision.ReminderType &&
			next.BusinessDate.Equal(decision.BusinessDate) && next.PolicyVersion == decision.PolicyVersion {
			return true, nil
		}
	}

	return false, nil
}

func (uc *UseCase) reminderLeadDaysByDecision(
	ctx context.Context, tx repo.Tx,
	decisionQ repo.DecisionTxQueryer,
	rows []model.Installment,
) (map[model.DecisionID]uint, error) {
	const op = "repaymentreminderuc.UseCase.reminderLeadDaysByDecision"

	out := make(map[model.DecisionID]uint, len(rows))
	for _, row := range rows {
		if _, exists := out[row.DecisionID]; exists {
			continue
		}

		decision, err := decisionQ.GetByID(ctx, row.DecisionID)
		if err != nil {
			return nil, fmt.Errorf("%s: load decision %s: %w", op, row.DecisionID, err)
		}

		selected, err := uc.managedRuntime.HistoricalCheckoutForDecision(ctx, tx, uc.checkoutPolicies, decision)
		if err != nil {
			return nil, fmt.Errorf("%s: resolve checkout policy for decision %s: %w", op, row.DecisionID, err)
		}

		lead := selected.Terms().Repayment.Reminder.LeadDays
		if lead == 0 {
			return nil, fmt.Errorf("%s: checkout policy %s/%s has zero reminder lead days", op, decision.PolicyID, decision.PolicyVersion)
		}

		out[row.DecisionID] = lead
	}

	return out, nil
}

func (uc *UseCase) reminderPolicy(ctx context.Context, tx repo.Tx) (reminderv1.Evaluator, bool, error) {
	p, err := uc.managedRuntime.CurrentRepaymentReminder(ctx, tx)
	// Missing ordinary reminder policy disables only optional ordinary SMS;
	// default notifications and debt processing remain independent.
	if errors.Is(err, dynamicpolicy.ErrNotConfigured) {
		return nil, false, nil
	}

	if err != nil {
		return nil, false, err
	}

	return p, true, nil
}

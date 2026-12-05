package collectionsuc

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	notificationv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/defaultnotification/v1"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// DefaultNoticeEligibility is a transaction-scoped, read-only eligibility view.
// Reserved remains informational (active episode / pending default risk) and
// must not suppress independently eligible ordinary repayment reminders.
// Eligible means a Default SMS may be created for each InstallmentID.
type DefaultNoticeEligibility = notificationv1.Eligibility

func (uc *UseCase) DefaultNoticeOnTx(ctx context.Context, tx repo.Tx, id model.CustomerID, now time.Time) (DefaultNoticeEligibility, error) {
	customerProfileQ := uc.customerProfile.Tx(tx)
	if _, err := customerProfileQ.LockByID(ctx, id); err != nil {
		return DefaultNoticeEligibility{}, err
	}

	episodeQ := uc.defaultEpisode.Tx(tx)
	episode, err := episodeQ.GetActiveByCustomerID(ctx, id)
	if err != nil {
		if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return DefaultNoticeEligibility{}, err
		}

		installmentQ := uc.installment.Tx(tx)
		evaluation, e := uc.evaluateObligations(ctx, tx, installmentQ, id, now, false)
		return DefaultNoticeEligibility{Reserved: evaluation.IsDefaultEligible || evaluation.HasUnresolvedAdjustment}, e
	}

	result := DefaultNoticeEligibility{Reserved: true, EpisodeID: episode.ID}
	decisionQ := uc.decision.Tx(tx)
	opening, err := decisionQ.GetByID(ctx, episode.OpeningDecisionID)
	if err != nil {
		return result, err
	}

	policy, err := uc.historicalPolicy(ctx, tx, opening.PolicyID, opening.PolicyVersion)
	if err != nil {
		return result, err
	}

	installmentQ := uc.installment.Tx(tx)
	evaluation, _, err := uc.evaluateObligationsWithFacts(ctx, tx, installmentQ, id, now, true, policy)
	if err != nil {
		return result, err
	}

	triggers, err := episodeQ.ListTriggersByEpisodeID(ctx, episode.ID)
	if err != nil {
		return result, err
	}

	// Entry timing remains tied to immutable episode history (default boundary).
	// Message references current qualifying debt, never an already-paid original
	// trigger. If only within-grace due debt remains, keep the episode but
	// suppress this notice.
	result.InstallmentIDs = append(result.InstallmentIDs, evaluation.TriggerInstallmentIDs...)
	var boundary time.Time
	for _, trigger := range triggers {
		at := trigger.DefaultEligibleAt
		if at.IsZero() {
			// Historical rows / tests that only populated overdue eligibility.
			at = trigger.OverdueEligibleAt
		}

		if boundary.IsZero() || at.Before(boundary) {
			boundary = at
		}
	}

	result.Eligible = notificationv1.Eligible(now, boundary, uc.clock.BusinessLocation(), !evaluation.IsRecovered, len(result.InstallmentIDs) > 0, evaluation.HasPaymentUncertainty)
	return result, nil
}

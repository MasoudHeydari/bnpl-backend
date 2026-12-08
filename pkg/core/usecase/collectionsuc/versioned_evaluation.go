package collectionsuc

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type obligationGroup struct {
	evaluator collections.Policy
	facts     []collections.ObligationFact
}

func (uc *UseCase) versionedObligations(
	ctx context.Context,
	tx repo.Tx,
	obligations []repo.CollectionsObligation,
	now time.Time,
	currentlyDefaulted bool,
	episodePolicy collections.Policy,
) (collections.Evaluation, error) {
	const op = "collectionsuc.UseCase.versionedObligations"
	byRef := make(map[policy.Ref]int)
	groups := make([]obligationGroup, 0)
	for _, row := range obligations {
		installment := row.Installment
		ref := policy.Ref{ID: installment.CollectionsPolicyID, Version: installment.CollectionsPolicyVersion}
		if ref.ID == "" || ref.Version == "" {
			return collections.Evaluation{}, cerr.InternalError(fmt.Errorf("%s: installment %s missing collections policy identity", op, installment.ID))
		}

		index, ok := byRef[ref]
		if !ok {
			selected, err := uc.historicalPolicy(ctx, tx, ref.ID, ref.Version)
			if err != nil {
				return collections.Evaluation{}, cerr.InternalError(fmt.Errorf("%s: resolve collections policy for installment %s: %w", op, installment.ID, err))
			}

			index = len(groups)
			byRef[ref] = index
			groups = append(groups, obligationGroup{evaluator: selected})
		}

		fact := collections.FactFromUnpaidInstallment(installment, row.HasUnresolvedPayment)
		fact.HasUnresolvedAdjustment = row.HasUnresolvedAdjustment
		fact.HasUnresolvedCancellation = row.HasUnresolvedCancellation
		fact.CollectionsPolicyID = ref.ID
		fact.CollectionsPolicyVersion = ref.Version
		fact.DefaultAfterDays = installment.CollectionsDefaultAfterDays
		fact.OverdueEligibleAt = groups[index].evaluator.Boundary(installment)
		fact.DefaultEligibleAt = groups[index].evaluator.DefaultBoundary(installment)
		groups[index].facts = append(groups[index].facts, fact)
	}

	return evaluateVersionedGroups(groups, now, currentlyDefaulted, episodePolicy), nil
}

// Any group's blocks or default triggers affect the portfolio. Recovery
// requires all groups to recover AND the frozen opening decision's evaluator
// to consider the whole portfolio recovered. A future evaluator cannot make
// another generation's debt disappear or make reopening depend on today's
// policy. Group order cannot change outcomes or persisted trigger order.
func evaluateVersionedGroups(groups []obligationGroup, now time.Time, currentlyDefaulted bool, episodePolicy collections.Policy) collections.Evaluation {
	out := collections.Evaluation{
		IsRecovered:                currentlyDefaulted,
		TriggerInstallmentIDs:      []model.InstallmentID{},
		OverdueInstallmentIDs:      []model.InstallmentID{},
		UnsettledDueInstallmentIDs: []model.InstallmentID{},
	}

	var portfolio []collections.ObligationFact
	for _, group := range groups {
		evaluation := group.evaluator.Evaluate(group.facts, now, currentlyDefaulted)
		// Versioned default/recovery semantics may be more restrictive, but
		// none can mask financial uncertainty, due debt, or cancellation.
		invariants := collections.Evaluate(group.evaluator, group.facts, now, currentlyDefaulted)
		out.HasUnresolvedAdjustment = out.HasUnresolvedAdjustment || evaluation.HasUnresolvedAdjustment || invariants.HasUnresolvedAdjustment
		out.HasUnresolvedCancellation = out.HasUnresolvedCancellation || evaluation.HasUnresolvedCancellation || invariants.HasUnresolvedCancellation
		out.BlocksNewCredit = out.BlocksNewCredit || evaluation.BlocksNewCredit || invariants.BlocksNewCredit
		out.IsOverdueEligible = out.IsOverdueEligible || evaluation.IsOverdueEligible
		out.IsDefaultEligible = out.IsDefaultEligible || evaluation.IsDefaultEligible
		out.HasPaymentUncertainty = out.HasPaymentUncertainty || evaluation.HasPaymentUncertainty || invariants.HasPaymentUncertainty
		out.IsRecovered = out.IsRecovered && evaluation.IsRecovered && invariants.IsRecovered
		out.TriggerInstallmentIDs = append(out.TriggerInstallmentIDs, evaluation.TriggerInstallmentIDs...)
		out.OverdueInstallmentIDs = append(out.OverdueInstallmentIDs, evaluation.OverdueInstallmentIDs...)
		out.UnsettledDueInstallmentIDs = append(out.UnsettledDueInstallmentIDs, invariants.UnsettledDueInstallmentIDs...)
		out.UnsettledDueInstallmentIDs = append(out.UnsettledDueInstallmentIDs, evaluation.UnsettledDueInstallmentIDs...)
		if out.IsRecovered && episodePolicy != nil {
			portfolio = append(portfolio, group.facts...)
		}
	}

	if episodePolicy != nil {
		out.PolicyID, out.PolicyVersion = episodePolicy.ID(), episodePolicy.Version()
		if out.IsRecovered {
			out.IsRecovered = episodePolicy.Evaluate(portfolio, now, true).IsRecovered
		}
	}

	out.TriggerInstallmentIDs = sortedUniqueInstallments(out.TriggerInstallmentIDs)
	out.OverdueInstallmentIDs = sortedUniqueInstallments(out.OverdueInstallmentIDs)
	out.UnsettledDueInstallmentIDs = sortedUniqueInstallments(out.UnsettledDueInstallmentIDs)
	return out
}

func sortedUniqueInstallments(ids []model.InstallmentID) []model.InstallmentID {
	slices.SortFunc(ids, func(a, b model.InstallmentID) int { return strings.Compare(a.String(), b.String()) })
	return slices.Compact(ids)
}

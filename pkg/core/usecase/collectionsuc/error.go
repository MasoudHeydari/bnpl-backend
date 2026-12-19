package collectionsuc

import (
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

func newCreditUsageRestrictedError() error {
	params := cerr.MessageParams{
		"reason_code": model.CollectionsDefaultBlocksNewCreditDecisionReason,
	}

	return cerr.NewPublicWithParams(
		cerr.CodeConflict,
		"error.collections_new_credit_usage_restricted",
		params,
		nil,
		cerr.Details{
			Fields: []string{},
			Violations: []cerr.Violation{
				{
					Code:          "CONFLICT",
					MessageKey:    "error.collections_new_credit_usage_restricted",
					MessageParams: params,
					Fields:        []string{},
				},
			},
		},
	)
}

func managedCollectionsBlockFromDecision(id model.DecisionID) error {
	if id.IsZero() {
		return newCreditUsageRestrictedError()
	}

	return policymanagementuc.WithHistoricalEvidence(newCreditUsageRestrictedError(), policymanagementuc.HistoricalEvidence{
		Family:  "collections",
		Sources: []policymanagementuc.HistoricalEvidenceSource{{DecisionID: id}},
		Facts:   map[string]any{"collections_restriction_decision_id": id},
	})
}

func managedCollectionsBlockFromEvaluation(e collections.Evaluation, byID map[model.InstallmentID]repo.CollectionsObligation) error {
	sources := make([]policymanagementuc.HistoricalEvidenceSource, 0, len(e.UnsettledDueInstallmentIDs)+len(e.TriggerInstallmentIDs))
	for _, ids := range [][]model.InstallmentID{e.UnsettledDueInstallmentIDs, e.TriggerInstallmentIDs} {
		for _, id := range ids {
			if row, ok := byID[id]; ok {
				sources = append(sources, frozenCollectionsSource(row.Installment))
			}
		}
	}

	return policymanagementuc.WithHistoricalEvidence(newCreditUsageRestrictedError(), policymanagementuc.HistoricalEvidence{
		Family:  "collections",
		Sources: sources,
		Facts: map[string]any{
			"unsettled_due_installment_ids":   e.UnsettledDueInstallmentIDs,
			"default_trigger_installment_ids": e.TriggerInstallmentIDs,
			"has_payment_uncertainty":         e.HasPaymentUncertainty,
		},
	})
}

package policymanagementuc_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	v3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/managedpolicyfixture"
)

func TestDecisionEvidence_RequiresRealSelectionAndPreservesHistoricalAssignment(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(
		2026,
		12,
		8,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	ref := policy.Ref{ID: uuid.NewString(), Version: "42"}
	raw := json.RawMessage(`{"default_after_days":5,"late_fee_rate_numerator":10}`)
	runtime, store := managedpolicyfixture.NewRuntimeWithStore(t, adapterclock.NewFixed(now, time.UTC),
		managedpolicyfixture.WithCandidate(managedpolicyfixture.Candidate{
			Family: "collections", PolicyID: ref.ID, Version: ref.Version,
			Priority: 11, Configuration: raw,
		}),
	)
	origin := model.Decision{
		ID: model.DecisionID(uuid.New()), PolicyID: ref.ID, PolicyVersion: ref.Version, DecidedAt: now,
		ReasonCodes: []string{"ORIGIN_APPROVED"},
	}
	require.Error(t, runtime.RecordSelectionEvidence(ctx, fixtureTx, origin))
	require.Error(t, runtime.RecordSelectionEvidence(ctx, fixtureTx, origin, policymanagementuc.EvidenceInput{
		Family: "collections", Selection: dynamicpolicy.Selection{
			Selected: []dynamicpolicy.Candidate{{PolicyID: ref.ID, Version: ref.Version}},
		},
	}))
	require.Empty(t, store.Reasons())

	p, selection, err := runtime.CurrentCollectionsWithEvidence(ctx, fixtureTx, time.UTC)
	require.NoError(t, err)
	require.Equal(t, ref.ID, p.ID())
	require.NoError(t, runtime.RecordSelectionEvidence(ctx, fixtureTx, origin, selection))
	written := store.Reasons()
	require.Len(t, written, 1)
	require.Equal(t, "v3", written[0].RuleVersion, "must not store configuration version 42 as evaluator rule version")
	chosen := selection.Selection.Selected[0]
	require.NotEmpty(t, chosen.AssignmentID)
	require.Contains(t, string(written[0].Evidence), chosen.AssignmentID)
	require.Contains(t, string(written[0].Evidence), `"priority":11`)
	require.NotContains(t, string(written[0].Evidence), "late_fee_rate_numerator", "full configuration does not belong in evidence")

	// Activate a different candidate; historical evidence must not re-select
	// from current assignments.
	require.NoError(t, store.Add(managedpolicyfixture.Candidate{
		Family: "collections", PolicyID: uuid.NewString(), Version: "1",
		Priority: 22, Configuration: raw,
	}))
	current, _, err := runtime.CurrentCollectionsWithEvidence(ctx, fixtureTx, time.UTC)
	require.NoError(t, err)
	require.NotEqual(t, current.ID(), p.ID())
	later := model.Decision{
		ID: model.DecisionID(uuid.New()), PolicyID: ref.ID, PolicyVersion: ref.Version,
		DecidedAt: now.Add(24 * time.Hour), ReasonCodes: []string{"HISTORICAL_DEFAULT"},
	}
	originRef := policymanagementuc.HistoricalEvidenceSource{DecisionID: origin.ID, Ref: ref}
	require.NoError(t, runtime.RecordHistoricalEvidence(ctx, fixtureTx, later, policymanagementuc.HistoricalEvidence{
		Family: "collections", Sources: []policymanagementuc.HistoricalEvidenceSource{originRef, originRef},
	}))
	written = store.Reasons()
	require.Len(t, written, 2)
	require.Equal(t, "v3", written[1].RuleVersion)
	require.Contains(t, string(written[1].Evidence), chosen.AssignmentID)
	require.NotContains(t, string(written[1].Evidence), current.ID())
	require.Contains(t, string(written[1].Evidence), origin.ID.String())
	require.Contains(t, string(written[1].Evidence), `"selection_timestamp":"2026-12-08T12:00:00Z"`)
	require.Contains(t, string(written[1].Evidence), `"evaluation_timestamp":"2026-12-09T12:00:00Z"`)
}

func TestDecisionEvidence_CompiledPolicyWithoutAssignmentWritesNothing(t *testing.T) {
	t.Parallel()
	now := time.Date(
		2026,
		12,
		8,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	runtime, store := managedpolicyfixture.NewRuntimeWithStore(t, adapterclock.NewFixed(now, time.UTC))
	require.NoError(t, runtime.RecordSelectionEvidence(context.Background(), fixtureTx, model.Decision{
		ID: model.DecisionID(uuid.New()), PolicyID: "compiled_policy", PolicyVersion: "v1",
		DecidedAt: now, ReasonCodes: []string{"OK"},
	}))
	require.Empty(t, store.Reasons())
}

func TestDecisionEvidence_RecordsEveryContributingMatchOrDenial(t *testing.T) {
	t.Parallel()
	for _, composition := range []dynamicpolicy.Composition{
		dynamicpolicy.CompositionCollectMatches, dynamicpolicy.CompositionDenyOverrides,
	} {
		t.Run(string(composition), func(t *testing.T) {
			ctx := context.Background()
			now := time.Date(
				2026,
				12,
				8,
				12,
				0,
				0,
				0,
				time.UTC,
			)
			family := v3.Family()
			family.Composition = composition
			family.ClassifyEffect = func(raw json.RawMessage) (dynamicpolicy.Effect, error) {
				cfg, err := v3.DecodeConfiguration(raw)
				if cfg.DefaultAfterDays == 5 {
					return dynamicpolicy.EffectDeny, err
				}

				return dynamicpolicy.EffectAllow, err
			}
			registry, err := dynamicpolicy.NewRegistry(family)
			require.NoError(t, err)
			store := managedpolicyfixture.NewStore()
			for i, raw := range []json.RawMessage{
				json.RawMessage(`{"default_after_days":5,"late_fee_rate_numerator":10}`),
				json.RawMessage(`{"default_after_days":6,"late_fee_rate_numerator":10}`),
				json.RawMessage(`{"default_after_days":5,"late_fee_rate_numerator":10}`),
			} {
				require.NoError(t, store.Add(managedpolicyfixture.Candidate{
					Family: family.Code, PolicyID: uuid.NewString(), Version: "1",
					Priority: i + 1, Configuration: raw,
				}))
			}

			runtime, err := policymanagementuc.NewRuntime(
				store,
				registry,
				adapterclock.NewFixed(now, time.UTC),
				checkoutdecisionallocationrp.New(),
				financingplanrp.New(),
			)
			require.NoError(t, err)
			selection, err := runtime.Select(ctx, fixtureTx, family.Code, nil)
			require.NoError(t, err)
			primary := selection.Selected[0]
			d := model.Decision{
				ID: model.DecisionID(uuid.New()), PolicyID: primary.PolicyID, PolicyVersion: primary.Version,
				DecidedAt: now, ReasonCodes: []string{"POLICY_RESULT"}, Outcome: model.ApprovedDecisionOutcome,
			}
			if selection.Denied {
				d.Outcome = model.DeniedDecisionOutcome
			}

			require.NoError(t, runtime.RecordSelectionEvidence(ctx, fixtureTx, d, policymanagementuc.EvidenceInput{
				Family: family.Code, Selection: selection,
			}))
			rows := store.Reasons()
			require.Len(t, rows, 1)
			proof := string(rows[0].Evidence)
			if composition == dynamicpolicy.CompositionDenyOverrides {
				require.Equal(t, "failed", rows[0].Outcome)
				require.Len(t, selection.Denials, 2)
				for _, c := range selection.Denials {
					require.Contains(t, proof, c.AssignmentID)
				}
			} else {
				require.Equal(t, "passed", rows[0].Outcome)
				require.Len(t, selection.Selected, 3)
				for _, c := range selection.Selected {
					require.Contains(t, proof, c.AssignmentID)
				}
			}
		})
	}
}

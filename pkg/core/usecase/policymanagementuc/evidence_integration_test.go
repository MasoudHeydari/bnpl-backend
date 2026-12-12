//go:build development && integration

package policymanagementuc_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

func TestPostgreSQLDecisionEvidence_OriginalAssignmentAndAtomicRollback(t *testing.T) {
	f := newPolicyFixture(t)
	const family = "collections"
	const configuration = `{"default_after_days":5,"late_fee_rate_numerator":10}`
	policyID, versionID := f.newPublished(t, family, configuration)
	assignment := f.mustActivate(
		t,
		versionID,
		"global",
		"*",
		10,
	)
	ref := policy.Ref{ID: policyID.String(), Version: "1"}
	decisions := decisionrp.New()
	run := func(fn func(context.Context, repo.Tx) error) error {
		return f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, fn)
		})
	}
	newDecision := func(ctx context.Context, tx repo.Tx) (model.Decision, error) {
		now := f.clock.Now()
		return decisions.Tx(tx).Create(
			ctx,
			model.RestrictionDecisionType,
			model.CustomerProfileDecisionTargetType,
			uuid.New(),
			model.RestrictedDecisionOutcome,
			[]string{model.CollectionsDefaultEligibilityReachedDecisionReason},
			ref.ID,
			ref.Version,
			model.IRJurisdiction,
			model.SystemDecisionActorType,
			nil,
			nil,
			nil,
			nil,
			now,
			now,
			"",
			"",
		)
	}
	var origin model.Decision
	require.NoError(t, run(func(ctx context.Context, tx repo.Tx) error {
		d, err := newDecision(ctx, tx)
		if err != nil {
			return err
		}

		_, evidence, err := f.runtime.CurrentCollectionsWithEvidence(ctx, tx, time.UTC)
		if err != nil {
			return err
		}

		origin = d
		return f.runtime.RecordSelectionEvidence(ctx, tx, d, evidence)
	}))

	f.clock.Advance(time.Hour)
	_, replacementVersion := f.newPublished(t, family, configuration)
	replacement := f.mustActivate(
		t,
		replacementVersion,
		"global",
		"*",
		20,
	)
	writeHistorical := func(d *model.Decision, outcome error) error {
		return run(func(ctx context.Context, tx repo.Tx) error {
			var err error
			*d, err = newDecision(ctx, tx)
			if err != nil {
				return err
			}

			err = f.runtime.RecordHistoricalEvidence(ctx, tx, *d, policymanagementuc.HistoricalEvidence{
				Family:  family,
				Sources: []policymanagementuc.HistoricalEvidenceSource{{DecisionID: origin.ID, Ref: ref}},
			})
			if err != nil {
				return err
			}

			return outcome
		})
	}

	var rolledBack model.Decision
	rollback := errors.New("exercise transaction rollback")
	require.ErrorIs(t, writeHistorical(&rolledBack, rollback), rollback)
	require.Zero(t, f.scalar(t, "SELECT count(*) FROM decisions WHERE id=$1", rolledBack.ID.UUID()))
	require.Zero(t, f.scalar(t, "SELECT count(*) FROM decision_reasons WHERE decision_id=$1", rolledBack.ID.UUID()))

	var stored model.Decision
	require.NoError(t, writeHistorical(&stored, nil))
	rows, err := f.uc.DecisionEvidence(f.ctx, stored.ID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "v3", rows[0].RuleVersion)
	require.Contains(t, string(rows[0].Evidence), assignment.ID.String())
	require.NotContains(t, string(rows[0].Evidence), replacement.ID.String())
	require.Contains(t, string(rows[0].Evidence), origin.ID.String())
}

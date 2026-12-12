//go:build development && integration

package policymanagementuc_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	reminderv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/repaymentreminder/v1"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

func TestPostgreSQLPolicyMaker_FutureSnapshotCapacityAndAtomicReorder(t *testing.T) {
	f := newPolicyFixture(t)
	family := reminderv1.FamilyCode
	now := f.clock.Now()
	policyID, versionID := f.newPublished(t, family, reminderConfig)
	initial := f.mustActivate(
		t,
		versionID,
		"global",
		"*",
		10,
	)
	limit := dynamicpolicy.MaxCandidatesPerPartition
	require.Equal(t, 1000, limit, "phase-one published capacity contract")

	// Future, nonoverlapping policies all consume snapshot slots even when
	// they have the same priority and are separated by gaps.
	f.exec(
		t,
		`INSERT INTO policy_assignments
	(id,managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,priority,
	 valid_from,valid_until,created_by,created_at,updated_at)
	SELECT gen_random_uuid(),$1,$2,$3,'1','global','*',11,
	       $4::timestamptz + interval '1 day' + g * interval '1 hour',
	       $4::timestamptz + interval '1 day' + g * interval '1 hour' + interval '30 minutes',
	       'fixture',$4,$4
	FROM generate_series(1,$5::integer) g`,
		versionID,
		family,
		policyID.String(),
		now,
		limit-2,
	)

	const fixtureAssignment = `INSERT INTO policy_assignments
	(id,managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,priority,
	 valid_from,valid_until,created_by,created_at,updated_at)
	VALUES ($1,$2,$3,$4,'1','global','*',12,$5,$6,'fixture',$5,$5)`
	expiredID := uuid.New()
	f.exec(
		t,
		fixtureAssignment,
		expiredID,
		versionID,
		family,
		policyID.String(),
		now.Add(-time.Hour),
		now,
	)
	f.exec(
		t,
		fixtureAssignment,
		uuid.New(),
		versionID,
		family,
		policyID.String(),
		now.Add(time.Hour),
		now.Add(time.Hour),
	)

	asOfCount := func(at time.Time) int {
		t.Helper()
		return f.scalar(t, `SELECT count(*) FROM policy_assignments
			WHERE managed_version_id IS NOT NULL AND policy_family=$1 AND subject_type='global' AND subject_id='*'
			  AND (valid_until IS NULL OR (valid_until > $2 AND valid_until > valid_from))`, family, at)
	}
	revision := func() int {
		t.Helper()
		return f.scalar(t, `SELECT revision FROM policy_family_revisions WHERE family=$1`, family)
	}
	assignmentInput := func(offset time.Duration) policymanagementuc.AssignmentInput {
		from := now.Add(offset)
		until := from.Add(30 * time.Minute)
		return policymanagementuc.AssignmentInput{ID: uuid.New(), VersionID: versionID, Scope: "global", SubjectID: "*", Priority: 11,
			ValidFrom: from, ValidUntil: &until, Reason: "scheduled capacity verification"}
	}

	require.Equal(t, 999, asOfCount(now))
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, offset := range []time.Duration{60 * 24 * time.Hour, 61 * 24 * time.Hour} {
		in := assignmentInput(offset)
		go func() {
			<-start
			_, err := f.uc.Activate(f.ctx, in, uuid.New())
			done <- err
		}()
	}
	before := revision()
	close(start)
	a, b := <-done, <-done
	if a == nil {
		a, b = b, a
	}

	require.NoError(t, b, "one activation must consume the last slot")
	requireCode(t, a, cerr.CodeConflict)
	require.ErrorContains(t, a, "candidate capacity exceeded")
	require.Equal(t, before+1, revision(), "only the successful insertion changes revision")
	require.Equal(t, 1000, asOfCount(now))

	_, err := f.uc.Activate(f.ctx, assignmentInput(62*24*time.Hour), uuid.New())
	requireCode(t, err, cerr.CodeConflict)
	require.ErrorContains(t, err, "candidate capacity exceeded")

	// Prime the compiled snapshot, then verify both direct revision checks and
	// the consumer's choice across a successful and a rolled-back reorder.
	other := f.secondPool(t)
	chosen, err := f.resolve(other, family)
	require.NoError(t, err)
	require.Equal(t, initial.ID.String(), chosen.AssignmentID)
	reorder := func(old, replacement uuid.UUID, priority int) ([]model.ManagedPolicyAssignment, error) {
		return f.uc.Reorder(f.ctx, policymanagementuc.ReorderInput{CommandID: uuid.New(), Family: family,
			Reason: "reorder at snapshot capacity", Items: []policymanagementuc.ReorderItem{{AssignmentID: old, ReplacementID: replacement, Priority: priority}}}, uuid.New())
	}

	f.clock.Advance(time.Minute)
	before = revision()
	replacement := uuid.New()
	rows, err := reorder(initial.ID, replacement, 20)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, replacement, rows[0].ID)
	require.Equal(t, 1000, asOfCount(f.clock.Now()))
	require.Equal(t, before+2, revision(), "close and replacement each advance revision once")
	chosen, err = f.resolve(other, family)
	require.NoError(t, err)
	require.Equal(t, replacement.String(), chosen.AssignmentID)

	f.clock.Advance(time.Minute)
	before = revision()
	rows, err = reorder(replacement, expiredID, 21)
	requireCode(t, err, cerr.CodeConflict)
	require.Empty(t, rows)
	require.Equal(t, 1000, asOfCount(f.clock.Now()))
	require.Equal(t, before, revision(), "failed replacement must also roll back close and revision")
	chosen, err = f.resolve(other, family)
	require.NoError(t, err)
	require.Equal(t, replacement.String(), chosen.AssignmentID)

	_, err = f.uc.Expire(f.ctx, replacement, policymanagementuc.ExpireInput{
		CommandID: uuid.New(), ValidUntil: f.clock.Now(), Reason: "capacity release",
	}, uuid.New())
	require.NoError(t, err)
	require.Equal(t, 999, asOfCount(f.clock.Now()))
	_, err = f.uc.Activate(f.ctx, assignmentInput(62*24*time.Hour), uuid.New())
	require.NoError(t, err)
	require.Equal(t, 1000, asOfCount(f.clock.Now()))
}

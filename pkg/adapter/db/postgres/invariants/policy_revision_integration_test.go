//go:build development && integration

package invariants

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

func TestManagedPolicyRevisionUnderRealRuntimeRole(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))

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
	const family = "repayment_reminder"
	revision := func() int64 {
		t.Helper()
		var result int64
		err := f.runtime.Pool.QueryRow(f.ctx, `SELECT COALESCE((
			SELECT revision FROM bnpl.policy_family_revisions WHERE family=$1),0)`, family).Scan(&result)
		require.NoError(t, err)
		return result
	}
	policyID, versionID, assignmentID, actor := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	require.Zero(t, revision())

	// Runtime's CTE seed saves policy, version and assignment in one statement.
	// The deferrable identity guard sees both sibling writes at commit.
	_, err := f.runtime.Exec(
		f.ctx,
		`WITH p AS (
	  INSERT INTO bnpl.policies (id,family,code,name,created_by,created_at)
	  VALUES ($1,$5,'revision_fixture','Revision fixture',$4,$6) RETURNING id,family
	), v AS (
	  INSERT INTO bnpl.policy_versions
	    (id,policy_id,version,revision,schema_version,evaluator_version,configuration,
	     created_by,created_at,updated_by,updated_at,published_by,published_at)
	  SELECT $2,p.id,1,1,1,'v1','{}'::jsonb,$4,$6,$4,$6,$4,$6 FROM p RETURNING id,policy_id
	)
	INSERT INTO bnpl.policy_assignments
	  (id,managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,
	   valid_from,created_by,created_at,updated_at)
	SELECT $3,v.id,p.family,v.policy_id::text,'1','global','*',$6,$4::uuid::text,$6,$6 FROM v JOIN p ON p.id=v.policy_id`,
		policyID,
		versionID,
		assignmentID,
		actor,
		family,
		now,
	)
	require.NoError(t, err)
	require.EqualValues(t, 1, revision())

	// Legacy/statically resolved assignments and no-op updates do not alter
	// managed snapshots.
	_, err = f.runtime.Exec(f.ctx, `INSERT INTO bnpl.policy_assignments
		(policy_family,policy_id,policy_version,subject_type,subject_id,valid_from,created_by)
		VALUES ($1,'legacy','v1','global','*',$2,'fixture')`, family, now)
	require.NoError(t, err)
	_, err = f.runtime.Exec(
		f.ctx,
		`INSERT INTO bnpl.policy_assignments
		(managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,valid_from,valid_until,created_by)
		VALUES ($1,$2,$3,'1','global','*',$4,$4,'fixture')`,
		versionID,
		family,
		policyID.String(),
		now.Add(time.Hour),
	)
	require.NoError(t, err)
	_, err = f.runtime.Exec(f.ctx, `UPDATE bnpl.policy_assignments SET updated_at=$2 WHERE id=$1`,
		assignmentID, now.Add(time.Second))
	require.NoError(t, err)
	require.EqualValues(t, 1, revision())

	expire := func() error {
		_, e := f.runtime.Exec(f.ctx, `UPDATE bnpl.policy_assignments SET valid_until=$2 WHERE id=$1`,
			assignmentID, now.Add(time.Hour))
		return e
	}
	tx, err := f.admin.Begin(f.ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(f.ctx) }()
	_, err = tx.Exec(f.ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('bnpl.policy:' || $1,0))`, family)
	require.NoError(t, err)
	err = expire()
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, pgerrcode.LockNotAvailable, pgErr.Code,
		"a writer that reaches the trigger holding a row lock must fail rather than deadlock")
	require.EqualValues(t, 1, revision())
	require.NoError(t, tx.Rollback(f.ctx))

	require.NoError(t, expire())
	require.EqualValues(t, 2, revision())
	require.NoError(t, expire())
	require.EqualValues(t, 2, revision(), "replaying a row no-op does not increment")

	// Trigger and revision share rollback semantics. The deferred identity
	// constraint rejects the mismatched version at commit.
	_, err = f.runtime.Exec(
		f.ctx,
		`INSERT INTO bnpl.policy_assignments
		(managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,valid_from,created_by)
		VALUES ($1,$2,$3,'99','global','*',$4,'fixture')`,
		versionID,
		family,
		policyID.String(),
		now,
	)
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, pgerrcode.CheckViolation, pgErr.Code)
	require.EqualValues(t, 2, revision())
}

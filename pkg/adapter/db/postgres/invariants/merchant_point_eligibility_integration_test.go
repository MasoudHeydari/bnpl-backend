//go:build development && integration

package invariants

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPointEligibilityHistoryUsesExactPublishedPlanAndOwner(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))

	owner := insertAcceptancePointProfile(t, f)
	other := insertAcceptancePointProfile(t, f)
	point := insertAgreementScopePoint(t, f, owner)
	sibling := insertAgreementScopePoint(t, f, owner)
	var plan, v1, v2 uuid.UUID
	err := f.admin.QueryRow(f.ctx, `
		INSERT INTO bnpl.financing_plans (code, name, credit_kind, status, current_version, created_at, updated_at)
		SELECT 'point_eligibility_test', 'Point eligibility test', code, 'active', 1, now(), now()
		FROM bnpl.credit_kinds ORDER BY code LIMIT 1 RETURNING id`,
	).Scan(&plan)
	require.NoError(t, err)

	err = f.admin.QueryRow(f.ctx, `
		INSERT INTO bnpl.financing_plan_versions (plan_id, version, installment_count, initial_payment_required,
			schedule, created_by, created_at, published_at, published_by)
		VALUES ($1, 1, 1, false, '{}', gen_random_uuid(), now(), now(), gen_random_uuid()) RETURNING id`,
		plan,
	).Scan(&v1)
	require.NoError(t, err)

	err = f.admin.QueryRow(f.ctx, `
		INSERT INTO bnpl.financing_plan_versions (plan_id, version, installment_count, initial_payment_required,
			schedule, created_by, created_at)
		VALUES ($1, 2, 1, false, '{}', gen_random_uuid(), now()) RETURNING id`,
		plan,
	).Scan(&v2)
	require.NoError(t, err)

	actor := uuid.New()
	write := func(scope, version uuid.UUID, status string, revision int64) error {
		_, err := f.runtime.Pool.Exec(
			f.ctx,
			`INSERT INTO merchant_point_eligibility_history (acceptance_point_id, merchant_profile_id,
			financing_plan_id, financing_plan_version_id, channel, status, revision, actor_subject_id, command_id, occurred_at, source)
			VALUES ($1, $2, $3, $4, 'payment_link', $5, $6, $7, gen_random_uuid(), now(), 'administrator')`,
			point,
			scope,
			plan,
			version,
			status,
			revision,
			actor,
		)
		return err
	}

	requireConstraint(t, write(other.ID.UUID(), v1, "approved", 1), "23514", "point_eligibility_pending_owner")
	requireConstraint(t, write(owner.ID.UUID(), v2, "approved", 1), "23514", "point_eligibility_published_version")
	requireConstraint(t, write(owner.ID.UUID(), v1, "revoked", 1), "23514", "chk_point_eligibility_initial")
	require.NoError(t, write(owner.ID.UUID(), v1, "approved", 1))

	// Real PostgreSQL control axes are independent, including when the admin
	// suspension arrives while a merchant pause already exists.
	control := func(profile uuid.UUID, target any, revision int64, axis string, blocked bool) error {
		_, err := f.runtime.Pool.Exec(
			f.ctx,
			`INSERT INTO merchant_point_plan_controls(merchant_profile_id,acceptance_point_id,financing_plan_id,revision,axis,blocked,actor_subject_id,actor_tenant_id,actor_context_id,reason,command_id,occurred_at)
			 VALUES ($1,$2,$3,$4,$5,$6,gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),'test control',gen_random_uuid(),now())`,
			profile,
			target,
			plan,
			revision,
			axis,
			blocked,
		)
		return err
	}
	blocked := func() bool {
		var answer bool
		require.NoError(t, f.runtime.Pool.QueryRow(f.ctx, "SELECT bnpl.point_plan_blocked($1,$2)", point, plan).Scan(&answer))
		return answer
	}
	requireConstraint(t, control(other.ID.UUID(), point, 1, "merchant", true), "23514", "guard_merchant_point_plan_control")
	requireConstraint(t, control(owner.ID.UUID(), sibling, 1, "merchant", true), "23514", "guard_merchant_point_plan_control")
	require.False(t, blocked())
	require.NoError(t, control(owner.ID.UUID(), point, 1, "merchant", true))
	require.True(t, blocked())
	require.NoError(t, control(owner.ID.UUID(), point, 2, "administrator", true))
	require.NoError(t, control(owner.ID.UUID(), point, 3, "merchant", false))
	require.True(t, blocked())
	requireConstraint(t, control(owner.ID.UUID(), point, 4, "merchant", false), "23514", "guard_merchant_point_plan_control")
	require.NoError(t, control(owner.ID.UUID(), point, 4, "administrator", false))
	require.False(t, blocked())
	_, err = f.runtime.Pool.Exec(f.ctx, "DELETE FROM merchant_point_plan_controls WHERE acceptance_point_id=$1", point)
	requireConstraint(t, err, "42501", "")
	_, err = f.admin.Exec(f.ctx, "UPDATE bnpl.merchant_point_plan_controls SET blocked=false WHERE acceptance_point_id=$1", point)
	requireConstraint(t, err, "23514", "")

	var count int
	err = f.runtime.Pool.QueryRow(
		f.ctx,
		"SELECT count(*) FROM merchant_point_eligibility_history WHERE acceptance_point_id=$1 OR financing_plan_version_id=$2",
		sibling,
		v2,
	).Scan(&count)
	require.NoError(t, err)
	require.Zero(t, count)

	requireConstraint(t, write(owner.ID.UUID(), v1, "approved", 2), "23503", "fk_point_eligibility_predecessor")
	requireConstraint(t, write(owner.ID.UUID(), v1, "revoked", 3), "23503", "fk_point_eligibility_predecessor")
	// Moving the plan pointer cannot grant the new version, and does not
	// prevent accountable revocation of the original version.
	_, err = f.admin.Exec(
		f.ctx,
		"UPDATE bnpl.financing_plan_versions SET published_at=now(), published_by=gen_random_uuid() WHERE id=$1",
		v2,
	)
	require.NoError(t, err)
	_, err = f.admin.Exec(f.ctx, "UPDATE bnpl.financing_plans SET current_version=2 WHERE id=$1", plan)
	require.NoError(t, err)

	require.NoError(t, write(owner.ID.UUID(), v1, "revoked", 2))
	requireConstraint(t, write(owner.ID.UUID(), v1, "approved", 3), "23514", "point_eligibility_published_version")
	require.NoError(t, write(owner.ID.UUID(), v2, "approved", 1))

	_, err = f.runtime.Pool.Exec(f.ctx, "DELETE FROM merchant_point_eligibility_history WHERE acceptance_point_id=$1", point)
	requireConstraint(t, err, "42501", "")

	_, err = f.admin.Exec(f.ctx, "UPDATE bnpl.merchant_point_eligibility_history SET occurred_at=now() WHERE acceptance_point_id=$1", point)
	requireConstraint(t, err, "23514", "")
}

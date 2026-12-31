//go:build development && e2e

package e2e_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type onboardingTransientContinuationRow struct {
	CommandID   uuid.UUID
	Generation  int64
	NextAttempt time.Time
	CompletedAt *time.Time
	Disposition string
	Digest      string
}

func readOnboardingTransientContinuation(t *testing.T, f onboardingConsentFixture) onboardingTransientContinuationRow {
	t.Helper()
	var row onboardingTransientContinuationRow
	require.NoError(t, f.db.QueryRow(f.ctx, `SELECT c.command_id,q.generation,q.next_attempt_at,q.completed_at,q.disposition,c.document_sha256
FROM bnpl.merchant_onboarding_continuations q
JOIN bnpl.merchant_onboarding_consents c ON c.command_id=q.consent_command_id
WHERE q.draft_id=$1 AND c.agreement_id=$2`, f.draftID, f.master.ID).Scan(
		&row.CommandID,
		&row.Generation,
		&row.NextAttempt,
		&row.CompletedAt,
		&row.Disposition,
		&row.Digest,
	))
	return row
}

// installOnboardingTransientFault deliberately injects a server-generated
// SQLSTATE at an actual production query, not a mocked repository outcome. In
// the resolve case the read-only policy targets exactly the issued Master row;
// in the stage case a trigger aborts its activation's real write transaction.
// Both temporary objects are confined to the isolated E2E database.
func installOnboardingTransientFault(t *testing.T, f onboardingConsentFixture, code string, stage, deferred bool) func() {
	t.Helper()
	const fault = "TEST_ONBOARDING_TRANSIENT_FAULT"
	var ddl, drop string
	if stage {
		trigger := "CREATE TRIGGER test_onboarding_transient_fault BEFORE UPDATE OF status ON bnpl.agreements"
		if deferred {
			trigger = "CREATE CONSTRAINT TRIGGER test_onboarding_transient_fault AFTER UPDATE ON bnpl.agreements DEFERRABLE INITIALLY DEFERRED"
		}

		ddl = fmt.Sprintf(`CREATE FUNCTION bnpl.test_onboarding_transient_fault() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION '%s' USING ERRCODE='%s'; END; $$;
%s FOR EACH ROW WHEN (OLD.id='%s'::uuid AND NEW.status='active' AND OLD.status IS DISTINCT FROM NEW.status)
EXECUTE FUNCTION bnpl.test_onboarding_transient_fault()`, fault, code, trigger, f.master.ID)
		drop = `DROP TRIGGER test_onboarding_transient_fault ON bnpl.agreements; DROP FUNCTION bnpl.test_onboarding_transient_fault()`
	} else {
		var rls bool
		require.NoError(t, f.db.QueryRow(f.ctx, `SELECT relrowsecurity FROM pg_class WHERE oid='bnpl.agreements'::regclass`).Scan(&rls))
		require.False(t, rls, "the fault must not replace an existing security policy")
		ddl = fmt.Sprintf(`CREATE FUNCTION bnpl.test_onboarding_transient_fault() RETURNS boolean LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION '%s' USING ERRCODE='%s'; END; $$;
ALTER TABLE bnpl.agreements ENABLE ROW LEVEL SECURITY;
CREATE POLICY test_onboarding_transient_fault ON bnpl.agreements FOR SELECT
USING (CASE WHEN id='%s'::uuid THEN bnpl.test_onboarding_transient_fault() ELSE true END)`, fault, code, f.master.ID)
		drop = `DROP POLICY test_onboarding_transient_fault ON bnpl.agreements; ALTER TABLE bnpl.agreements DISABLE ROW LEVEL SECURITY; DROP FUNCTION bnpl.test_onboarding_transient_fault()`
	}

	_, err := f.db.Exec(f.ctx, ddl)
	require.NoError(t, err)
	removed := false
	remove := func() {
		t.Helper()
		if removed {
			return
		}

		_, err := f.db.Exec(context.Background(), drop)
		require.NoError(t, err)
		removed = true
	}
	t.Cleanup(remove)
	return remove
}

func TestE2E_OnboardingTransientConflictKeepsContinuationRecoverable(t *testing.T) {
	for _, tc := range []struct {
		name        string
		code        string
		stage       bool
		deferred    bool
		lockTimeout bool
		publicCode  cerr.Code
	}{
		{name: "resolve_serialization", code: "40001", publicCode: cerr.CodeConflict},
		{name: "resolve_deadlock", code: "40P01", publicCode: cerr.CodeConflict},
		{name: "resolve_connection_failure", code: "08006", publicCode: cerr.CodeServiceUnavailable},
		{name: "resolve_lock_timeout", code: "55P03", lockTimeout: true, publicCode: cerr.CodeServiceUnavailable},
		{name: "activation_serialization", code: "40001", stage: true, publicCode: cerr.CodeConflict},
		{name: "activation_commit_serialization", code: "40001", stage: true, deferred: true, publicCode: cerr.CodeConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOnboardingConsentFixture(t)
			before := readOnboardingTransientContinuation(t, f)
			require.Equal(t, "ready", before.Disposition)
			require.Nil(t, before.CompletedAt)
			require.Equal(t, f.master.Digest, before.Digest)
			var remove func()
			if tc.lockTimeout {
				remove = installOnboardingLockTimeout(t, f)
			} else {
				remove = installOnboardingTransientFault(t, f, tc.code, tc.stage, tc.deferred)
			}

			err := f.app.ProcessMerchantOnboardingContinuations(f.ctx)
			var pgErr *pgconn.PgError
			require.ErrorAs(t, err, &pgErr)
			require.Equal(t, tc.code, pgErr.Code)
			if !tc.lockTimeout {
				require.ErrorContains(t, err, "TEST_ONBOARDING_TRANSIENT_FAULT")
			}

			if tc.deferred {
				require.ErrorContains(t, err, "postgres.Conn.Tx: commit")
			}

			require.True(t, cerr.IsCode(err, tc.publicCode), "%v", err)
			remove()

			failed := readOnboardingTransientContinuation(t, f)
			t.Logf("SQLSTATE=%s disposition=%s completed=%v generation=%d next_attempt=%s", pgErr.Code, failed.Disposition, failed.CompletedAt, failed.Generation, failed.NextAttempt)
			require.Equal(t, before.CommandID, failed.CommandID)
			require.Equal(t, before.Digest, failed.Digest)
			require.Equal(t, before.Generation+1, failed.Generation)
			require.Equal(t, "ready", failed.Disposition, "transient database conflict must not terminalize or park the admitted consent")
			require.Nil(t, failed.CompletedAt)
			require.WithinDuration(t, f.clk.Now().Add(10*time.Second), failed.NextAttempt, time.Microsecond)
			var reviewCount int
			require.NoError(t, f.db.QueryRow(f.ctx, `SELECT count(*) FROM bnpl.merchant_onboarding_reviews WHERE draft_id=$1 AND status IN ('review_required','rejected')`, f.draftID).Scan(&reviewCount))
			require.Zero(t, reviewCount, "a transient infrastructure failure must not require the operator")

			// Restart the real runtime pool and use cases, without replaying the
			// HTTP acceptance or restoring any in-memory authority snapshot.
			restartOnboardingTransientPool(t, f, nil)

			f.clk.Time = failed.NextAttempt.Add(-time.Microsecond)
			require.NoError(t, f.app.ProcessMerchantOnboardingContinuations(f.ctx))
			require.Equal(t, failed, readOnboardingTransientContinuation(t, f), "no early claim before the persisted due time")
			f.clk.Time = failed.NextAttempt
			require.NoError(t, f.app.ProcessMerchantOnboardingContinuations(f.ctx))
			recovered := readOnboardingTransientContinuation(t, f)
			require.Equal(t, failed.CommandID, recovered.CommandID)
			require.Equal(t, failed.Digest, recovered.Digest)
			require.Equal(t, failed.Generation+1, recovered.Generation)
			require.Equal(t, "waiting_consent", recovered.Disposition)
			require.Nil(t, recovered.CompletedAt)

			assertOnboardingTransientRecovered(t, f)
			require.NoError(t, f.app.ProcessMerchantOnboardingContinuations(f.ctx))
			require.Equal(t, recovered, readOnboardingTransientContinuation(t, f), "waiting for the next actual consent must not poll")
		})
	}
}

func assertOnboardingTransientRecovered(t *testing.T, f onboardingConsentFixture) {
	t.Helper()
	var status model.AgreementStatus
	var agreements, consents, points, links int
	require.NoError(t, f.db.QueryRow(f.ctx, `SELECT m.status,
 (SELECT count(*) FROM bnpl.agreements WHERE merchant_profile_id=m.merchant_profile_id AND agreement_type='acceptance_point_commercial_annex'),
 (SELECT count(*) FROM bnpl.merchant_onboarding_consents WHERE merchant_profile_id=m.merchant_profile_id),
 (SELECT count(*) FROM bnpl.merchant_acceptance_points WHERE merchant_profile_id=m.merchant_profile_id),
 (SELECT count(*) FROM bnpl.merchant_payment_links WHERE merchant_profile_id=m.merchant_profile_id)
FROM bnpl.agreements m WHERE m.id=$1`, f.master.ID).Scan(&status, &agreements, &consents, &points, &links))
	require.Equal(t, model.ActiveAgreementStatus, status)
	require.Equal(t, 1, agreements, "exactly one Annex is generated")
	require.Equal(t, 1, consents, "the genuine original Master consent is retained")
	require.Equal(t, 1, points)
	require.Zero(t, links)
}

func restartOnboardingTransientPool(t *testing.T, f onboardingConsentFixture, configure func(*pgxpool.Config)) {
	t.Helper()
	old, ok := f.app.Pool.(*postgres.Pool)
	require.True(t, ok)
	cfg := old.Config().Copy()
	if cfg.ConnConfig.RuntimeParams != nil {
		delete(cfg.ConnConfig.RuntimeParams, "lock_timeout")
	}

	if configure != nil {
		configure(cfg)
	}

	fresh, err := postgres.NewPool(f.ctx, cfg)
	require.NoError(t, err)
	f.app.Pool = fresh
	require.NoError(t, old.Close())
	f.app.UseCases, err = f.app.NewUseCases()
	require.NoError(t, err)
}

// Hold a real conflicting table lock on an independent admin connection, not
// a fabricated lock-error response. The worker's scoped agreement read waits
// until its actual runtime-connection lock_timeout expires.
func installOnboardingLockTimeout(t *testing.T, f onboardingConsentFixture) func() {
	t.Helper()
	restartOnboardingTransientPool(t, f, func(cfg *pgxpool.Config) {
		if cfg.ConnConfig.RuntimeParams == nil {
			cfg.ConnConfig.RuntimeParams = make(map[string]string)
		}

		cfg.ConnConfig.RuntimeParams["lock_timeout"] = "250ms"
	})
	tx, err := f.db.Begin(f.ctx)
	require.NoError(t, err)
	removed := false
	remove := func() {
		t.Helper()
		if removed {
			return
		}

		require.NoError(t, tx.Rollback(context.Background()))
		removed = true
	}
	t.Cleanup(remove)
	_, err = tx.Exec(f.ctx, "LOCK TABLE bnpl.agreements IN ACCESS EXCLUSIVE MODE")
	require.NoError(t, err)
	return remove
}

// Interrupt only after the real claim callback has committed. The underlying
// concrete PostgreSQL pool remains responsible for cancellation/error mapping.
type onboardingCancelAfterClaimPool struct {
	repo.Pool
	cancel context.CancelFunc
	calls  int
}

func (p *onboardingCancelAfterClaimPool) Conn(ctx context.Context, handler repo.ConnHandler) error {
	p.calls++
	if p.calls == 2 {
		p.cancel()
	}

	return p.Pool.Conn(ctx, handler)
}

func TestE2E_OnboardingContinuationClaimSurvivesCancellationAndFinishFailure(t *testing.T) {
	for _, mode := range []string{"canceled_resolve", "finish_failed"} {
		t.Run(mode, func(t *testing.T) {
			f := newOnboardingConsentFixture(t)
			before := readOnboardingTransientContinuation(t, f)
			var err error
			if mode == "canceled_resolve" {
				workerCtx, cancel := context.WithCancel(f.ctx)
				defer cancel()
				original := f.app.Pool
				fault := &onboardingCancelAfterClaimPool{Pool: original, cancel: cancel}
				f.app.Pool = fault
				err = f.app.ProcessMerchantOnboardingContinuations(workerCtx)
				f.app.Pool = original
				require.ErrorIs(t, err, context.Canceled)
				require.GreaterOrEqual(t, fault.calls, 2)
			} else {
				_, err = f.db.Exec(f.ctx, fmt.Sprintf(`CREATE FUNCTION bnpl.test_onboarding_finish_fault() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'TEST_ONBOARDING_FINISH_FAULT' USING ERRCODE='40001'; END; $$;
CREATE TRIGGER test_onboarding_finish_fault BEFORE UPDATE ON bnpl.merchant_onboarding_continuations
FOR EACH ROW WHEN (OLD.draft_id='%s'::uuid AND OLD.generation=NEW.generation AND NEW.disposition='waiting_consent')
EXECUTE FUNCTION bnpl.test_onboarding_finish_fault()`, f.draftID))
				require.NoError(t, err)
				removed := false
				remove := func() {
					t.Helper()
					if removed {
						return
					}

					_, err := f.db.Exec(context.Background(), `DROP TRIGGER test_onboarding_finish_fault ON bnpl.merchant_onboarding_continuations; DROP FUNCTION bnpl.test_onboarding_finish_fault()`)
					require.NoError(t, err)
					removed = true
				}
				t.Cleanup(remove)
				err = f.app.ProcessMerchantOnboardingContinuations(f.ctx)
				var pgErr *pgconn.PgError
				require.ErrorAs(t, err, &pgErr)
				require.Equal(t, "40001", pgErr.Code)
				require.ErrorContains(t, err, "TEST_ONBOARDING_FINISH_FAULT")
				remove()
				// The actual stage committed, while only finish was rejected.
				assertOnboardingTransientRecovered(t, f)
			}

			leased := readOnboardingTransientContinuation(t, f)
			require.Equal(t, before.CommandID, leased.CommandID)
			require.Equal(t, before.Generation+1, leased.Generation)
			require.Equal(t, "ready", leased.Disposition)
			require.Nil(t, leased.CompletedAt)
			require.WithinDuration(t, f.clk.Now().Add(2*time.Minute), leased.NextAttempt, time.Microsecond)
			restartOnboardingTransientPool(t, f, nil)
			f.clk.Time = leased.NextAttempt.Add(-time.Microsecond)
			require.NoError(t, f.app.ProcessMerchantOnboardingContinuations(f.ctx))
			require.Equal(t, leased, readOnboardingTransientContinuation(t, f))
			f.clk.Time = leased.NextAttempt
			require.NoError(t, f.app.ProcessMerchantOnboardingContinuations(f.ctx))
			recovered := readOnboardingTransientContinuation(t, f)
			require.Equal(t, before.CommandID, recovered.CommandID)
			require.Equal(t, before.Digest, recovered.Digest)
			require.Equal(t, leased.Generation+1, recovered.Generation)
			require.Equal(t, "waiting_consent", recovered.Disposition)
			require.Nil(t, recovered.CompletedAt)
			assertOnboardingTransientRecovered(t, f)
		})
	}
}

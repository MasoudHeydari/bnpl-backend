-- EXPLAIN (ANALYZE, BUFFERS) for the Policy Maker runtime hot paths.
--
-- Usage (after a load run so the schema is populated):
--   psql "$COLLECTIONS_TEST_DATABASE_URL" \
--     -v schema=policy_it_<uuid> -v owner=<credit_owner_uuid> \
--     -f scripts/test/policy-maker-load/explain.sql
--
-- The Go load profile already writes the same plans to
-- results/*.explain.txt; this file is for ad-hoc inspection of a database.
-- The statements mirror pkg/adapter/db/postgres/managedpolicyrp/repo.go.

SET search_path TO :"schema";
BEGIN;

\echo '== RuntimeRevision'
EXPLAIN (ANALYZE, BUFFERS)
SELECT COALESCE((
    SELECT revision FROM policy_family_revisions
    WHERE family = 'repayment_reminder'
), 0) AS revision;

\echo '== RuntimeCandidates: global scope (cached per family revision)'
EXPLAIN (ANALYZE, BUFFERS)
SELECT
    a.id,
    a.managed_version_id,
    a.policy_family,
    a.policy_id,
    a.policy_version,
    a.subject_type,
    a.subject_id,
    a.priority,
    a.reason,
    a.valid_from,
    a.valid_until,
    a.created_by,
    a.created_at,
    a.updated_at,
    v.schema_version,
    v.evaluator_version,
    v.configuration,
    v.conditions
FROM policy_assignments a JOIN policy_versions v ON v.id = a.managed_version_id JOIN policies p ON p.id = v.policy_id
WHERE
    a.policy_family = 'initial_credit_limit' AND a.subject_type = 'global' AND a.subject_id = '*'
    AND (a.valid_until IS NULL OR (a.valid_until > now() AND a.valid_until > a.valid_from))
    AND v.published_at IS NOT NULL AND p.family = a.policy_family
ORDER BY a.priority DESC, a.id LIMIT 1001;

\echo '== RuntimeCandidates: credit_owner scope (every request)'
EXPLAIN (ANALYZE, BUFFERS)
SELECT
    a.id,
    a.managed_version_id,
    a.policy_family,
    a.policy_id,
    a.policy_version,
    a.subject_type,
    a.subject_id,
    a.priority,
    a.reason,
    a.valid_from,
    a.valid_until,
    a.created_by,
    a.created_at,
    a.updated_at,
    v.schema_version,
    v.evaluator_version,
    v.configuration,
    v.conditions
FROM policy_assignments a JOIN policy_versions v ON v.id = a.managed_version_id JOIN policies p ON p.id = v.policy_id
WHERE
    a.policy_family = 'initial_credit_limit' AND a.subject_type = 'credit_owner' AND a.subject_id = :'owner'
    AND (a.valid_until IS NULL OR (a.valid_until > now() AND a.valid_until > a.valid_from))
    AND v.published_at IS NOT NULL AND p.family = a.policy_family
ORDER BY a.priority DESC, a.id LIMIT 1001;

\echo '== OwnerGroup membership lookup'
EXPLAIN (ANALYZE, BUFFERS)
SELECT COALESCE((
    SELECT g.code FROM credit_eligibility_entries e
    JOIN
        LATERAL (
            SELECT group_code FROM credit_group_memberships
            WHERE eligibility_id = e.id
            ORDER BY version DESC LIMIT 1
        ) m
        ON true
    JOIN credit_groups g ON g.code = m.group_code AND g.enabled
    WHERE e.credit_owner_id = :'owner'::uuid
), '') AS code;

-- Late-fee claim (installmentrp.ClaimOverdueForLateFee): the SQL lives inside
-- the Go function. The load profile captures and replays it through a pgx
-- tracer; copy the statement from results/*.explain.txt or enable
-- auto_explain (log_min_duration=0, log_analyze=on) to see it on real data.

ROLLBACK;

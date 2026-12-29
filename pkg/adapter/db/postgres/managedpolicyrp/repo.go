// Package managedpolicyrp persists Policy Maker definitions and effective intervals.
package managedpolicyrp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Repo is stateless and shared across use cases.
type Repo struct{}

var _ repo.ManagedPolicy = (*Repo)(nil)

func New() *Repo { return &Repo{} }
func (r *Repo) Conn(c repo.Conn) repo.ManagedPolicyReader {
	return reader[*postgres.Conn]{postgres.MustConn(c)}
}
func (r *Repo) Tx(t repo.Tx) repo.ManagedPolicyTx {
	return txQueryer{reader[*postgres.Tx]{postgres.MustTx(t)}}
}

type reader[Q postgres.Queryer] struct{ q Q }
type txQueryer struct{ reader[*postgres.Tx] }

const policyColumns = "id,family,code,name,created_by,created_at"
const versionColumns = "id,policy_id,version,revision,schema_version,evaluator_version,configuration,conditions,created_by,created_at,updated_at,updated_by,published_at,published_by"
const assignmentColumns = "id,managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,priority,reason,valid_from,valid_until,created_by,created_at,updated_at"

func (r reader[Q]) GetPolicy(ctx context.Context, id uuid.UUID) (model.ManagedPolicy, error) {
	return postgres.QueryOne[model.ManagedPolicy](ctx, r.q, "get managed policy", "SELECT "+policyColumns+" FROM policies WHERE id=$1", id)
}
func (r reader[Q]) ListPolicies(ctx context.Context, after uuid.UUID, limit int) ([]model.ManagedPolicy, error) {
	return postgres.QueryAll[model.ManagedPolicy](ctx, r.q, "list managed policies", "SELECT "+policyColumns+" FROM policies WHERE id>$1 ORDER BY id LIMIT $2", after, limit)
}
func (r reader[Q]) GetVersion(ctx context.Context, id uuid.UUID) (model.ManagedPolicyVersion, error) {
	return postgres.QueryOne[model.ManagedPolicyVersion](ctx, r.q, "get managed policy version", "SELECT "+versionColumns+" FROM policy_versions WHERE id=$1", id)
}
func (r reader[Q]) ListVersions(ctx context.Context, id uuid.UUID, after, limit int) ([]model.ManagedPolicyVersion, error) {
	return postgres.QueryAll[model.ManagedPolicyVersion](ctx, r.q, "list managed policy versions", "SELECT "+versionColumns+" FROM policy_versions WHERE policy_id=$1 AND version>$2 ORDER BY version LIMIT $3", id, after, limit)
}
func (r reader[Q]) GetAssignment(ctx context.Context, id uuid.UUID) (model.ManagedPolicyAssignment, error) {
	return postgres.QueryOne[model.ManagedPolicyAssignment](ctx, r.q, "get managed assignment", "SELECT "+assignmentColumns+" FROM policy_assignments WHERE id=$1 AND managed_version_id IS NOT NULL", id)
}
func (r reader[Q]) ListAssignments(ctx context.Context, after uuid.UUID, limit int) ([]model.ManagedPolicyAssignment, error) {
	return postgres.QueryAll[model.ManagedPolicyAssignment](ctx, r.q, "list managed assignments", "SELECT "+assignmentColumns+" FROM policy_assignments WHERE managed_version_id IS NOT NULL AND id>$1 ORDER BY id LIMIT $2", after, limit)
}
func (r reader[Q]) Candidates(ctx context.Context, family, scope, subject string, now time.Time) ([]model.ManagedPolicyCandidate, error) {
	// The scope index bounds the scan; predicates are evaluated by Go, not SQL.
	const query = `SELECT a.id,a.managed_version_id,a.policy_family,a.policy_id,a.policy_version,a.subject_type,a.subject_id,a.priority,a.reason,
        a.valid_from,a.valid_until,a.created_by,a.created_at,a.updated_at,v.schema_version,v.evaluator_version,v.configuration,v.conditions
 FROM policy_assignments a JOIN policy_versions v ON v.id=a.managed_version_id JOIN policies p ON p.id=v.policy_id
 WHERE a.policy_family=$1 AND a.subject_type=$2 AND a.subject_id=$3 AND a.valid_from<=$4 AND (a.valid_until IS NULL OR a.valid_until>$4) AND v.published_at IS NOT NULL AND p.family=a.policy_family ORDER BY a.priority DESC,a.id LIMIT 1001`
	return postgres.QueryAll[model.ManagedPolicyCandidate](ctx, r.q, "resolve managed policies", query, family, scope, subject, now)
}
func (r txQueryer) LockFamily(ctx context.Context, family string, exclusive bool) error {
	// A transaction-scoped lock fences new assignment insertion as well as
	// existing rows. Readers share the lock; no unrelated family is blocked.
	query := "SELECT pg_advisory_xact_lock_shared(hashtextextended('bnpl.policy:' || $1,0))"
	if exclusive {
		query = "SELECT pg_advisory_xact_lock(hashtextextended('bnpl.policy:' || $1,0))"
	}

	_, err := r.q.Exec(ctx, query, family)
	return postgres.MapError(err)
}
func (r txQueryer) InsertPolicy(ctx context.Context, p model.ManagedPolicy) error {
	return r.exec(ctx, "INSERT INTO policies ("+policyColumns+") VALUES ($1,$2,$3,$4,$5,$6)", p.ID, p.Family, p.Code, p.Name, p.CreatedBy, p.CreatedAt)
}
func (r txQueryer) InsertVersion(ctx context.Context, v model.ManagedPolicyVersion) error {
	return r.exec(ctx, `INSERT INTO policy_versions (id,policy_id,version,revision,schema_version,evaluator_version,configuration,conditions,created_by,created_at,updated_at,updated_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, v.ID, v.PolicyID, v.Version, v.Revision, v.SchemaVersion, v.EvaluatorVersion, v.Configuration, v.Conditions, v.CreatedBy, v.CreatedAt, v.UpdatedAt, v.UpdatedBy)
}
func (r txQueryer) UpdateDraft(ctx context.Context, v model.ManagedPolicyVersion, expected int) error {
	return r.exec(ctx, `UPDATE policy_versions SET configuration=$2,conditions=$3,revision=revision+1,updated_at=$4,updated_by=$6 WHERE id=$1 AND revision=$5 AND published_at IS NULL`, v.ID, v.Configuration, v.Conditions, v.UpdatedAt, expected, v.UpdatedBy)
}
func (r txQueryer) Publish(ctx context.Context, id uuid.UUID, expected int, actor uuid.UUID, now time.Time) error {
	return r.exec(ctx, `UPDATE policy_versions SET published_at=$3,published_by=$4,updated_at=$3,revision=revision+1 WHERE id=$1 AND revision=$2 AND published_at IS NULL`, id, expected, now, actor)
}
func (r txQueryer) InsertAssignment(ctx context.Context, a model.ManagedPolicyAssignment) error {
	// The assignment trigger owns the atomic family revision bump.
	return r.exec(
		ctx,
		`INSERT INTO policy_assignments
        (id,managed_version_id,policy_family,policy_id,policy_version,subject_type,subject_id,priority,
         reason,source,valid_from,valid_until,created_by,created_at,updated_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'policy_maker',$10,$11,$12,$13,$14)`,
		a.ID,
		a.VersionID,
		a.Family,
		a.PolicyID,
		a.PolicyVersion,
		a.Scope,
		a.SubjectID,
		a.Priority,
		a.Reason,
		a.ValidFrom,
		a.ValidUntil,
		a.CreatedBy,
		a.CreatedAt,
		a.UpdatedAt,
	)
}
func (r txQueryer) CloseAssignment(ctx context.Context, id uuid.UUID, until, now time.Time) error {
	return r.exec(
		ctx,
		`UPDATE policy_assignments SET valid_until=$2,updated_at=$3
 WHERE id=$1 AND managed_version_id IS NOT NULL AND valid_from<=$2 AND (valid_until IS NULL OR valid_until>$2)`,
		id,
		until,
		now,
	)
}
func (r txQueryer) HasPriorityConflict(ctx context.Context, a model.ManagedPolicyAssignment) (bool, error) {
	type result struct {
		Exists bool `db:"exists"`
	}
	v, err := postgres.QueryOne[result](ctx, r.q, "check managed policy precedence", `SELECT EXISTS (SELECT 1 FROM policy_assignments WHERE managed_version_id IS NOT NULL AND policy_family=$1 AND subject_type=$2 AND subject_id=$3 AND priority=$4 AND tstzrange(valid_from,valid_until,'[)') && tstzrange($5,$6,'[)')) AS exists`, a.Family, a.Scope, a.SubjectID, a.Priority, a.ValidFrom, a.ValidUntil)
	return v.Exists, err
}

func (r txQueryer) CountRuntimeCandidates(ctx context.Context, family, scope, subject string, asOf time.Time) (int, error) {
	type result struct {
		Count int `db:"count"`
	}
	// The Write side only distinguishes "room left" from "at/over capacity".
	// Use the very same predicate as RuntimeCandidates to keep both in sync.
	const query = `SELECT count(*)::int AS count FROM (SELECT 1` + runtimeCandidateSet + ` LIMIT $5) candidates`
	v, err := postgres.QueryOne[result](
		ctx,
		r.q,
		"count managed policy snapshot candidates",
		query,
		family,
		scope,
		subject,
		asOf,
		dynamicpolicy.MaxCandidatesPerPartition,
	)
	return v.Count, err
}
func (r txQueryer) InsertDecisionReason(ctx context.Context, d model.DecisionReason) error {
	return r.exec(ctx, `INSERT INTO decision_reasons (decision_id,sequence_no,reason_code,rule_code,rule_version,evaluation_outcome,evidence,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, d.DecisionID, d.Sequence, d.Code, d.RuleCode, d.RuleVersion, d.Outcome, d.Evidence, d.CreatedAt)
}
func (r txQueryer) exec(ctx context.Context, query string, args ...any) error {
	n, err := r.q.Exec(ctx, query, args...)
	if err != nil {
		if postgres.IsUniqueViolation(err, "") {
			return cerr.Conflict(err)
		}

		return postgres.MapError(err)
	}

	if n != 1 {
		return cerr.Conflict(fmt.Errorf("managed policy transition changed %d rows", n))
	}

	return nil
}

// RuntimeRevision is a single indexed scalar lookup. A family with no
// assignment has revision zero; publication alone does not affect runtime.
func (r reader[Q]) RuntimeRevision(ctx context.Context, family string) (int64, error) {
	type row struct {
		Revision int64 `db:"revision"`
	}
	v, err := postgres.QueryOne[row](ctx, r.q, "read policy family revision", `SELECT COALESCE((SELECT revision FROM policy_family_revisions WHERE family=$1),0) AS revision`, family)
	return v.Revision, err
}

// runtimeCandidateSet is shared by snapshot reads and the write-side capacity
// check; a future interval still occupies a slot until expiration.
const runtimeCandidateSet = `
 FROM policy_assignments a JOIN policy_versions v ON v.id=a.managed_version_id JOIN policies p ON p.id=v.policy_id
 WHERE a.managed_version_id IS NOT NULL AND a.policy_family=$1 AND a.subject_type=$2 AND a.subject_id=$3
   AND (a.valid_until IS NULL OR (a.valid_until>$4 AND a.valid_until>a.valid_from))
   AND v.published_at IS NOT NULL AND p.family=a.policy_family`

// RuntimeCandidates includes future intervals and excludes empty/closed ones.
func (r reader[Q]) RuntimeCandidates(ctx context.Context, family, scope, subject string, now time.Time) ([]model.ManagedPolicyCandidate, error) {
	const query = `SELECT a.id,a.managed_version_id,a.policy_family,a.policy_id,a.policy_version,a.subject_type,a.subject_id,a.priority,a.reason,
        a.valid_from,a.valid_until,a.created_by,a.created_at,a.updated_at,v.schema_version,v.evaluator_version,v.configuration,v.conditions` +
		runtimeCandidateSet + ` ORDER BY a.priority DESC,a.id LIMIT $5`
	// The extra row is deliberately retained; Runtime rejects overflow.
	return postgres.QueryAll[model.ManagedPolicyCandidate](
		ctx,
		r.q,
		"load policy runtime snapshot",
		query,
		family,
		scope,
		subject,
		now,
		dynamicpolicy.MaxCandidatesPerPartition+1,
	)
}

// LockCommand serializes the same idempotency key even across families.
// This lock is always acquired after the family lock.
func (r txQueryer) LockCommand(ctx context.Context, operation string, id uuid.UUID) error {
	_, err := r.q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('bnpl.policy.command:' || $1 || ':' || $2,0))`, operation, id.String())
	return postgres.MapError(err)
}
func (r txQueryer) GetCommandReceipt(ctx context.Context, operation string, id uuid.UUID) (model.PolicyCommandReceipt, error) {
	return postgres.QueryOne[model.PolicyCommandReceipt](ctx, r.q, "get policy command receipt", `SELECT fingerprint,response FROM policy_command_receipts WHERE operation=$1 AND command_id=$2`, operation, id)
}
func (r txQueryer) InsertCommandReceipt(ctx context.Context, operation string, id, actor, target uuid.UUID, fingerprint string, response json.RawMessage) error {
	return r.exec(ctx, `INSERT INTO policy_command_receipts (operation,command_id,actor_id,target_id,fingerprint,response) VALUES ($1,$2,$3,$4,$5,$6)`, operation, id, actor, target, fingerprint, response)
}

// GetPublishedVersion resolves the exact immutable historical reference even
// when its assignment has expired or a newer version is active.
func (r reader[Q]) GetPublishedVersion(ctx context.Context, family string, id uuid.UUID, version int) (model.ManagedPolicyVersion, error) {
	return postgres.QueryOne[model.ManagedPolicyVersion](ctx, r.q, "resolve historical policy version", `SELECT `+versionColumns+` FROM policy_versions WHERE policy_id=$1 AND version=$2 AND published_at IS NOT NULL AND EXISTS (SELECT 1 FROM policies WHERE id=$1 AND family=$3)`, id, version, family)
}

// ScopeExists resolves only internal reference identities. No arbitrary table
// or external identity may be supplied by an administrative request.
func (r reader[Q]) ScopeExists(ctx context.Context, scope, subject string) (bool, error) {
	if scope == "global" {
		return subject == "*", nil
	}

	if scope == dynamicpolicy.SalesChannelTypeScope {
		return model.SalesChannelKind(subject).IsOnline(), nil
	}

	var query string
	switch scope {
	case "credit_owner":
		query = "SELECT EXISTS(SELECT 1 FROM credit_owners WHERE id=$1::uuid) AS exists"

	case "credit_group":
		query = "SELECT EXISTS(SELECT 1 FROM credit_groups WHERE code=$1) AS exists"

	case "merchant_acceptance_point":
		query = "SELECT EXISTS(SELECT 1 FROM merchant_acceptance_points WHERE id=$1::uuid) AS exists"

	case "merchant_profile":
		query = "SELECT EXISTS(SELECT 1 FROM merchant_profiles WHERE id=$1::uuid) AS exists"

	default:
		return false, nil
	}

	type row struct {
		Exists bool `db:"exists"`
	}
	v, err := postgres.QueryOne[row](ctx, r.q, "validate policy scope", query, subject)
	return v.Exists, err
}

// OwnerGroup reads the latest verified eligibility membership. Callers must
// hold the existing shared membership configuration fence before owner locks.
func (r reader[Q]) OwnerGroup(ctx context.Context, owner model.CreditOwnerID) (string, error) {
	type row struct {
		Code string `db:"code"`
	}
	v, err := postgres.QueryOne[row](ctx, r.q, "resolve verified credit group", `SELECT COALESCE((SELECT g.code FROM credit_eligibility_entries e JOIN LATERAL (SELECT group_code FROM credit_group_memberships WHERE eligibility_id=e.id ORDER BY version DESC LIMIT 1) m ON true JOIN credit_groups g ON g.code=m.group_code AND g.enabled WHERE e.credit_owner_id=$1),'') AS code`, owner)
	return v.Code, err
}
func (r txQueryer) LockMembershipConfiguration(ctx context.Context) error {
	// Reuse the pre-existing credit allocation fence; group writers already
	// take the exclusive counterpart. Phase 2 will replace this global fence.
	type row struct {
		Revision int64 `db:"revision"`
	}
	_, err := postgres.QueryOne[row](ctx, r.q, "fence credit membership", `SELECT revision FROM credit_allocation_control WHERE id=1 FOR SHARE`)
	return err
}

// HasDraftEditor is backed by the immutable successful edit receipts.
func (r txQueryer) HasDraftEditor(ctx context.Context, versionID, actor uuid.UUID) (bool, error) {
	type row struct {
		Exists bool `db:"exists"`
	}
	v, err := postgres.QueryOne[row](ctx, r.q, "check draft editor", `SELECT EXISTS(SELECT 1 FROM policy_command_receipts WHERE operation='edit_draft' AND target_id=$1 AND actor_id=$2) AS exists`, versionID, actor)
	return v.Exists, err
}

func (r reader[Q]) ListDecisionReasons(ctx context.Context, id model.DecisionID) ([]model.DecisionReason, error) {
	return postgres.QueryAll[model.DecisionReason](ctx, r.q, "read decision reasons", `SELECT decision_id,sequence_no,reason_code,rule_code,rule_version,evaluation_outcome,evidence,created_at FROM decision_reasons WHERE decision_id=$1 ORDER BY sequence_no`, id)
}

func (r reader[Q]) OriginalDecisionEvidence(ctx context.Context, ids []model.DecisionID) ([]model.DecisionReason, error) {
	uuids := make([]uuid.UUID, len(ids))
	for i, id := range ids {
		uuids[i] = id.UUID()
	}

	return postgres.QueryAll[model.DecisionReason](
		ctx,
		r.q,
		"read frozen decision evidence",
		`SELECT decision_id,sequence_no,reason_code,rule_code,rule_version,evaluation_outcome,evidence,created_at
 FROM decision_reasons WHERE decision_id = ANY($1::uuid[]) AND sequence_no=1 ORDER BY decision_id`,
		uuids,
	)
}

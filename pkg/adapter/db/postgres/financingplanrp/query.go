package financingplanrp

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// planColumns is the shared plan projection used by all queries.
const planColumns = `
	id,
	code,
	name,
	credit_kind,
	status,
	current_version,
	catalog_visible,
	catalog_requestable,
	created_at,
	updated_at
`

// versionColumns is the shared version projection used by all queries.
const versionColumns = `
	id,
	plan_id,
	version,
	installment_count,
	initial_payment_required,
	schedule,
	created_by,
	created_at,
	published_at,
	published_by
`

const uniquePlanCodeConstraint = "uq_financing_plans_code"

// Create inserts a new plan and returns the persisted row. A duplicate code is
// reported as a conflict.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	code string,
	name string,
	creditKind model.CreditKind,
	status model.FinancingPlanStatus,
	catalog model.FinancingPlanCatalogRule,
	createdAt time.Time,
) (model.FinancingPlan, error) {
	const op = "financingplanrp.Create"

	if !status.IsValid() {
		return model.FinancingPlan{}, fmt.Errorf("%s: %w", op, model.ErrInvalidFinancingPlanStatus)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"created_at": createdAt})
	if err != nil {
		return model.FinancingPlan{}, err
	}

	const query = `
INSERT INTO financing_plans (
	code,
	name,
	credit_kind,
	status,
	current_version,
	catalog_visible,
	catalog_requestable,
	created_at,
	updated_at
)
VALUES ($1, $2, $3, $4, 0, $5, $6, $7, $7)
RETURNING` + planColumns

	plan, err := postgres.QueryOne[model.FinancingPlan](
		ctx,
		q,
		"create financing plan",
		query,
		code,
		name,
		creditKind,
		status,
		catalog.Visible,
		catalog.Requestable,
		createdAt,
	)
	if err != nil {
		if postgres.IsUniqueViolation(err, uniquePlanCodeConstraint) {
			return model.FinancingPlan{}, cerr.Conflict(fmt.Errorf("%s: financing plan code already exists", op))
		}

		return model.FinancingPlan{}, fmt.Errorf("%s: %w", op, err)
	}

	return plan, nil
}

// GetByID returns a plan by id.
func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.FinancingPlanID,
) (model.FinancingPlan, error) {
	const query = `SELECT` + planColumns + `FROM financing_plans WHERE id = $1`

	return postgres.QueryOne[model.FinancingPlan](ctx, q, "get financing plan by id", query, id)
}

// GetByCode returns a plan by code.
func GetByCode[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	code string,
) (model.FinancingPlan, error) {
	const query = `SELECT` + planColumns + `FROM financing_plans WHERE code = $1`

	return postgres.QueryOne[model.FinancingPlan](ctx, q, "get financing plan by code", query, code)
}

// LockByID returns a plan by id and locks it for update.
func LockByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.FinancingPlanID,
) (model.FinancingPlan, error) {
	const query = `SELECT` + planColumns + `FROM financing_plans WHERE id = $1 FOR UPDATE`

	return postgres.QueryOne[model.FinancingPlan](ctx, q, "lock financing plan by id", query, id)
}

// List returns plans ordered by code.
func List[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	filter repo.FinancingPlanListFilter,
) ([]model.FinancingPlan, error) {
	const op = "financingplanrp.List"

	if filter.Limit < 1 {
		return nil, fmt.Errorf("%s: limit must be positive", op)
	}

	const query = `
SELECT` + planColumns + `
FROM financing_plans
WHERE ($1 = '' OR status = $1)
	AND ($2 = '' OR credit_kind = $2)
	AND ($3 = '' OR code > $3)
	AND (NOT $5::boolean OR catalog_visible)
ORDER BY code
LIMIT $4`

	plans, err := postgres.QueryAll[model.FinancingPlan](
		ctx,
		q,
		"list financing plans",
		query,
		string(filter.Status),
		string(filter.CreditKind),
		filter.AfterCode,
		filter.Limit,
		filter.CatalogVisibleOnly,
	)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	return plans, nil
}

// UpdateLifecycle changes status and current version and returns the updated row.
func UpdateLifecycle[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.FinancingPlanID,
	status model.FinancingPlanStatus,
	currentVersion int,
	updatedAt time.Time,
) (model.FinancingPlan, error) {
	const op = "financingplanrp.UpdateLifecycle"

	if !status.IsValid() {
		return model.FinancingPlan{}, fmt.Errorf("%s: %w", op, model.ErrInvalidFinancingPlanStatus)
	}

	err := postgres.RequiredTimes(map[string]time.Time{"updated_at": updatedAt})
	if err != nil {
		return model.FinancingPlan{}, err
	}

	const query = `
UPDATE financing_plans
SET
	status = $2,
	current_version = $3,
	updated_at = $4
WHERE id = $1
RETURNING` + planColumns

	return postgres.QueryOne[model.FinancingPlan](
		ctx,
		q,
		"update financing plan lifecycle",
		query,
		id,
		status,
		currentVersion,
		updatedAt,
	)
}

// CreateVersion inserts the next draft version of a plan. The caller must hold
// the plan lock so the max+1 allocation cannot race.
func CreateVersion[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	planID model.FinancingPlanID,
	installmentCount int,
	initialPaymentRequired bool,
	scheduleJSON json.RawMessage,
	createdBy model.SubjectID,
	createdAt time.Time,
) (model.FinancingPlanVersion, error) {
	const op = "financingplanrp.CreateVersion"

	err := postgres.RequiredTimes(map[string]time.Time{"created_at": createdAt})
	if err != nil {
		return model.FinancingPlanVersion{}, err
	}

	const query = `
INSERT INTO financing_plan_versions (
	plan_id,
	version,
	installment_count,
	initial_payment_required,
	schedule,
	created_by,
	created_at
)
SELECT
	$1::uuid,
	COALESCE(MAX(version), 0) + 1,
	$2::integer,
	$3::boolean,
	$4::jsonb,
	$5::uuid,
	$6::timestamptz
FROM financing_plan_versions
WHERE plan_id = $1::uuid
RETURNING` + versionColumns

	version, err := postgres.QueryOne[model.FinancingPlanVersion](
		ctx,
		q,
		"create financing plan version",
		query,
		planID,
		installmentCount,
		initialPaymentRequired,
		scheduleJSON,
		createdBy,
		createdAt,
	)
	if err != nil {
		return model.FinancingPlanVersion{}, fmt.Errorf("%s: %w", op, err)
	}

	return version, nil
}

// GetVersion returns one version of a plan.
func GetVersion[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	planID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.FinancingPlanVersion, error) {
	const query = `SELECT` + versionColumns + `FROM financing_plan_versions WHERE plan_id = $1 AND id = $2`

	return postgres.QueryOne[model.FinancingPlanVersion](
		ctx,
		q,
		"get financing plan version",
		query,
		planID,
		versionID,
	)
}

// GetVersionByNumber returns the plan version with the given number.
func GetVersionByNumber[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	planID model.FinancingPlanID,
	version int,
) (model.FinancingPlanVersion, error) {
	const query = `SELECT` + versionColumns + `FROM financing_plan_versions WHERE plan_id = $1 AND version = $2`

	return postgres.QueryOne[model.FinancingPlanVersion](
		ctx,
		q,
		"get financing plan version by number",
		query,
		planID,
		version,
	)
}

// LockVersion returns one version of a plan and locks it for update.
func LockVersion[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	planID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.FinancingPlanVersion, error) {
	const query = `SELECT` + versionColumns + `FROM financing_plan_versions WHERE plan_id = $1 AND id = $2 FOR UPDATE`

	return postgres.QueryOne[model.FinancingPlanVersion](
		ctx,
		q,
		"lock financing plan version",
		query,
		planID,
		versionID,
	)
}

// ListVersions returns every version of a plan ordered by version number.
func ListVersions[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	planID model.FinancingPlanID,
) ([]model.FinancingPlanVersion, error) {
	const query = `SELECT` + versionColumns + `FROM financing_plan_versions WHERE plan_id = $1 ORDER BY version`

	return postgres.QueryAll[model.FinancingPlanVersion](
		ctx,
		q,
		"list financing plan versions",
		query,
		planID,
	)
}

// MarkVersionPublished records the one-time publication of a draft version. An
// already published version is reported as a conflict.
func MarkVersionPublished[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	versionID model.FinancingPlanVersionID,
	publishedAt time.Time,
	publishedBy model.SubjectID,
) (model.FinancingPlanVersion, error) {
	const op = "financingplanrp.MarkVersionPublished"

	err := postgres.RequiredTimes(map[string]time.Time{"published_at": publishedAt})
	if err != nil {
		return model.FinancingPlanVersion{}, err
	}

	const query = `
UPDATE financing_plan_versions
SET
	published_at = $2,
	published_by = $3
WHERE id = $1 AND published_at IS NULL
RETURNING` + versionColumns

	version, err := postgres.QueryOne[model.FinancingPlanVersion](
		ctx,
		q,
		"mark financing plan version published",
		query,
		versionID,
		publishedAt,
		publishedBy,
	)
	if err != nil {
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return model.FinancingPlanVersion{}, cerr.Conflict(
				fmt.Errorf("%s: %w", op, model.ErrFinancingPlanVersionImmutable),
			)
		}

		return model.FinancingPlanVersion{}, fmt.Errorf("%s: %w", op, err)
	}

	return version, nil
}

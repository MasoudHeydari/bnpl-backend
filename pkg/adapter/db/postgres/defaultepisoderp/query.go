package defaultepisoderp

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const episodeColumns = `
	id,
	customer_id,
	credit_owner_id,
	status,
	opening_decision_id,
	closing_decision_id,
	started_at,
	recovered_at,
	created_at,
	updated_at
`

const triggerColumns = `
	episode_id,
	installment_id,
	due_at,
	grace_period_days,
	overdue_eligible_at,
	default_eligible_at,
	collections_policy_id,
	collections_policy_version,
	default_after_days,
	detected_at
`

// GetActiveByCustomerID returns the active default episode for a customer.
func GetActiveByCustomerID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	customerID model.CustomerID,
) (model.DefaultEpisode, error) {
	const op = "defaultepisoderp.GetActiveByCustomerID"

	if customerID.IsZero() {
		return model.DefaultEpisode{}, cerr.InternalError(fmt.Errorf("%s: customer id is required", op))
	}

	const query = `SELECT` + episodeColumns + `
FROM default_episodes
WHERE customer_id = $1
  AND status = $2
`

	return postgres.QueryOne[model.DefaultEpisode](
		ctx,
		q,
		"get active default episode by customer id",
		query,
		customerID,
		model.ActiveDefaultEpisodeStatus,
	)
}

// GetByID returns a default episode by id.
func GetByID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	id model.DefaultEpisodeID,
) (model.DefaultEpisode, error) {
	const op = "defaultepisoderp.GetByID"

	if id.IsZero() {
		return model.DefaultEpisode{}, cerr.InternalError(fmt.Errorf("%s: episode id is required", op))
	}

	const query = `SELECT` + episodeColumns + `
FROM default_episodes
WHERE id = $1
`

	return postgres.QueryOne[model.DefaultEpisode](
		ctx,
		q,
		"get default episode by id",
		query,
		id,
	)
}

// LockActiveByCustomerID locks the active episode for a customer, if any.
func LockActiveByCustomerID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	customerID model.CustomerID,
) (model.DefaultEpisode, error) {
	const op = "defaultepisoderp.LockActiveByCustomerID"

	if customerID.IsZero() {
		return model.DefaultEpisode{}, cerr.InternalError(fmt.Errorf("%s: customer id is required", op))
	}

	const query = `SELECT` + episodeColumns + `
FROM default_episodes
WHERE customer_id = $1
  AND status = $2
FOR UPDATE
`

	return postgres.QueryOne[model.DefaultEpisode](
		ctx,
		q,
		"lock active default episode by customer id",
		query,
		customerID,
		model.ActiveDefaultEpisodeStatus,
	)
}

// Create inserts a new active default episode and its trigger evidence.
func Create[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	message repo.CreateDefaultEpisode,
) (model.DefaultEpisode, error) {
	const op = "defaultepisoderp.Create"

	if message.ID.IsZero() {
		return model.DefaultEpisode{}, cerr.InternalError(fmt.Errorf("%s: episode id is required", op))
	}

	if message.CustomerID.IsZero() {
		return model.DefaultEpisode{}, cerr.InternalError(fmt.Errorf("%s: customer id is required", op))
	}

	if message.OpeningDecisionID.IsZero() {
		return model.DefaultEpisode{}, cerr.InternalError(fmt.Errorf("%s: opening decision id is required", op))
	}

	if len(message.Triggers) == 0 {
		return model.DefaultEpisode{}, cerr.InternalError(fmt.Errorf("%s: at least one trigger is required", op))
	}

	if err := postgres.RequiredTimes(map[string]time.Time{
		"started_at": message.StartedAt,
		"created_at": message.CreatedAt,
		"updated_at": message.UpdatedAt,
	}); err != nil {
		return model.DefaultEpisode{}, err
	}

	const insertEpisode = `
INSERT INTO default_episodes (
	id,
	customer_id,
	status,
	opening_decision_id,
	closing_decision_id,
	started_at,
	recovered_at,
	created_at,
	updated_at
) VALUES (
	$1, $2, $3, $4, NULL, $5, NULL, $6, $7
)
RETURNING` + episodeColumns

	episode, err := postgres.QueryOne[model.DefaultEpisode](
		ctx,
		q,
		"create default episode",
		insertEpisode,
		message.ID,
		message.CustomerID,
		model.ActiveDefaultEpisodeStatus,
		message.OpeningDecisionID,
		message.StartedAt.UTC(),
		message.CreatedAt.UTC(),
		message.UpdatedAt.UTC(),
	)
	if err != nil {
		if postgres.IsUniqueViolation(err, "default_episodes_one_active_per_customer_idx") {
			return model.DefaultEpisode{}, cerr.Conflict(fmt.Errorf("%s: active episode already exists", op))
		}

		return model.DefaultEpisode{}, err
	}

	if err := insertTriggers(ctx, q, episode.ID, message.Triggers); err != nil {
		return model.DefaultEpisode{}, err
	}

	return episode, nil
}

// MarkRecovered closes an active episode.
func MarkRecovered[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	episodeID model.DefaultEpisodeID,
	closingDecisionID model.DecisionID,
	recoveredAt time.Time,
	updatedAt time.Time,
) (model.DefaultEpisode, error) {
	const op = "defaultepisoderp.MarkRecovered"

	if episodeID.IsZero() {
		return model.DefaultEpisode{}, cerr.InternalError(fmt.Errorf("%s: episode id is required", op))
	}

	if closingDecisionID.IsZero() {
		return model.DefaultEpisode{}, cerr.InternalError(fmt.Errorf("%s: closing decision id is required", op))
	}

	if err := postgres.RequiredTimes(map[string]time.Time{
		"recovered_at": recoveredAt,
		"updated_at":   updatedAt,
	}); err != nil {
		return model.DefaultEpisode{}, err
	}

	const query = `
UPDATE default_episodes
SET status = $2,
    closing_decision_id = $3,
    recovered_at = $4,
    updated_at = $5
WHERE id = $1
  AND status = $6
RETURNING` + episodeColumns

	return postgres.QueryOne[model.DefaultEpisode](
		ctx,
		q,
		"mark default episode recovered",
		query,
		episodeID,
		model.RecoveredDefaultEpisodeStatus,
		closingDecisionID,
		recoveredAt.UTC(),
		updatedAt.UTC(),
		model.ActiveDefaultEpisodeStatus,
	)
}

func insertTriggers[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	episodeID model.DefaultEpisodeID,
	triggers []model.DefaultEpisodeTrigger,
) error {
	const op = "defaultepisoderp.insertTriggers"

	installmentIDs := make([]uuid.UUID, 0, len(triggers))
	dueDates := make([]time.Time, 0, len(triggers))
	graceDays := make([]int, 0, len(triggers))
	overdueDates := make([]time.Time, 0, len(triggers))
	defaultDates := make([]time.Time, 0, len(triggers))
	policyIDs := make([]string, 0, len(triggers))
	policyVersions := make([]string, 0, len(triggers))
	defaultDays := make([]int, 0, len(triggers))
	detectedDates := make([]time.Time, 0, len(triggers))

	for _, trigger := range triggers {
		if trigger.InstallmentID.IsZero() {
			return cerr.InternalError(fmt.Errorf("%s: trigger installment id is required", op))
		}

		if trigger.CollectionsPolicyID == "" || trigger.CollectionsPolicyVersion == "" {
			return cerr.InternalError(fmt.Errorf("%s: collections policy identity is required", op))
		}

		if err := postgres.RequiredTimes(map[string]time.Time{
			"due_at":              trigger.DueAt,
			"overdue_eligible_at": trigger.OverdueEligibleAt,
			"default_eligible_at": trigger.DefaultEligibleAt,
			"detected_at":         trigger.DetectedAt,
		}); err != nil {
			return err
		}

		installmentIDs = append(installmentIDs, trigger.InstallmentID.UUID())
		dueDates = append(dueDates, trigger.DueAt.UTC())
		graceDays = append(graceDays, int(trigger.GracePeriodDays))
		overdueDates = append(overdueDates, trigger.OverdueEligibleAt.UTC())
		defaultDates = append(defaultDates, trigger.DefaultEligibleAt.UTC())
		policyIDs = append(policyIDs, trigger.CollectionsPolicyID)
		policyVersions = append(policyVersions, trigger.CollectionsPolicyVersion)
		defaultDays = append(defaultDays, int(trigger.DefaultAfterDays))
		detectedDates = append(detectedDates, trigger.DetectedAt.UTC())
	}

	// Preserve input order and the first observation for each installment.
	// Row-level ownership guards and all foreign keys still apply; existing
	// immutable evidence is intentionally skipped for idempotent retries.
	const insertTrigger = `
INSERT INTO default_episode_triggers (
    episode_id,
    installment_id,
    due_at,
    grace_period_days,
    overdue_eligible_at,
    default_eligible_at,
    collections_policy_id,
    collections_policy_version,
    default_after_days,
    detected_at
)
SELECT
    $1,
    trigger.installment_id,
    trigger.due_at,
    trigger.grace_period_days,
    trigger.overdue_eligible_at,
    trigger.default_eligible_at,
    trigger.collections_policy_id,
    trigger.collections_policy_version,
    trigger.default_after_days,
    trigger.detected_at
FROM unnest(
    $2::uuid[],
    $3::timestamptz[],
    $4::integer[],
    $5::timestamptz[],
    $6::timestamptz[],
    $7::text[],
    $8::text[],
    $9::integer[],
    $10::timestamptz[]
) WITH ORDINALITY AS trigger(
    installment_id,
    due_at,
    grace_period_days,
    overdue_eligible_at,
    default_eligible_at,
    collections_policy_id,
    collections_policy_version,
    default_after_days,
    detected_at,
    ordinal
)
ORDER BY trigger.ordinal
ON CONFLICT (installment_id) DO NOTHING
`
	_, execErr := q.Exec(
		ctx,
		insertTrigger,
		episodeID,
		installmentIDs,
		dueDates,
		graceDays,
		overdueDates,
		defaultDates,
		policyIDs,
		policyVersions,
		defaultDays,
		detectedDates,
	)
	if execErr != nil {
		return cerr.InternalError(fmt.Errorf(
			"%s: insert trigger: %w",
			op,
			postgres.MapError(execErr),
		))
	}

	return nil
}

// AppendTriggers records newly defaulted installments against an existing
// episode. Conflicts on installment_id are ignored for idempotent retries.
func AppendTriggers[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	episodeID model.DefaultEpisodeID,
	triggers []model.DefaultEpisodeTrigger,
) error {
	const op = "defaultepisoderp.AppendTriggers"

	if episodeID.IsZero() {
		return cerr.InternalError(fmt.Errorf("%s: episode id is required", op))
	}

	if len(triggers) == 0 {
		return nil
	}

	if err := insertTriggers(ctx, q, episodeID, triggers); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	return nil
}

// ListTriggersByEpisodeID returns trigger evidence for an episode.
func ListTriggersByEpisodeID[Q postgres.Queryer](
	ctx context.Context,
	q Q,
	episodeID model.DefaultEpisodeID,
) ([]model.DefaultEpisodeTrigger, error) {
	const op = "defaultepisoderp.ListTriggersByEpisodeID"

	if episodeID.IsZero() {
		return nil, cerr.InternalError(fmt.Errorf("%s: episode id is required", op))
	}

	const query = `SELECT` + triggerColumns + `
FROM default_episode_triggers
WHERE episode_id = $1
ORDER BY overdue_eligible_at ASC, installment_id ASC
`

	return postgres.QueryAll[model.DefaultEpisodeTrigger](
		ctx,
		q,
		"list default episode triggers",
		query,
		episodeID,
	)
}

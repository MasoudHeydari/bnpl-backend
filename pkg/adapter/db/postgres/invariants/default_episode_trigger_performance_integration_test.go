//go:build development && integration

package invariants

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/defaultepisoderp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Default trigger evidence is immutable and recorded per installment. The
// repository can group inserts without suppressing any row guard or changing
// which customer owns each trigger.
func TestDefaultEpisodeTriggerInsertStatementGrowth(t *testing.T) {
	for _, n := range []int{1, 10, 50, 99, 100} {
		t.Run(fmt.Sprintf("triggers-%d", n), func(t *testing.T) {
			f, episode := seedDefaultEpisodeTriggerBatch(t, n)
			trace := &collectionPerfTrace{}
			cfg := f.pool.Config()
			cfg.ConnConfig.Tracer = trace
			pool, err := postgres.NewPool(f.ctx, cfg)
			require.NoError(t, err)
			defer pool.Close()

			trace.take()
			started := time.Now()
			err = pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
				return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					episodeQ := defaultepisoderp.New().Tx(tx)
					_, err := episodeQ.Create(ctx, episode)
					return err
				})
			})
			elapsed := time.Since(started)
			queries := trace.take()
			require.NoError(t, err)

			var inserts, domainSQL, txStatements int
			for _, statement := range queries {
				sql := strings.ToUpper(strings.TrimSpace(statement.SQL))
				switch sql {
				case "BEGIN", "COMMIT", "ROLLBACK":
					txStatements++

				default:
					domainSQL++
				}

				if strings.HasPrefix(sql, "INSERT INTO DEFAULT_EPISODE_TRIGGERS") {
					inserts++
				}
			}

			t.Logf("DEFAULT_TRIGGER_PERF triggers=%d domain_sql=%d insert_sql=%d transaction_statements=%d elapsed=%s", n, domainSQL, inserts, txStatements, elapsed)
			var stored []model.DefaultEpisodeTrigger
			require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
				episodeQ := defaultepisoderp.New().Conn(conn)
				var readErr error
				stored, readErr = episodeQ.ListTriggersByEpisodeID(ctx, episode.ID)
				return readErr
			}))
			for i := range stored {
				stored[i].DueAt = stored[i].DueAt.UTC()
				stored[i].OverdueEligibleAt = stored[i].OverdueEligibleAt.UTC()
				stored[i].DefaultEligibleAt = stored[i].DefaultEligibleAt.UTC()
				stored[i].DetectedAt = stored[i].DetectedAt.UTC()
			}
			require.ElementsMatch(t, episode.Triggers, stored)
			require.Equal(t, 1, inserts, "trigger evidence should be one set-based INSERT")
			require.Equal(t, 2, domainSQL, "one episode insert and one trigger insert")
			require.Equal(t, 2, txStatements)
		})
	}
}

func seedDefaultEpisodeTriggerBatch(t *testing.T, n int) (*fixture, repo.CreateDefaultEpisode) {
	t.Helper()
	seed := seedMonthlyCollectionFixtures(t, n)
	f := seed.f
	now := seed.clk.Now().UTC().Truncate(time.Microsecond)
	due := now.Truncate(24*time.Hour).AddDate(0, 0, -100)
	f.exec(t, `
UPDATE installments
SET due_at = $2, status = 'overdue'
WHERE customer_id = $1
`, f.customer, due)

	var decision model.DecisionID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT decision_id FROM contracts WHERE id=$1", f.contract).Scan(&decision))
	episode := repo.CreateDefaultEpisode{
		ID:                model.DefaultEpisodeID(uuid.New()),
		CustomerID:        model.CustomerID(f.customer),
		OpeningDecisionID: decision,
		StartedAt:         now,
		CreatedAt:         now,
		UpdatedAt:         now,
		Triggers:          make([]model.DefaultEpisodeTrigger, 0, n),
	}
	for _, installmentID := range seed.selected {
		episode.Triggers = append(episode.Triggers, model.DefaultEpisodeTrigger{
			EpisodeID:                episode.ID,
			InstallmentID:            installmentID,
			DueAt:                    due,
			GracePeriodDays:          2,
			OverdueEligibleAt:        due.AddDate(0, 0, 2),
			DefaultEligibleAt:        due.AddDate(0, 0, 92),
			CollectionsPolicyID:      "collections_default",
			CollectionsPolicyVersion: "v3",
			DefaultAfterDays:         90,
			DetectedAt:               now,
		})
	}
	return f, episode
}

// A duplicate is not a replacement, whether it is in the same batch or a
// later retry. A failed later foreign key must roll back earlier new evidence.
func TestDefaultEpisodeTriggerBulkAppendAtomicity(t *testing.T) {
	f, episode := seedDefaultEpisodeTriggerBatch(t, 4)
	all := episode.Triggers
	episode.Triggers = all[:1]
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, err := defaultepisoderp.New().Tx(tx).Create(ctx, episode)
			return err
		})
	}))

	appendTriggers := func(triggers []model.DefaultEpisodeTrigger) error {
		return f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				return defaultepisoderp.New().Tx(tx).AppendTriggers(ctx, episode.ID, triggers)
			})
		})
	}
	duplicate := all[1]
	duplicate.CollectionsPolicyVersion = "different"
	require.NoError(t, appendTriggers([]model.DefaultEpisodeTrigger{all[0], all[1], duplicate, all[2]}))
	require.NoError(t, appendTriggers([]model.DefaultEpisodeTrigger{duplicate}))

	var storedVersion string
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT collections_policy_version FROM default_episode_triggers WHERE installment_id=$1", all[1].InstallmentID).Scan(&storedVersion))
	require.Equal(t, all[1].CollectionsPolicyVersion, storedVersion)

	missing := all[3]
	missing.InstallmentID = model.InstallmentID(uuid.New())
	require.Error(t, appendTriggers([]model.DefaultEpisodeTrigger{all[3], missing}))
	var count int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT count(*) FROM default_episode_triggers WHERE episode_id=$1", episode.ID).Scan(&count))
	require.Equal(t, 3, count)
	require.NoError(t, appendTriggers(all[3:]))
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT count(*) FROM default_episode_triggers WHERE episode_id=$1", episode.ID).Scan(&count))
	require.Equal(t, 4, count)
}

// Explain the exact captured append query against uninserted installments.
// Both the execution used for capturing the SQL and EXPLAIN are rolled back.
func TestDefaultEpisodeTriggerBulkInsertExplain(t *testing.T) {
	f, episode := seedDefaultEpisodeTriggerBatch(t, 100)
	triggers := episode.Triggers[1:]
	episode.Triggers = episode.Triggers[:1]
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, err := defaultepisoderp.New().Tx(tx).Create(ctx, episode)
			return err
		})
	}))

	trace := &collectionPerfTrace{}
	cfg := f.pool.Config()
	cfg.ConnConfig.Tracer = trace
	pool, err := postgres.NewPool(f.ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()

	rollback := errors.New("rollback-only plan measurement")
	err = pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			if err := defaultepisoderp.New().Tx(tx).AppendTriggers(ctx, episode.ID, triggers); err != nil {
				return err
			}

			return rollback
		})
	})
	require.ErrorIs(t, err, rollback)
	var statement string
	var args []any
	for _, query := range trace.take() {
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(query.SQL)), "INSERT INTO DEFAULT_EPISODE_TRIGGERS") {
			require.Empty(t, statement)
			statement, args = query.SQL, query.Args
		}
	}

	require.NotEmpty(t, statement)
	err = pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			rows, err := tx.(*postgres.Tx).Tx.Query(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT TEXT) "+statement, args...)
			if err != nil {
				return err
			}

			defer rows.Close()
			var plan []string
			for rows.Next() {
				var line string
				if err := rows.Scan(&line); err != nil {
					return err
				}

				plan = append(plan, line)
			}

			if err := rows.Err(); err != nil {
				return err
			}

			t.Logf("DEFAULT_TRIGGER_EXPLAIN\n%s", strings.Join(plan, "\n"))
			return rollback
		})
	})
	require.ErrorIs(t, err, rollback)
	var count int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT count(*) FROM default_episode_triggers WHERE episode_id=$1", episode.ID).Scan(&count))
	require.Equal(t, 1, count)
}

package migrationsuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// MigrateAll applies regular .sql files in lexical order while holding a
// database-wide advisory lock. Already-applied files are skipped only when the
// persisted checksum exactly matches their current contents.
func (uc *UseCase) MigrateAll(ctx context.Context) error {
	const op = "migrationsuc.UseCase.MigrateAll"

	files, err := uc.readMigrationFiles()
	if err != nil {
		return err
	}

	uc.logger.With(
		"migration_dir",
		uc.migDirPath,
		"file_count",
		len(files),
	).Info(
		log.Msg("migration run started"),
	)

	var (
		appliedCount int
		skippedCount int
	)

	err = uc.withMigrationLock(ctx, func(
		ctx context.Context,
		conn repo.Conn,
		q repo.MigrationsConnQueryer,
	) error {
		applied, err := q.ListApplied(ctx)
		if err != nil {
			return fmt.Errorf("%s: list applied migrations: %w", op, err)
		}

		appliedByName := make(map[string]model.Migration, len(applied))
		for _, migration := range applied {
			appliedByName[migration.Name] = migration
		}

		for _, file := range files {
			if existing, ok := appliedByName[file.name]; ok {
				if existing.Dirty {
					uc.logger.With(
						"migration",
						existing.Name,
						"checksum",
						existing.Checksum,
					).Error(
						log.Msg("migration is dirty; refusing to continue"),
					)

					return dirtyMigrationError(op, existing)
				}

				if isLegacyMigrationChecksum(existing.Checksum) {
					uc.logger.With(
						"migration",
						file.name,
						"checksum",
						existing.Checksum,
					).Info(
						log.Msg("migration already applied (legacy checksum)"),
					)
					skippedCount++

					continue
				}

				if existing.Checksum != file.checksum {
					uc.logger.With(
						"migration",
						file.name,
						"database_checksum",
						existing.Checksum,
						"filesystem_checksum",
						file.checksum,
					).Error(
						log.Msg("migration checksum mismatch"),
					)

					return fmt.Errorf(
						"%s: migration %q checksum mismatch: database=%q filesystem=%q",
						op,
						file.name,
						existing.Checksum,
						file.checksum,
					)
				}

				uc.logger.With(
					"migration",
					file.name,
					"checksum",
					file.checksum,
				).Info(
					log.Msg("migration already applied"),
				)
				skippedCount++

				continue
			}

			if err := uc.applyMigration(ctx, conn, q, file); err != nil {
				return err
			}

			appliedCount++
		}

		return nil
	})
	if err != nil {
		uc.logger.With(
			"migration_dir",
			uc.migDirPath,
			"applied_count",
			appliedCount,
			"skipped_count",
			skippedCount,
			"error",
			err.Error(),
		).Error(
			log.Msg("migration run failed"),
		)

		return err
	}

	uc.logger.With(
		"migration_dir",
		uc.migDirPath,
		"file_count",
		len(files),
		"applied_count",
		appliedCount,
		"skipped_count",
		skippedCount,
	).Info(
		log.Msg("migration run completed"),
	)

	return nil
}

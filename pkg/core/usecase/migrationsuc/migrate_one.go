package migrationsuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// MigrateOne applies a single regular .sql migration under the same locking and
// checksum rules used by MigrateAll.
func (uc *UseCase) MigrateOne(ctx context.Context, migName string) error {
	const op = "migrationsuc.UseCase.MigrateOne"

	file, err := uc.readMigrationFile(migName)
	if err != nil {
		return err
	}

	uc.logger.With(
		"migration",
		file.name,
		"checksum",
		file.checksum,
	).Info(
		log.Msg("migration one started"),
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

		for _, existing := range applied {
			if existing.Name != file.name {
				continue
			}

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

				return nil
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

			return nil
		}

		return uc.applyMigration(ctx, conn, q, file)
	})
	if err != nil {
		uc.logger.With(
			"migration",
			file.name,
			"checksum",
			file.checksum,
			"error",
			err.Error(),
		).Error(
			log.Msg("migration one failed"),
		)

		return err
	}

	return nil
}

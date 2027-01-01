package migrationsuc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	nonTransactionalMigrationDirective = "-- bnpl:transaction=off"
	defaultMigrationLockTimeout        = 30 * time.Second
)

type migrationFile struct {
	name             string
	statements       string
	checksum         string
	nonTransactional bool
}

func (uc *UseCase) withMigrationLock(
	ctx context.Context,
	handler func(context.Context, repo.Conn, repo.MigrationsConnQueryer) error,
) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) (retErr error) {
		q := uc.migrations.Conn(conn)

		lockCtx, cancelLock := context.WithTimeout(ctx, uc.lockTimeout)
		err := q.AcquireLock(lockCtx)
		cancelLock()
		if err != nil {
			return fmt.Errorf("acquire migration lock within %s: %w", uc.lockTimeout, err)
		}

		defer func() {
			// Releasing with a fresh bounded context avoids retaining a session lock
			// when the caller deadline expires during a migration failure.
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			retErr = errors.Join(retErr, q.ReleaseLock(releaseCtx))
		}()

		return handler(ctx, conn, q)
	})
}

func (uc *UseCase) applyMigration(
	ctx context.Context,
	conn repo.Conn,
	connQ repo.MigrationsConnQueryer,
	file migrationFile,
) error {
	const op = "migrationsuc.UseCase.applyMigration"

	mode := "transactional"
	if file.nonTransactional {
		mode = "non_transactional"
	}

	logger := uc.logger.With(
		"migration",
		file.name,
		"checksum",
		file.checksum,
		"mode",
		mode,
	)

	logger.Info(log.Msg("applying migration"))

	if file.nonTransactional {
		startedAt := uc.clock.Now()
		if _, err := connQ.MarkDirty(ctx, file.name, file.checksum, startedAt); err != nil {
			logger.With("error", err.Error()).Error(log.Msg("failed to mark migration dirty"))

			return fmt.Errorf("%s: mark non-transactional migration %q dirty: %w", op, file.name, err)
		}

		if err := connQ.Migrate(ctx, file.name, file.statements); err != nil {
			logger.With(
				"error",
				err.Error(),
			).Error(
				log.Msg("migration apply failed; remains dirty and requires operator verification"),
			)

			return fmt.Errorf(
				"%s: apply non-transactional migration %q; migration remains dirty and requires operator verification: %w",
				op, file.name, err,
			)
		}

		if _, err := connQ.MarkApplied(ctx, file.name, file.checksum, uc.clock.Now()); err != nil {
			logger.With(
				"error",
				err.Error(),
			).Error(
				log.Msg("migration finalize failed; remains dirty and requires operator verification"),
			)

			return fmt.Errorf(
				"%s: finalize non-transactional migration %q; migration remains dirty and requires operator verification: %w",
				op, file.name, err,
			)
		}

		logger.Info(log.Msg("migration applied"))

		return nil
	}

	err := conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
		q := uc.migrations.Tx(tx)
		if err := q.Migrate(ctx, file.name, file.statements); err != nil {
			return fmt.Errorf("%s: apply migration %q: %w", op, file.name, err)
		}

		if _, err := q.Register(ctx, file.name, file.checksum, uc.clock.Now()); err != nil {
			return fmt.Errorf("%s: register migration %q: %w", op, file.name, err)
		}

		return nil
	})
	if err != nil {
		logger.With("error", err.Error()).Error(log.Msg("migration apply failed"))

		return err
	}

	logger.Info(log.Msg("migration applied"))

	return nil
}

func (uc *UseCase) readMigrationFiles() ([]migrationFile, error) {
	const op = "migrationsuc.UseCase.readMigrationFiles"

	entries, err := os.ReadDir(uc.migDirPath)
	if err != nil {
		return nil, fmt.Errorf("%s: read migration directory: %w", op, err)
	}

	files := make([]migrationFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || strings.ToLower(filepath.Ext(entry.Name())) != ".sql" {
			continue
		}

		info, err := entry.Info()
		if err != nil {
			return nil, fmt.Errorf("%s: stat migration %q: %w", op, entry.Name(), err)
		}

		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}

		file, err := uc.readMigrationFile(entry.Name())
		if err != nil {
			return nil, err
		}

		files = append(files, file)
	}

	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	return files, nil
}

func (uc *UseCase) readMigrationFile(name string) (migrationFile, error) {
	const op = "migrationsuc.UseCase.readMigrationFile"

	if filepath.Base(name) != name || strings.ToLower(filepath.Ext(name)) != ".sql" {
		return migrationFile{}, fmt.Errorf("%s: invalid migration filename %q", op, name)
	}

	path := filepath.Join(uc.migDirPath, name)
	info, err := os.Lstat(path)
	if err != nil {
		return migrationFile{}, fmt.Errorf("%s: stat migration %q: %w", op, name, err)
	}

	if !info.Mode().IsRegular() {
		return migrationFile{}, fmt.Errorf("%s: migration %q is not a regular file", op, name)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return migrationFile{}, fmt.Errorf("%s: read migration %q: %w", op, name, err)
	}

	if len(strings.TrimSpace(string(raw))) == 0 {
		return migrationFile{}, fmt.Errorf("%s: migration %q is empty", op, name)
	}

	digest := sha256.Sum256(raw)
	return migrationFile{
		name:             name,
		statements:       string(raw),
		checksum:         "sha256:" + hex.EncodeToString(digest[:]),
		nonTransactional: hasNonTransactionalDirective(string(raw)),
	}, nil
}

func isLegacyMigrationChecksum(checksum string) bool {
	return strings.HasPrefix(checksum, "legacy:")
}

func hasNonTransactionalDirective(statements string) bool {
	for _, line := range strings.Split(statements, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		return trimmed == nonTransactionalMigrationDirective
	}

	return false
}

func dirtyMigrationError(op string, migration model.Migration) error {
	return fmt.Errorf(
		"%s: migration %q is dirty (checksum=%q); verify the database state and resolve it explicitly before retrying",
		op,
		migration.Name,
		migration.Checksum,
	)
}

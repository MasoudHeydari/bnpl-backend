package migrationsuc

import (
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// UseCase orchestrates filesystem-backed migrations against the target store.
type UseCase struct {
	pool        repo.Pool
	migrations  repo.Migrations
	clock       clock.Clock
	logger      log.Logger
	migDirPath  string
	lockTimeout time.Duration
}

// New constructs a migration use case.
func New(
	pool repo.Pool,
	migrations repo.Migrations,
	clk clock.Clock,
	migDirPath string,
	logger log.Logger,
) (*UseCase, error) {
	if pool == nil {
		return nil, fmt.Errorf("pool is required")
	}

	if migrations == nil {
		return nil, fmt.Errorf("migrations repository is required")
	}

	if clk == nil {
		return nil, fmt.Errorf("clock is required")
	}

	if logger == nil {
		return nil, fmt.Errorf("logger is required")
	}

	return &UseCase{
		pool:        pool,
		migrations:  migrations,
		clock:       clk,
		logger:      logger,
		migDirPath:  migDirPath,
		lockTimeout: defaultMigrationLockTimeout,
	}, nil
}

// WithLockTimeout configures how long the runner may wait for the database-wide
// migration advisory lock. Non-positive values preserve the safe default.
func (uc *UseCase) WithLockTimeout(timeout time.Duration) *UseCase {
	if timeout > 0 {
		uc.lockTimeout = timeout
	}

	return uc
}

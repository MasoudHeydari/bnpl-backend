package bootstrap

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/inboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/invariants"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantparticipationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	merchantnoop "github.com/parstis/bnpl-backend/pkg/adapter/external/merchant/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// RequeueBlockedMerchantProgress requeues one blocked participation progress
// delivery for operator recovery without starting the HTTP server or Kafka.
func RequeueBlockedMerchantProgress(
	ctx context.Context,
	requestID model.MerchantParticipationRequestID,
	ownerVersion int64,
) error {
	const op = "bootstrap.RequeueBlockedMerchantProgress"

	c, err := config.Load(cfgPath)
	if err != nil {
		return fmt.Errorf("%s: load config: %w", op, err)
	}

	logger, err := c.NewLoggerInfrastructure()
	if err != nil {
		return fmt.Errorf("%s: initialize logger: %w", op, err)
	}

	pool, err := c.ConnectionPool(ctx, repo.NormalRole, logger)
	if err != nil {
		return fmt.Errorf("%s: create database pool: %w", op, err)
	}
	defer func() { _ = pool.Close() }()

	if err = invariants.VerifyRuntime(ctx, pool); err != nil {
		return err
	}

	clk, err := c.NewSystemClockInfrastructure()
	if err != nil {
		return fmt.Errorf("%s: initialize clock: %w", op, err)
	}

	uc, err := c.NewMerchantProvisioningUseCase(
		pool,
		inboxrp.New(),
		merchantparticipationrp.New(),
		merchantprofilerp.New(),
		merchantnoop.New(),
		clk,
		uuidgen.New(),
		logger,
		metricsnoop.New(),
	)
	if err != nil {
		return fmt.Errorf("%s: construct merchant provisioning use case: %w", op, err)
	}

	if err := uc.RequeueBlockedDelivery(ctx, requestID, ownerVersion); err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}

	return nil
}

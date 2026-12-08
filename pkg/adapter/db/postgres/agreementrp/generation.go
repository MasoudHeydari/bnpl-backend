package agreementrp

import (
	"context"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// GetGenerationByCommandID reads the draft reserved for one generation command.
func (q txQueryer) GetGenerationByCommandID(ctx context.Context, id uuid.UUID) (model.Agreement, error) {
	const query = `SELECT` + agreementColumns + `FROM agreements WHERE generation_command_id = $1`
	return postgres.QueryOne[model.Agreement](
		ctx,
		q.Tx,
		"get agreement generation",
		query,
		id,
	)
}

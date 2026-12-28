package merchantparticipationuc

import (
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

// idempotencyConflict reports a command id or key reused with different inputs
// (or by a different merchant). It never exposes the existing request.
func idempotencyConflict(cause error) error {
	return cerr.NewPublic(
		cerr.CodeIdempotencyConflict,
		"error.idempotency_key_conflicts_with_an_existing_request",
		cause,
		cerr.Details{
			Fields: []string{"command_id"},
			Violations: []cerr.Violation{
				{
					Code:       "IDEMPOTENCY_CONFLICT",
					MessageKey: "error.idempotency_key_conflicts_with_an_existing_request",
					Fields:     []string{"command_id"},
				},
			},
		},
	)
}

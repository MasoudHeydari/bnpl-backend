package repaymentbatchuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// recoverCollectionSepCommands selects only already-dispatched immutable
// commands. A timer cannot grant consent or create a new replacement.
func (uc *UseCase) recoverCollectionSepCommands(ctx context.Context, limit int) error {
	var history []repo.FinancialCommandExecution
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var err error
			history, err = uc.executions.ListRecoverableCollectionSepExecutions(ctx, tx, uc.now(), limit, model.MaxFinancialSessionCreateAttempts)
			return err
		})
	})
	if err != nil {
		return err
	}
	var combined error
	for _, row := range history {
		if row.Status == repo.FinancialCommandSucceeded || row.HasFinancialConflict() ||
			row.Generation >= model.MaxFinancialSessionCreateAttempts || !collectionDispatchPreviouslyAuthorized(row, row.Generation) ||
			collectionDispatchRejection(row, row.Generation) != "" || (row.LeaseUntil != nil && row.LeaseUntil.After(uc.now())) {
			continue
		}
		var scope struct{ BatchID uuid.UUID }
		if json.Unmarshal(row.ImmutableInput, &scope) != nil || scope.BatchID == uuid.Nil {
			combined = errors.Join(combined, fmt.Errorf("recover collection command %s: invalid batch identity", row.CommandID))
			continue
		}
		err := uc.recoverCollectionSepCommand(ctx, scope.BatchID, row)
		if err != nil {
			combined = errors.Join(combined, fmt.Errorf("recover collection command %s: %w", row.CommandID, err))
		}
	}
	return combined
}

func (uc *UseCase) recoverCollectionSepCommand(ctx context.Context, batchID uuid.UUID, row repo.FinancialCommandExecution) error {
	switch row.Operation {
	case commandreceipt.CollectionSepRetryAdmissionOperation:
		var intent commandreceipt.CollectionSepRetryIntent
		if json.Unmarshal(row.ImmutableInput, &intent) != nil || intent.BatchID != batchID ||
			intent.Consent.OperationID != row.CommandID {
			return cerr.Conflict(fmt.Errorf("collection admission recovery identity differs"))
		}
		fingerprint, err := commandreceipt.Fingerprint(intent)
		if err != nil || fingerprint != row.Fingerprint {
			return cerr.Conflict(fmt.Errorf("collection admission recovery fingerprint differs"))
		}
		_, err = uc.runCollectionSepAdmission(ctx, intent, false)
		return err

	case commandreceipt.CollectionSepRetryReplacementOperation:
		var command collectionReplacementIntent
		if json.Unmarshal(row.ImmutableInput, &command) != nil || command.BatchID != batchID ||
			commandreceipt.CollectionSepRetryReplacementCommandID(command.Request.AdmissionID) != row.CommandID {
			return cerr.Conflict(fmt.Errorf("collection replacement recovery identity differs"))
		}
		fingerprint, err := commandreceipt.Fingerprint(command)
		if err != nil || fingerprint != row.Fingerprint {
			return cerr.Conflict(fmt.Errorf("collection replacement recovery fingerprint differs"))
		}
		_, err = uc.runCollectionSepReplacement(ctx, command, false)
		return err
	default:
		return cerr.Conflict(fmt.Errorf("unrelated collection recovery operation"))
	}
}

package merchantsettlementuc

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// readImmutableReceipt validates the stored journal's own immutable
// fingerprint before using its payload to recover a command.
func readImmutableReceipt[T any](
	ctx context.Context,
	w *SettlementLifecycle,
	id uuid.UUID,
	operation string,
) (out T, found bool, err error) {
	err = w.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		row, err := w.receipts.Read(ctx, conn, id)
		if cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return nil
		}

		if err != nil {
			return err
		}

		out, err = decodeImmutableReceipt[T](row, id, operation)
		found = err == nil
		return err
	})
	return out, found, err
}

func decodeImmutableReceipt[T any](row repo.CommandReceipt, id uuid.UUID, operation string) (T, error) {
	const op = "merchantsettlementuc.decodeImmutableReceipt"
	var out T
	if row.ID != id || row.Operation != operation {
		return out, cerr.IdempotencyConflict(fmt.Errorf("%s: immutable receipt identity differs", op))
	}

	err := json.Unmarshal(row.Result, &out)
	if err != nil {
		return out, cerr.ServiceUnavailable(extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentInvalidInput, fmt.Errorf("%s: invalid journal: %w", op, err)))
	}

	fingerprint, err := commandreceipt.Fingerprint(out)
	if err != nil {
		return out, err
	}

	return commandreceipt.Decode[T](row, operation, fingerprint)
}

// positionActivationOwner discovers a local command only through the durable
// binding of this exact FC position ID. A remote-only position has no such
// binding and will not be given a fabricated activation receipt.
func (w *SettlementLifecycle) positionActivationOwner(
	ctx context.Context,
	proof PositionLookupEvidence,
) (*PositionActivationIntent, error) {
	const op = "merchantsettlementuc.positionActivationOwner"
	owner, found, err := readImmutableReceipt[PositionActivationIntent](
		ctx,
		w,
		positionBindingID(proof.Result.Position.ID),
		positionBindingOperation,
	)
	if err != nil || !found {
		return nil, err
	}

	if !owner.Journal.valid() || owner.Command.RequestID != owner.Journal.CommandID ||
		owner.Command.PositionID != proof.Result.Position.ID || owner.Command.MerchantID != proof.Intent.MerchantID ||
		owner.LookupOutcome != extmerchantsettlement.PositionLookupNoActive {
		return nil, cerr.IdempotencyConflict(fmt.Errorf("%s: local binding differs from authoritative lookup", op))
	}

	return &owner, nil
}

func (w *SettlementLifecycle) verifyPositionOwnerTx(
	ctx context.Context,
	tx repo.Tx,
	id uuid.UUID,
	expected *PositionActivationIntent,
) error {
	const op = "merchantsettlementuc.verifyPositionOwnerTx"
	err := w.receipts.Lock(ctx, tx, id)
	if err != nil {
		return err
	}

	row, err := w.receipts.Get(ctx, tx, id)
	if cerr.IsCode(err, cerr.CodeResourceNotFound) && expected == nil {
		return nil
	}

	if err != nil {
		return err
	}

	if expected == nil {
		return cerr.Conflict(fmt.Errorf("%s: position binding changed before dispatch; retry lookup", op))
	}

	fingerprint, err := commandreceipt.Fingerprint(*expected)
	if err != nil {
		return err
	}

	_, err = commandreceipt.Decode[PositionActivationIntent](row, positionBindingOperation, fingerprint)
	return err
}

func activePositionConflictPrerequisite(owner PositionActivationIntent, proof PositionLookupEvidence) commandreceipt.ExecutionPrerequisite {
	return commandreceipt.ExecutionPrerequisite{
		CommandID:         owner.Journal.CommandID,
		Operation:         positionActivationCommand,
		ConflictFenceOnly: true,
		Validate: func(row repo.FinancialCommandExecution) error {
			const op = "merchantsettlementuc.activePositionConflictPrerequisite"
			fingerprint, err := commandreceipt.Fingerprint(owner)
			if err != nil {
				return err
			}

			if row.Fingerprint != fingerprint || owner.Command.PositionID != proof.Result.Position.ID ||
				owner.Command.MerchantID != proof.Intent.MerchantID {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: lookup position differs from local activation", op))
			}

			// A persisted activation receipt is historical. Check its
			// identity, but never confuse its initial version with the
			// current eligible version from FC.
			if row.Status == repo.FinancialCommandSucceeded {
				var accepted extmerchantsettlement.SettlementPosition
				err = json.Unmarshal(row.Result, &accepted)
				if err != nil || accepted.ID != proof.Result.Position.ID || accepted.Version != 2 {
					return cerr.Conflict(fmt.Errorf("%s: conflicting accepted position", op))
				}
			}

			return nil
		},
	}
}

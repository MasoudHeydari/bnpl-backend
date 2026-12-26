package contractuc

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// pinMerchantEntitlementDestination applies the same official FC readiness
// authority to POS and website recognition as to Point recognition. A first
// recognition can read current eligibility; once its immutable command exists,
// only its original destination and version may ever be used for recovery.
func (uc *UseCase) pinMerchantEntitlementDestination(ctx context.Context, contract model.Contract, input extcheckoutpayment.RecordMerchantEntitlementInput) (extcheckoutpayment.RecordMerchantEntitlementInput, error) {
	const op = "contractuc.UseCase.pinMerchantEntitlementDestination"
	var zero extcheckoutpayment.RecordMerchantEntitlementInput
	// Point checkout already holds the exact persisted financial confirmation
	// claim. Its existing destination is part of the command fingerprint.
	if input.SettlementDestination != nil {
		if !input.SettlementDestination.IsValid() {
			return zero, cerr.InvalidArgument(fmt.Errorf("%s: invalid pinned destination", op))
		}
		return input, nil
	}
	id := merchantEntitlementCommandID(contract.ID)
	var stored repo.FinancialCommandExecution
	var found bool
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			var err error
			stored, err = uc.financialExecutions.Lock(ctx, tx, id)
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return nil
			}
			found = err == nil
			return err
		})
	})
	if err != nil {
		return zero, err
	}
	if found {
		if stored.CommandID != id || stored.Operation != merchantEntitlementOperation || stored.HasFinancialConflict() {
			return zero, cerr.Conflict(fmt.Errorf("%s: previous entitlement command requires financial review", op))
		}
		var previous extcheckoutpayment.RecordMerchantEntitlementInput
		if err := json.Unmarshal(stored.ImmutableInput, &previous); err != nil || previous.SettlementDestination == nil || !previous.SettlementDestination.IsValid() {
			return zero, cerr.ServiceUnavailable(fmt.Errorf("%s: persisted entitlement destination is missing or malformed", op))
		}
		input.SettlementDestination = previous.SettlementDestination
		actual, err := commandreceipt.Fingerprint(input)
		if err != nil {
			return zero, err
		}
		prior, err := commandreceipt.Fingerprint(previous)
		if err != nil {
			return zero, err
		}
		if actual != stored.Fingerprint || prior != stored.Fingerprint {
			return zero, cerr.IdempotencyConflict(fmt.Errorf("%s: recognition economics differ from the original command", op))
		}
		return input, nil
	}
	merchant, err := model.ParseExternalMerchantID(input.ExternalMerchantID)
	if err != nil || merchant.IsZero() {
		return zero, cerr.InvalidArgument(fmt.Errorf("%s: invalid merchant identity", op))
	}
	// Never hold a PostgreSQL connection or execution lock during an FC read.
	destination, err := uc.checkoutPaymentClient.ReadSettlementDestination(ctx, merchant)
	if err != nil {
		return zero, err
	}
	if !destination.IsValid() {
		return zero, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: FC readiness lacks valid destination evidence", op))
	}
	input.SettlementDestination = &destination
	return input, nil
}

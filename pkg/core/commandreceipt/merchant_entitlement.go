package commandreceipt

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// MerchantEntitlementOperation is the durable recognition command operation.
const MerchantEntitlementOperation = "merchant_entitlement.record"

// MerchantEntitlementCommandID derives the stable recognition identity from the
// trusted contract ID. Callers must never substitute an arbitrary command ID.
func MerchantEntitlementCommandID(contractID model.ContractID) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.merchant-entitlement.v1:"+contractID.String()))
}

// MerchantEntitlementEvidence holds only authoritative, immutable financial
// facts. Transport replay metadata is deliberately excluded.
type MerchantEntitlementEvidence struct {
	MerchantEntitlementID model.ExternalMerchantEntitlementID
	RecognizedAt          time.Time
}

// MerchantEntitlementPrerequisite binds a financial dependency to the exact
// sale, customer-facing merchant reference and accepted entitlement. The
// destination/currency are supplied for a payout so a caller cannot substitute
// a different destination or currency than the one pinned at recognition.
func MerchantEntitlementPrerequisite(
	contractID model.ContractID,
	merchantID model.ExternalMerchantID,
	entitlementID model.ExternalMerchantEntitlementID,
	destination *model.SettlementDestinationReference,
	currency model.Currency,
) ExecutionPrerequisite {
	return ExecutionPrerequisite{
		CommandID: MerchantEntitlementCommandID(contractID),
		Operation: MerchantEntitlementOperation,
		Validate: func(row repo.FinancialCommandExecution) error {
			const op = "commandreceipt.MerchantEntitlementPrerequisite"

			var input extcheckoutpayment.RecordMerchantEntitlementInput
			err := json.Unmarshal(row.ImmutableInput, &input)
			if err != nil {
				return cerr.ServiceUnavailable(fmt.Errorf("%s: invalid immutable entitlement input: %w", op, err))
			}

			if contractID.IsZero() || merchantID.IsZero() || entitlementID.IsZero() ||
				input.SourceType != "bnpl_contract" || input.SourceID != contractID.String() ||
				input.SourceVersion == nil || *input.SourceVersion != 1 ||
				input.ExternalMerchantID != merchantID.String() {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: entitlement command does not belong to this sale and merchant", op))
			}

			if destination != nil && (input.SettlementDestination == nil ||
				input.SettlementDestination.ID != destination.ID ||
				input.SettlementDestination.Version != destination.Version ||
				!input.SettlementDestination.ObservedAt.Equal(destination.ObservedAt) || input.Currency != string(currency)) {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: entitlement settlement terms differ", op))
			}

			var result MerchantEntitlementEvidence
			err = json.Unmarshal(row.Result, &result)
			if err != nil {
				return cerr.ServiceUnavailable(fmt.Errorf("%s: invalid authoritative entitlement result: %w", op, err))
			}

			if result.MerchantEntitlementID != entitlementID || result.RecognizedAt.IsZero() {
				return cerr.IdempotencyConflict(fmt.Errorf("%s: authoritative entitlement evidence differs", op))
			}

			return nil
		},
	}
}

package merchantsettlementuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extmerchantsettlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// activationIntent derives independent, stable identities from this sale's
// entitlement. The FC position scope is never derived from these identifiers.
func activationIntent(intent PositionLookupIntent) PositionActivationIntent {
	key := "bnpl.merchant-settlement.position-activation.v1:" + intent.ContractID.String() + ":" + intent.EntitlementID.String()
	commandID := uuid.NewSHA1(uuid.NameSpaceOID, []byte(key+":request"))

	return PositionActivationIntent{
		ContractID:    intent.ContractID,
		LookupOutcome: extmerchantsettlement.PositionLookupNoActive,
		Journal: SettlementJournalKey{
			CommandID: commandID,
			ReceiptID: uuid.NewSHA1(uuid.NameSpaceOID, []byte(key+":receipt")),
		},
		Command: extmerchantsettlement.NewPositionCommand{
			RequestID:     commandID,
			PositionID:    uuid.NewSHA1(uuid.NameSpaceOID, []byte(key+":position")),
			MerchantID:    intent.MerchantID,
			EntitlementID: intent.EntitlementID.String(),
		},
	}
}

// resolvePosition obtains current eligibility from FC. Only a genuine
// NO_ACTIVE_POSITION permits the explicitly authorized first activation; FC
// serializes concurrent activations. Returned lookup evidence is independent
// of the receipt of whichever activation won.
func (w *SettlementLifecycle) resolvePosition(
	ctx context.Context,
	intent PositionLookupIntent,
	freshGuard func(context.Context, repo.Tx) error,
) (PositionLookupEvidence, error) {
	const op = "merchantsettlementuc.SettlementLifecycle.ResolvePosition"

	observed, err := w.LookupPosition(ctx, intent)
	if err != nil {
		return PositionLookupEvidence{}, err
	}

	candidate := activationIntent(intent)
	switch observed.Result.Outcome {
	case extmerchantsettlement.PositionLookupActive:
		// If we lost the receipt for the active candidate created by this sale,
		// recover its original command. A different eligible Position is not
		// a reason to create a replacement candidate.
		if observed.Result.Position.ID == candidate.Command.PositionID {
			_, journaled, err := commandreceipt.Read[PositionActivationIntent](
				ctx,
				w.pool,
				w.receipts,
				candidate.Journal.CommandID,
				positionActivationCommand,
				candidate,
			)
			if err != nil {
				return PositionLookupEvidence{}, err
			}

			if journaled {
				_, err = w.authorizePositionActivation(ctx, candidate, nil, freshGuard)
				if err != nil {
					return PositionLookupEvidence{}, err
				}
			}
		}

		return observed, nil

	case extmerchantsettlement.PositionLookupIneligible:
		return PositionLookupEvidence{}, cerr.Conflict(extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassPermanentFailedPrecondition, fmt.Errorf("%s: active FC position is ineligible for this entitlement", op)))

	case extmerchantsettlement.PositionLookupNoActive:
		// The command's lease and journal preserve the original identity even
		// if the lookup is stale or the activation reply is lost.
		_, activateErr := w.authorizePositionActivation(ctx, candidate, &observed, freshGuard)
		if activateErr != nil {
			if !canLookupAfterActivationRejection(activateErr) {
				return PositionLookupEvidence{}, activateErr
			}
			// FAILED_PRECONDITION is generic. Only a fresh eligible read
			// can establish that a concurrent activation won.
			latest, err := w.LookupPosition(ctx, intent)
			if err != nil {
				return PositionLookupEvidence{}, &positionFallbackLookupError{activation: activateErr, lookup: err}
			}

			if latest.Result.Outcome != extmerchantsettlement.PositionLookupActive {
				return PositionLookupEvidence{}, activateErr
			}

			return latest, nil
		}

		// Acceptance of activation is historical evidence, not proof of
		// current eligibility or of the current version for RequestSettlement.
		latest, err := w.LookupPosition(ctx, intent)
		if err != nil {
			return PositionLookupEvidence{}, err
		}

		if latest.Result.Outcome != extmerchantsettlement.PositionLookupActive {
			return PositionLookupEvidence{}, cerr.ServiceUnavailable(fmt.Errorf("%s: accepted activation not yet eligible in current FC lookup", op))
		}

		return latest, nil

	default:
		return PositionLookupEvidence{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: unsupported lookup outcome", op))
	}
}

// positionFallbackLookupError retains the historical rejection for diagnostics
// while exposing only the current read failure to error classification.
// The rejected command remains durably journaled; retry cannot authorize
// another activation, nor spend a financial write token on the lookup.
type positionFallbackLookupError struct {
	activation error
	lookup     error
}

func (e *positionFallbackLookupError) Error() string {
	return fmt.Sprintf("position activation rejected: %v; authoritative fallback lookup failed: %v", e.activation, e.lookup)
}

func (e *positionFallbackLookupError) Unwrap() error {
	return e.lookup
}

// canLookupAfterActivationRejection distinguishes a clean FC rejection from
// a send error joined with a local persistence failure. In particular a
// financial evidence incident must never be treated as an ordinary race.
// Exhaustion of the activation's write budget does not prohibit a read.
func canLookupAfterActivationRejection(err error) bool {
	if !isActivationPrecondition(err) || errors.Is(err, commandreceipt.ErrFinancialEvidenceConflict) {
		return false
	}

	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		if joined, ok := cause.(interface{ Unwrap() []error }); ok {
			for _, child := range joined.Unwrap() {
				if !canLookupAfterActivationRejection(child) && !errors.Is(child, commandreceipt.ErrFinancialDispatchBudgetExhausted) {
					return false
				}
			}
		}

		if cerr.IsCode(cause, cerr.CodeIdempotencyConflict) {
			return false
		}
	}

	return true
}

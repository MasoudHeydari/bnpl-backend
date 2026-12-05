package merchant

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Admission boundaries
//
// Merchant Reference admission gates only operations that CREATE a new BNPL
// resource or credit obligation:
//
//   - Partner Create when a new checkout attempt would be inserted
//   - decisionuc.Create when a new Decision would be persisted
//   - Confirm's fresh open -> confirming claim (the Contract originates here)
//   - Terminal Provision when a new terminal would be created
//
// It never gates idempotent replay (including terminal issuance replay within
// its TTL), repayment, Financial Core reconciliation, safe cancellation, or
// credential rotation/retirement. Every gate follows the same protocol: a
// pre-transaction peek may admit up front, the write transaction re-classifies
// under locks and rolls back (before any write) when a new resource would be
// created without admission for that exact call, and the caller admits OUTSIDE
// the transaction and retries a bounded number of times. Network calls never run
// inside a database transaction. Cross-service TOCTOU remains: Merchant may
// revoke between admission and the local commit.

// ErrNewCheckoutNotAllowed means Merchant Reference does not currently admit
// new BNPL credit origination for the outlet. Callers map it to their own
// public error; it must never be used to block repayment, reconciliation, safe
// cancellation, or credential retirement.
var ErrNewCheckoutNotAllowed = errors.New("merchant reference denies new checkout")

// ErrTerminalSetupNotAllowed means Merchant Reference does not currently admit
// first-time terminal provisioning for the outlet.
var ErrTerminalSetupNotAllowed = errors.New("merchant reference denies terminal setup")

// AdmitNewCheckout fails closed unless Merchant Reference currently admits new
// checkout (credit origination) for merchantID/outletID.
//
// It performs a network call and MUST be invoked outside any database
// transaction. Transport and Reference errors are returned wrapped so callers
// can classify them; an explicit or contradictory denial yields
// ErrNewCheckoutNotAllowed.
func AdmitNewCheckout(
	ctx context.Context,
	client ReferenceClient,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	channel model.PurchaseChannel,
) (AdmissionEvidence, error) {
	const op = "merchant.AdmitNewCheckout"

	outletRef, err := client.GetOutlet(ctx, merchantID, outletID)
	if err != nil {
		return AdmissionEvidence{}, fmt.Errorf("%s: get outlet reference: %w", op, err)
	}

	if outletRef.MerchantID != merchantID || outletRef.OutletID != outletID {
		return AdmissionEvidence{}, fmt.Errorf("%s: reference identity mismatch: %w", op, ErrNewCheckoutNotAllowed)
	}

	if !outletRef.ValidVersions() || outletRef.Status != OperationalStatusActive || outletRef.OrderPreparationOnly || !outletRef.Bnpl.NewCheckoutAllowed {
		return AdmissionEvidence{}, fmt.Errorf("%s: new checkout not allowed: %w", op, ErrNewCheckoutNotAllowed)
	}

	if !outletRef.SupportsChannel(channel) {
		return AdmissionEvidence{}, fmt.Errorf("%s: purchase channel not supported: %w", op, ErrNewCheckoutNotAllowed)
	}

	return outletRef.Evidence(), nil
}

// AdmitTerminalSetup fails closed unless Merchant Reference currently admits
// terminal provisioning for merchantID/outletID. Same transaction rules as
// AdmitNewCheckout: call it outside any database transaction.
func AdmitTerminalSetup(
	ctx context.Context,
	client ReferenceClient,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
) (AdmissionEvidence, error) {
	const op = "merchant.AdmitTerminalSetup"

	outletRef, err := client.GetOutlet(ctx, merchantID, outletID)
	if err != nil {
		return AdmissionEvidence{}, fmt.Errorf("%s: get outlet reference: %w", op, err)
	}

	if outletRef.MerchantID != merchantID || outletRef.OutletID != outletID {
		return AdmissionEvidence{}, fmt.Errorf("%s: reference identity mismatch: %w", op, ErrTerminalSetupNotAllowed)
	}

	if !outletRef.ValidVersions() || outletRef.Status != OperationalStatusActive || outletRef.OrderPreparationOnly || !outletRef.Bnpl.TerminalSetupAllowed {
		return AdmissionEvidence{}, fmt.Errorf("%s: terminal setup not allowed: %w", op, ErrTerminalSetupNotAllowed)
	}

	return outletRef.Evidence(), nil
}

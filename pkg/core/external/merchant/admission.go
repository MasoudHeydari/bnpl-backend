package merchant

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Admission boundaries
//
// Admission gates only operations that CREATE a new BNPL resource or credit
// obligation:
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
// inside a database transaction.
//
// Authority split: Merchant Reference supplies commercial facts only (outlet is
// ACTIVE, not order-preparation-only, and exposes the requested sales surface).
// Whether BNPL credit may originate is a BNPL-local decision enforced by the
// calling use case inside the write transaction (merchant profile ACTIVE,
// enabled credit kinds, approved financing/channel eligibility). Merchant allow
// predicates are never consulted. Cross-service TOCTOU remains: Merchant may
// change between admission and the local commit.

// ErrNewCheckoutNotAllowed means Merchant Reference commercial facts do not
// currently permit new BNPL credit origination for the outlet. Callers map it to their own
// public error; it must never be used to block repayment, reconciliation, safe
// cancellation, or credential retirement.
var ErrNewCheckoutNotAllowed = errors.New("merchant reference denies new checkout")

// ErrTerminalSetupNotAllowed means Merchant Reference commercial facts do not
// currently permit first-time terminal provisioning for the outlet.
var ErrTerminalSetupNotAllowed = errors.New("merchant reference denies terminal setup")

// AdmitNewCheckout fails closed unless Merchant Reference commercial facts
// permit new checkout (credit origination) for merchantID/outletID: the outlet
// is ACTIVE, not order-preparation-only, and supports channel.
//
// It performs a network call and MUST be invoked outside any database
// transaction. Transport and Reference errors are returned wrapped so callers
// can classify them; a commercial-fact denial yields ErrNewCheckoutNotAllowed.
func AdmitNewCheckout(
	ctx context.Context,
	client ReferenceClient,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	channel model.PurchaseChannel,
) (AdmissionEvidence, error) {
	const op = "merchant.AdmitNewCheckout"

	outletRef, commercial, err := readCommercialAdmission(ctx, client, merchantID, outletID, ErrNewCheckoutNotAllowed)
	if err != nil {
		return AdmissionEvidence{}, fmt.Errorf("%s: %w", op, err)
	}

	if outletRef.Status != OperationalStatusActive || outletRef.OrderPreparationOnly {
		return AdmissionEvidence{}, fmt.Errorf("%s: new checkout not allowed: %w", op, ErrNewCheckoutNotAllowed)
	}

	if !outletRef.SupportsChannel(channel) {
		return AdmissionEvidence{}, fmt.Errorf("%s: purchase channel not supported: %w", op, ErrNewCheckoutNotAllowed)
	}

	evidence := outletRef.Evidence()
	evidence.MerchantFingerprint = commercial.fingerprint()
	evidence.ContractingSubjectID = commercial.ContractingSubjectID
	return evidence, nil
}

// AdmitTerminalSetup fails closed unless Merchant Reference commercial facts
// permit terminal provisioning for the requested online or POS channel at
// an ACTIVE outlet that is not order-preparation-only. Same transaction rules as
// AdmitNewCheckout: call it outside any database transaction.
func AdmitTerminalSetup(
	ctx context.Context,
	client ReferenceClient,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	channel model.PurchaseChannel,
) (AdmissionEvidence, error) {
	const op = "merchant.AdmitTerminalSetup"

	if err := model.ValidateMerchantTerminalChannel(channel); err != nil {
		return AdmissionEvidence{}, fmt.Errorf("%s: invalid terminal channel: %w", op, ErrTerminalSetupNotAllowed)
	}

	outletRef, commercial, err := readCommercialAdmission(ctx, client, merchantID, outletID, ErrTerminalSetupNotAllowed)
	if err != nil {
		return AdmissionEvidence{}, fmt.Errorf("%s: %w", op, err)
	}

	if outletRef.Status != OperationalStatusActive || outletRef.OrderPreparationOnly {
		return AdmissionEvidence{}, fmt.Errorf("%s: terminal setup not allowed: %w", op, ErrTerminalSetupNotAllowed)
	}

	if !outletRef.SupportsChannel(channel) {
		return AdmissionEvidence{}, fmt.Errorf("%s: terminal channel not supported: %w", op, ErrTerminalSetupNotAllowed)
	}

	evidence := outletRef.Evidence()
	evidence.MerchantFingerprint = commercial.fingerprint()
	evidence.ContractingSubjectID = commercial.ContractingSubjectID
	return evidence, nil
}

// readCommercialAdmission binds a separate authoritative Merchant read to the
// Outlet read. It never uses an Outlet counter as a Merchant counter.
func readCommercialAdmission(
	ctx context.Context,
	client ReferenceClient,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	denied error,
) (OutletRef, MerchantRef, error) {
	const op = "merchant.readCommercialAdmission"
	commercial, err := client.GetMerchant(ctx, merchantID)
	if errors.Is(err, ErrReferenceNotFound) {
		return OutletRef{}, MerchantRef{}, fmt.Errorf("%s: merchant not found: %w", op, denied)
	}

	if err != nil {
		return OutletRef{}, MerchantRef{}, fmt.Errorf("%s: get merchant reference: %w", op, err)
	}

	if commercial.MerchantID != merchantID || commercial.AggregateVersion <= 0 || !commercial.CommercialStatus.IsValid() {
		return OutletRef{}, MerchantRef{}, fmt.Errorf("%s: invalid merchant reference: %w", op, ErrProtocolFailure)
	}

	if commercial.CommercialStatus != OperationalStatusActive {
		return OutletRef{}, MerchantRef{}, fmt.Errorf("%s: merchant is not active: %w", op, denied)
	}

	outlet, err := client.GetOutlet(ctx, merchantID, outletID)
	if err != nil {
		return OutletRef{}, MerchantRef{}, fmt.Errorf("%s: get outlet reference: %w", op, err)
	}

	if outlet.MerchantID != merchantID || outlet.OutletID != outletID || !outlet.ValidVersions() || !outlet.Status.IsValid() {
		return OutletRef{}, MerchantRef{}, fmt.Errorf("%s: invalid outlet reference: %w", op, ErrProtocolFailure)
	}

	if outlet.Versions.MerchantAggregateVersion != 0 && outlet.Versions.MerchantAggregateVersion != commercial.AggregateVersion {
		return OutletRef{}, MerchantRef{}, fmt.Errorf("%s: conflicting merchant versions: %w", op, ErrProtocolFailure)
	}

	outlet.Versions.MerchantAggregateVersion = commercial.AggregateVersion
	return outlet, commercial, nil
}

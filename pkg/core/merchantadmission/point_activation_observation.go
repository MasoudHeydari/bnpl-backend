package merchantadmission

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// PointActivationObservation contains current provider facts for one attempt
// at activation. It never grants sales authority or reserves a payout route.
type PointActivationObservation struct {
	scope       model.MerchantPointPaymentLinkScope
	revision    int64
	merchant    merchant.MerchantRef
	channel     model.SalesChannelSnapshot
	destination model.SettlementDestinationReference
}

// MerchantRevision identifies the exact current commercial observation.
func (o PointActivationObservation) MerchantRevision() (int64, time.Time) {
	return o.merchant.AggregateVersion, o.merchant.ObservedAt
}

// ContractingSubject returns only the reference used to bind commercial and legal facts.
func (o PointActivationObservation) ContractingSubject() model.ExternalSubjectID {
	return o.merchant.ContractingSubjectID
}

// Channel is the authoritative Merchant observation to bind at activation.
func (o PointActivationObservation) Channel() model.SalesChannelSnapshot {
	return o.channel
}

// Destination is the observed FC reference, not a reservation or payment.
func (o PointActivationObservation) Destination() model.SettlementDestinationReference {
	return o.destination
}

// ObservePointActivation reads providers outside the write transaction. The
// caller must subsequently validate the observation against the locked point.
func ObservePointActivation(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	point model.MerchantAcceptancePoint,
	readMerchant func(context.Context, model.ExternalMerchantID) (merchant.MerchantRef, error),
	readChannel func(context.Context, model.ExternalMerchantID, model.ExternalSalesChannelID) (model.SalesChannelSnapshot, error),
	readDestination func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error),
	now func() time.Time,
) (PointActivationObservation, error) {
	const op = "merchantadmission.ObservePointActivation"

	if readMerchant == nil || readChannel == nil || readDestination == nil || now == nil {
		return PointActivationObservation{}, cerr.InternalError(fmt.Errorf("%s: provider readers and clock are required", op))
	}

	if !validPointActivationScope(scope, point) {
		return PointActivationObservation{}, cerr.Conflict(fmt.Errorf("%s: exact pending point binding is required", op))
	}

	commercial, err := readMerchant(ctx, scope.ExternalMerchantID)
	if err != nil {
		return PointActivationObservation{}, fmt.Errorf("%s: read merchant registration: %w", op, err)
	}

	if !currentPointActivationMerchant(scope.ExternalMerchantID, commercial, now().UTC()) {
		return PointActivationObservation{}, cerr.Conflict(fmt.Errorf("%s: merchant registration or commercial status is not eligible", op))
	}

	channel, err := readChannel(ctx, scope.ExternalMerchantID, point.SalesChannel.ID)
	if err != nil {
		return PointActivationObservation{}, fmt.Errorf("%s: read merchant channel: %w", op, err)
	}

	if blocker := checkPointChannelContinuity(point, &channel, now().UTC()); blocker != "" {
		return PointActivationObservation{}, cerr.Conflict(fmt.Errorf("%s: %s", op, blocker))
	}

	destination, err := readDestination(ctx, scope.ExternalMerchantID)
	if err != nil {
		return PointActivationObservation{}, fmt.Errorf("%s: read settlement readiness: %w", op, err)
	}

	observation := PointActivationObservation{
		scope: scope, revision: point.LifecycleRevision, merchant: commercial, channel: channel, destination: destination,
	}
	if err := observation.ValidateFor(scope, point, now().UTC()); err != nil {
		return PointActivationObservation{}, err
	}

	return observation, nil
}

// ValidateFor rejects reuse after a change of scope, channel or lifecycle.
// Call inside the command transaction after locking the current local point.
func (o PointActivationObservation) ValidateFor(
	scope model.MerchantPointPaymentLinkScope,
	point model.MerchantAcceptancePoint,
	at time.Time,
) error {
	const op = "merchantadmission.PointActivationObservation.ValidateFor"

	if o.scope != scope || o.revision != point.LifecycleRevision || !validPointActivationScope(scope, point) {
		return cerr.Conflict(fmt.Errorf("%s: pending point binding changed", op))
	}

	if !currentPointActivationMerchant(scope.ExternalMerchantID, o.merchant, at) {
		return cerr.Conflict(fmt.Errorf("%s: merchant registration or commercial status is not eligible", op))
	}

	if blocker := checkPointChannelContinuity(point, &o.channel, at); blocker != "" {
		return cerr.Conflict(fmt.Errorf("%s: %s", op, blocker))
	}

	if !o.destination.IsValid() || o.destination.ObservedAt.After(at) ||
		o.destination.ObservedAt.Before(point.SalesChannel.ObservedAt) {
		return cerr.ExternalServiceUnavailable(fmt.Errorf("%s: invalid settlement readiness observation", op))
	}

	return nil
}

func validPointActivationScope(
	scope model.MerchantPointPaymentLinkScope,
	point model.MerchantAcceptancePoint,
) bool {
	return !scope.MerchantProfileID.IsZero() && !scope.ExternalMerchantID.IsZero() && !scope.AcceptancePointID.IsZero() &&
		point.MerchantProfileID == scope.MerchantProfileID && point.ID == scope.AcceptancePointID &&
		point.LifecycleRevision >= 0 && point.Status == model.PendingReadinessAcceptancePointStatus &&
		point.SalesChannel.ValidateBinding(scope.ExternalMerchantID, point.SalesChannel.ID) == nil
}

func currentPointActivationMerchant(
	owner model.ExternalMerchantID,
	ref merchant.MerchantRef,
	at time.Time,
) bool {
	return !at.IsZero() && ref.MerchantID == owner && !ref.ContractingSubjectID.IsZero() &&
		ref.CommercialStatus == merchant.OperationalStatusActive && ref.AggregateVersion > 0 &&
		!ref.ObservedAt.IsZero() && !ref.ObservedAt.After(at) &&
		ref.MerchantType != nil && *ref.MerchantType == merchant.IndividualMerchantType &&
		ref.BaseRegistration != nil && *ref.BaseRegistration == merchant.CompletedBaseRegistration
}

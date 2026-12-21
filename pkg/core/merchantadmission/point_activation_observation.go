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
	status      model.MerchantAcceptancePointStatus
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
	return observePointProviders(ctx, scope, point, model.PendingReadinessAcceptancePointStatus, readMerchant, readChannel, readDestination, now)
}

// ObservePointLinkPublication refreshes the same merchant, channel and payout
// tuple immediately before a public-link command. It never replaces a changed
// destination with a different FC reference.
func ObservePointLinkPublication(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	point model.MerchantAcceptancePoint,
	activation model.PointActivationEvidence,
	readMerchant func(context.Context, model.ExternalMerchantID) (merchant.MerchantRef, error),
	readChannel func(context.Context, model.ExternalMerchantID, model.ExternalSalesChannelID) (model.SalesChannelSnapshot, error),
	readDestination func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error),
	now func() time.Time,
) (PointActivationObservation, error) {
	const op = "merchantadmission.ObservePointLinkPublication"

	if !activation.SettlementDestination.IsValid() || activation.MerchantReferenceVersion <= 0 ||
		activation.MerchantObservedAt.IsZero() || point.LifecycleRevision <= 0 ||
		point.ValidateCurrentSalesChannel(activation.Channel) != nil {
		return PointActivationObservation{}, cerr.Conflict(fmt.Errorf("%s: exact active evidence is required", op))
	}

	out, err := observePointProviders(ctx, scope, point, model.ActiveAcceptancePointStatus, readMerchant, readChannel, readDestination, now)
	if err != nil {
		return PointActivationObservation{}, err
	}

	if err := out.ValidatePublicationFor(scope, point, activation, now().UTC()); err != nil {
		return PointActivationObservation{}, err
	}

	return out, nil
}

func observePointProviders(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	point model.MerchantAcceptancePoint,
	requiredStatus model.MerchantAcceptancePointStatus,
	readMerchant func(context.Context, model.ExternalMerchantID) (merchant.MerchantRef, error),
	readChannel func(context.Context, model.ExternalMerchantID, model.ExternalSalesChannelID) (model.SalesChannelSnapshot, error),
	readDestination func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error),
	now func() time.Time,
) (PointActivationObservation, error) {
	const op = "merchantadmission.ObservePointActivation"

	if readMerchant == nil || readChannel == nil || readDestination == nil || now == nil {
		return PointActivationObservation{}, cerr.InternalError(fmt.Errorf("%s: provider readers and clock are required", op))
	}

	if !validPointObservationScope(scope, point, requiredStatus) {
		return PointActivationObservation{}, cerr.Conflict(fmt.Errorf("%s: exact pending point binding is required", op))
	}

	observation, err := observePointCommercial(ctx, scope, point, requiredStatus, readMerchant, readChannel, now)
	if err != nil {
		return PointActivationObservation{}, err
	}

	destination, err := readDestination(ctx, scope.ExternalMerchantID)
	if err != nil {
		return PointActivationObservation{}, fmt.Errorf("%s: read settlement readiness: %w", op, err)
	}

	observation.destination = destination
	if err := observation.validate(scope, point, now().UTC(), requiredStatus); err != nil {
		return PointActivationObservation{}, err
	}

	return observation, nil
}

// ObservePointLinkCommercial refreshes Merchant and channel facts for an
// informational link. This path does not call FC or grant financial authority.
func ObservePointLinkCommercial(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	point model.MerchantAcceptancePoint,
	readMerchant func(context.Context, model.ExternalMerchantID) (merchant.MerchantRef, error),
	readChannel func(context.Context, model.ExternalMerchantID, model.ExternalSalesChannelID) (model.SalesChannelSnapshot, error),
	now func() time.Time,
) (PointActivationObservation, error) {
	return observePointCommercial(
		ctx,
		scope,
		point,
		model.ActiveAcceptancePointStatus,
		readMerchant,
		readChannel,
		now,
	)
}

func observePointCommercial(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	point model.MerchantAcceptancePoint,
	requiredStatus model.MerchantAcceptancePointStatus,
	readMerchant func(context.Context, model.ExternalMerchantID) (merchant.MerchantRef, error),
	readChannel func(context.Context, model.ExternalMerchantID, model.ExternalSalesChannelID) (model.SalesChannelSnapshot, error),
	now func() time.Time,
) (PointActivationObservation, error) {
	const op = "merchantadmission.observePointCommercial"
	if readMerchant == nil || readChannel == nil || now == nil {
		return PointActivationObservation{}, cerr.InternalError(fmt.Errorf("%s: Merchant readers and clock are required", op))
	}

	if !validPointObservationScope(scope, point, requiredStatus) {
		return PointActivationObservation{}, cerr.Conflict(fmt.Errorf("%s: exact point binding is required", op))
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

	return PointActivationObservation{
		scope: scope, revision: point.LifecycleRevision, status: requiredStatus, merchant: commercial, channel: channel,
	}, nil
}

// ValidateCommercialPublicationFor rechecks the active scope and Merchant
// evidence, without asserting settlement readiness.
func (o PointActivationObservation) ValidateCommercialPublicationFor(
	scope model.MerchantPointPaymentLinkScope,
	point model.MerchantAcceptancePoint,
	activation model.PointActivationEvidence,
	at time.Time,
) error {
	const op = "merchantadmission.PointActivationObservation.ValidateCommercialPublicationFor"
	if err := o.validateCommercial(scope, point, at, model.ActiveAcceptancePointStatus); err != nil {
		return err
	}

	if point.LifecycleRevision <= 0 || activation.MerchantReferenceVersion <= 0 || activation.MerchantObservedAt.IsZero() ||
		o.merchant.AggregateVersion < activation.MerchantReferenceVersion ||
		o.merchant.ObservedAt.Before(activation.MerchantObservedAt) ||
		o.channel.ObservedAt.Before(activation.Channel.ObservedAt) ||
		point.ValidateCurrentSalesChannel(activation.Channel) != nil {
		return cerr.Conflict(fmt.Errorf("%s: Merchant evidence no longer matches the active point", op))
	}

	return nil
}

// ValidateFor rejects reuse after a change of scope, channel or lifecycle.
// Call inside the command transaction after locking the current local point.
func (o PointActivationObservation) ValidateFor(
	scope model.MerchantPointPaymentLinkScope,
	point model.MerchantAcceptancePoint,
	at time.Time,
) error {
	return o.validate(scope, point, at, model.PendingReadinessAcceptancePointStatus)
}

// ValidatePublicationFor checks freshly observed facts against the locked
// active lifecycle record rather than a candidate activation.
func (o PointActivationObservation) ValidatePublicationFor(
	scope model.MerchantPointPaymentLinkScope,
	point model.MerchantAcceptancePoint,
	activation model.PointActivationEvidence,
	at time.Time,
) error {
	const op = "merchantadmission.PointActivationObservation.ValidatePublicationFor"

	if err := o.validate(scope, point, at, model.ActiveAcceptancePointStatus); err != nil {
		return err
	}

	if point.LifecycleRevision <= 0 || !activation.SettlementDestination.IsValid() ||
		activation.MerchantReferenceVersion <= 0 || activation.MerchantObservedAt.IsZero() ||
		o.merchant.AggregateVersion < activation.MerchantReferenceVersion ||
		o.merchant.ObservedAt.Before(activation.MerchantObservedAt) ||
		o.channel.ObservedAt.Before(activation.Channel.ObservedAt) ||
		o.destination.ObservedAt.Before(activation.SettlementDestination.ObservedAt) ||
		o.destination.ID != activation.SettlementDestination.ID ||
		o.destination.Version != activation.SettlementDestination.Version ||
		point.ValidateCurrentSalesChannel(activation.Channel) != nil {
		return cerr.Conflict(fmt.Errorf("%s: provider evidence no longer matches the active point", op))
	}

	return nil
}

func (o PointActivationObservation) validate(
	scope model.MerchantPointPaymentLinkScope,
	point model.MerchantAcceptancePoint,
	at time.Time,
	requiredStatus model.MerchantAcceptancePointStatus,
) error {
	const op = "merchantadmission.PointActivationObservation.ValidateFor"

	if err := o.validateCommercial(scope, point, at, requiredStatus); err != nil {
		return err
	}

	if !o.destination.IsValid() || o.destination.ObservedAt.After(at) ||
		o.destination.ObservedAt.Before(point.SalesChannel.ObservedAt) {
		return cerr.ExternalServiceUnavailable(fmt.Errorf("%s: invalid settlement readiness observation", op))
	}

	return nil
}

func (o PointActivationObservation) validateCommercial(
	scope model.MerchantPointPaymentLinkScope,
	point model.MerchantAcceptancePoint,
	at time.Time,
	requiredStatus model.MerchantAcceptancePointStatus,
) error {
	const op = "merchantadmission.PointActivationObservation.validateCommercial"

	if o.scope != scope || o.revision != point.LifecycleRevision || o.status != requiredStatus || !validPointObservationScope(scope, point, requiredStatus) {
		return cerr.Conflict(fmt.Errorf("%s: pending point binding changed", op))
	}

	if !currentPointActivationMerchant(scope.ExternalMerchantID, o.merchant, at) {
		return cerr.Conflict(fmt.Errorf("%s: merchant registration or commercial status is not eligible", op))
	}

	if blocker := checkPointChannelContinuity(point, &o.channel, at); blocker != "" {
		return cerr.Conflict(fmt.Errorf("%s: %s", op, blocker))
	}

	return nil
}

func validPointObservationScope(
	scope model.MerchantPointPaymentLinkScope,
	point model.MerchantAcceptancePoint,
	requiredStatus model.MerchantAcceptancePointStatus,
) bool {
	return !scope.MerchantProfileID.IsZero() && !scope.ExternalMerchantID.IsZero() && !scope.AcceptancePointID.IsZero() &&
		point.MerchantProfileID == scope.MerchantProfileID && point.ID == scope.AcceptancePointID &&
		point.LifecycleRevision >= 0 && point.Status == requiredStatus &&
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

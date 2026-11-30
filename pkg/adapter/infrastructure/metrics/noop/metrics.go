package noop

import (
	"context"
	"time"

	coremetrics "github.com/parstis/bnpl-backend/pkg/core/metrics"
)

// BusinessMetrics discards both business and infrastructure metric observations.
//
// Use this provider in tests and environments where metric collection is
// intentionally disabled. It owns no resources and intentionally exposes no
// Prometheus HTTP handler.
type BusinessMetrics struct{}

// New returns a no-op implementation of the complete runtime metrics contract.
func New() coremetrics.RuntimeMetrics { return BusinessMetrics{} }

// CheckoutDecisionCreated intentionally discards the observation.
func (BusinessMetrics) CheckoutDecisionCreated(context.Context, string) {}

// ContractCreated intentionally discards the observation.
func (BusinessMetrics) ContractCreated(context.Context, string) {}

// PaymentAttemptCompleted intentionally discards the observation.
func (BusinessMetrics) PaymentAttemptCompleted(context.Context, string, string) {}

// InstallmentStateChanged intentionally discards the observation.
func (BusinessMetrics) InstallmentStateChanged(context.Context, string, string) {}

// ShortLinkCreated intentionally discards the observation.
func (BusinessMetrics) ShortLinkCreated(context.Context, string) {}

// ShortLinkResolved intentionally discards the observation.
func (BusinessMetrics) ShortLinkResolved(context.Context, string) {}

// ShortLinkCodeCollision intentionally discards the observation.
func (BusinessMetrics) ShortLinkCodeCollision(context.Context) {}

// ShortLinkResolveLatency intentionally discards the observation.
func (BusinessMetrics) ShortLinkResolveLatency(context.Context, time.Duration) {}

// RepaymentReminderJobCompleted intentionally discards the observation.
func (BusinessMetrics) RepaymentReminderJobCompleted(context.Context, string) {}

// RepaymentReminderJobDuration intentionally discards the observation.
func (BusinessMetrics) RepaymentReminderJobDuration(context.Context, time.Duration) {}

// RepaymentReminderCandidatesObserved intentionally discards the observation.
func (BusinessMetrics) RepaymentReminderCandidatesObserved(context.Context, int) {}

// RepaymentReminderEligibleCustomersObserved intentionally discards the observation.
func (BusinessMetrics) RepaymentReminderEligibleCustomersObserved(context.Context, int) {}

// RepaymentReminderCreated intentionally discards the observation.
func (BusinessMetrics) RepaymentReminderCreated(context.Context, string) {}

// RepaymentReminderSkipped intentionally discards the observation.
func (BusinessMetrics) RepaymentReminderSkipped(context.Context, string) {}

// CollectionsAssessmentJobCompleted intentionally discards the observation.
func (BusinessMetrics) CollectionsAssessmentJobCompleted(context.Context, string) {}

// CollectionsAssessmentJobDuration intentionally discards the observation.
func (BusinessMetrics) CollectionsAssessmentJobDuration(context.Context, time.Duration) {}

// CollectionsAssessmentCustomersObserved intentionally discards the observation.
func (BusinessMetrics) CollectionsAssessmentCustomersObserved(context.Context, int) {}

// CollectionsDefaulted intentionally discards the observation.
func (BusinessMetrics) CollectionsDefaulted(context.Context, int) {}

// CollectionsRecovered intentionally discards the observation.
func (BusinessMetrics) CollectionsRecovered(context.Context, int) {}

// CollectionsAssessmentSkipped intentionally discards the observation.
func (BusinessMetrics) CollectionsAssessmentSkipped(context.Context, int) {}

// MerchantProgressDeliveryCompleted intentionally discards the observation.
func (BusinessMetrics) MerchantProgressDeliveryCompleted(context.Context, string) {}

// MerchantProgressBlocked intentionally discards the observation.
func (BusinessMetrics) MerchantProgressBlocked(context.Context, string) {}

// MerchantProgressStalledByBlocked intentionally discards the observation.
func (BusinessMetrics) MerchantProgressStalledByBlocked(context.Context, int) {}

// MerchantProgressDeliveryRequeued intentionally discards the observation.
func (BusinessMetrics) MerchantProgressDeliveryRequeued(context.Context) {}

// OutboundHTTPInFlightChanged intentionally discards the gauge delta.
func (BusinessMetrics) OutboundHTTPInFlightChanged(context.Context, int) {}

// OutboundHTTPQueueDepthChanged intentionally discards the gauge delta.
func (BusinessMetrics) OutboundHTTPQueueDepthChanged(context.Context, int) {}

// OutboundHTTPQueueWaitObserved intentionally discards the queue wait sample.
func (BusinessMetrics) OutboundHTTPQueueWaitObserved(context.Context, time.Duration) {}

// OutboundHTTPRequestCompleted intentionally discards the request observation.
func (BusinessMetrics) OutboundHTTPRequestCompleted(context.Context, string, string, time.Duration) {}

// OutboundHTTPSaturated intentionally discards the saturation observation.
func (BusinessMetrics) OutboundHTTPSaturated(context.Context) {}

var _ coremetrics.RuntimeMetrics = BusinessMetrics{}

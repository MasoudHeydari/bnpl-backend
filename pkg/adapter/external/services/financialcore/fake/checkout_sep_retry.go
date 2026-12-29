//go:build development

package fake

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	paymentv1 "github.com/parstis/bnpl-backend/gen/proto/financial/payment/v1"
	checkoutgrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/checkoutpayment/grpc"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fakerules"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const sepUnresolvedWindow = 30 * time.Minute

// SEPVerifyEvidence is explicit simulated FC-side provider evidence, never a
// BNPL client claim. No retry is eligible merely because an attempt is old.
type SEPVerifyEvidence struct {
	NeverDispatched   bool
	VerifyStartedAt   *time.Time
	RiskPolicyEnabled bool
	PositiveRecorded  bool
}

// SetCheckoutSEPVerifyEvidence is a test fixture control, not a BNPL public
// API. It records the actual simulated predecessor's FC-side evidence.
func (c *Client) SetCheckoutSEPVerifyEvidence(intentID, attemptID string, evidence SEPVerifyEvidence) error {
	const op = "financialcorefake.Client.SetCheckoutSEPVerifyEvidence"

	c.mu.Lock()
	defer c.mu.Unlock()

	entry := c.checkoutsByIntent[intentID]
	if entry == nil || entry.result.PaymentAttemptID != attemptID || entry.wire.GetProviderCode() != "sep" {
		return notFound(op)
	}

	if evidence.NeverDispatched && evidence.VerifyStartedAt != nil ||
		(evidence.VerifyStartedAt != nil && (evidence.VerifyStartedAt.After(c.clock.Now().UTC()) || evidence.VerifyStartedAt.Before(entry.createdAt))) {
		return invalid(op, "contradictory or future verify evidence")
	}

	if entry.sepEvidence != nil && entry.sepEvidence.PositiveRecorded && !evidence.PositiveRecorded {
		return precondition(op, "positive evidence cannot be removed")
	}

	if entry.sepEvidence != nil && entry.sepEvidence.VerifyStartedAt != nil &&
		(evidence.VerifyStartedAt == nil || !evidence.VerifyStartedAt.Equal(*entry.sepEvidence.VerifyStartedAt)) {
		return precondition(op, "a previously started Verify cannot be rewritten")
	}

	if entry.sepAdmission != nil && entry.sepEvidence != nil && entry.sepEvidence.VerifyStartedAt == nil && evidence.VerifyStartedAt != nil {
		return precondition(op, "admitted predecessor cannot start another Verify")
	}

	if evidence.VerifyStartedAt != nil {
		at := evidence.VerifyStartedAt.UTC()
		evidence.VerifyStartedAt = &at
	}

	entry.sepEvidence = &evidence
	if evidence.VerifyStartedAt != nil || evidence.PositiveRecorded {
		if entry.status == extcheckoutpayment.RequiresActionPaymentStatus {
			entry.status = extcheckoutpayment.ProcessingPaymentStatus
		}
	}
	return nil
}

type checkoutSepAdmission struct {
	digest            [32]byte
	value             model.SepRetryAdmission
	predecessor       *checkout
	replacementDigest [32]byte
	replacement       *checkout
}

func sepFailure(op string, code codes.Code, reason extcheckoutpayment.SepRetryFailureReason) error {
	st, err := status.New(code, "SEP simulated authority rejected the command").WithDetails(&errdetails.ErrorInfo{
		Domain: "financial", Reason: string(reason),
	})
	if err != nil {
		return fmt.Errorf("%s: simulated structured rejection: %w", op, err)
	}

	return checkoutgrpc.MapSepRetryDependencyError(lognoop.New(), op, st.Err())
}

// AdmitSepRetry creates one historical admission under the Fake's FC-side
// proof and risk policy fence. Exact replay can observe consumption but never
// creates a second grant.
func (c *Client) AdmitSepRetry(ctx context.Context, input extcheckoutpayment.AdmitSepRetryInput) (model.SepRetryAdmission, error) {
	const op = "financialcorefake.Client.AdmitSepRetry"

	if err := input.Validate(); err != nil {
		return model.SepRetryAdmission{}, sepFailure(op, codes.InvalidArgument, extcheckoutpayment.SepRetryInvalidRequest)
	}

	wire := checkoutgrpc.SepRetryAdmissionRequest(input)
	digest, err := fingerprint(wire)
	if err != nil {
		return model.SepRetryAdmission{}, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	operation := input.Consent.OperationID.String()
	if existing := c.sepAdmissionsByOperation[operation]; existing != nil {
		if existing.digest != digest {
			return model.SepRetryAdmission{}, sepFailure(op, codes.AlreadyExists, extcheckoutpayment.SepRetryOperationConflict)
		}

		return copySEPAdmission(existing.value), nil
	}

	outcome, err := fakerules.Select(ctx, c.rules, paymentv1.CheckoutPaymentService_AdmitSepRetry_FullMethodName, wire, "state")
	if err != nil {
		return model.SepRetryAdmission{}, checkoutgrpc.MapSepRetryDependencyError(lognoop.New(), op, err)
	}

	old := c.checkoutsByIntent[input.PreviousPaymentIntentID]
	if old == nil || old.result.PaymentAttemptID != input.PreviousPaymentAttemptID ||
		old.source != sourceRef(input.SourceType, input.SourceID, input.SourceVersion) {
		return model.SepRetryAdmission{}, sepFailure(op, codes.NotFound, extcheckoutpayment.SepRetryNotFound)
	}

	if old.sepAdmission != nil || old.wire.GetProviderCode() != "sep" || old.receivable != nil ||
		c.hasSEPPositiveEvidence(old) {
		return model.SepRetryAdmission{}, sepFailure(op, codes.FailedPrecondition, extcheckoutpayment.SepRetryNotEligible)
	}

	evidence := old.sepEvidence
	now := c.clock.Now().UTC()
	if evidence == nil {
		return model.SepRetryAdmission{}, sepFailure(op, codes.FailedPrecondition, extcheckoutpayment.SepRetryNotEligible)
	}

	switch input.Consent.Mode {
	case model.SepRetryNeverDispatched:
		if !evidence.NeverDispatched || evidence.VerifyStartedAt != nil {
			return model.SepRetryAdmission{}, sepFailure(op, codes.FailedPrecondition, extcheckoutpayment.SepRetryNotEligible)
		}

	case model.SepRetryUnresolvedAfterWindow:
		if evidence.VerifyStartedAt == nil || now.Before(evidence.VerifyStartedAt.Add(sepUnresolvedWindow)) {
			return model.SepRetryAdmission{}, sepFailure(op, codes.FailedPrecondition, extcheckoutpayment.SepRetryNotEligible)
		}

		if !evidence.RiskPolicyEnabled {
			return model.SepRetryAdmission{}, sepFailure(op, codes.FailedPrecondition, extcheckoutpayment.SepRetryRiskPolicyDisabled)
		}
	}

	admission := &checkoutSepAdmission{
		digest: digest, predecessor: old,
		value: model.SepRetryAdmission{
			ID: externalID(), PreviousPaymentAttemptID: old.result.PaymentAttemptID,
			AcceptedAt: now, Mode: input.Consent.Mode, Status: model.SepRetryRecordedUnconsumed,
		},
	}
	old.sepAdmission = admission
	c.sepAdmissionsByOperation[operation] = admission
	c.sepAdmissionsByID[admission.value.ID] = admission

	if outcome == lostResponse {
		return model.SepRetryAdmission{}, lostResponseFailure()
	}

	return copySEPAdmission(admission.value), nil
}

// CreateSepReplacementCheckout consumes the exact recorded grant once, with
// identical stable debt and obligation. Positive evidence can reject a fresh
// consumption but never rewrites an already committed historical receipt.
func (c *Client) CreateSepReplacementCheckout(
	ctx context.Context,
	input extcheckoutpayment.CreateSepReplacementCheckoutInput,
) (extcheckoutpayment.CreateCheckoutPaymentResult, error) {
	const op = "financialcorefake.Client.CreateSepReplacementCheckout"

	if err := input.Validate(); err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, sepFailure(op, codes.InvalidArgument, extcheckoutpayment.SepRetryInvalidRequest)
	}

	wire := checkoutgrpc.SepReplacementCheckoutRequest(input)
	digest, err := fingerprint(wire)
	if err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	admission := c.sepAdmissionsByID[input.AdmissionID]
	if admission == nil || admission.predecessor.result.PaymentIntentID != input.PreviousPaymentIntentID || admission.value.Mode != input.Mode {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, sepFailure(op, codes.NotFound, extcheckoutpayment.SepRetryNotFound)
	}

	if admission.replacement != nil {
		if admission.replacementDigest != digest {
			return extcheckoutpayment.CreateCheckoutPaymentResult{}, sepFailure(op, codes.AlreadyExists, extcheckoutpayment.SepRetryOperationConflict)
		}

		replayed := admission.replacement.result
		replayed.ReusedIdempotentResult = true
		return replayed, nil
	}

	outcome, err := fakerules.Select(ctx, c.rules, paymentv1.CheckoutPaymentService_CreateSepReplacementCheckout_FullMethodName, wire, "state")
	if err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, checkoutgrpc.MapSepRetryDependencyError(lognoop.New(), op, err)
	}

	old := admission.predecessor
	if c.hasSEPPositiveEvidence(old) {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, sepFailure(op, codes.FailedPrecondition, extcheckoutpayment.SepRetryNotEligible)
	}

	if admission.value.Mode == model.SepRetryUnresolvedAfterWindow && (old.sepEvidence == nil || !old.sepEvidence.RiskPolicyEnabled) {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, sepFailure(op, codes.FailedPrecondition, extcheckoutpayment.SepRetryRiskPolicyDisabled)
	}

	request := wire.GetCheckout()
	if request.GetIdempotencyKey() == "" || request.GetIdempotencyKey() == old.wire.GetIdempotencyKey() ||
		c.checkouts[request.GetIdempotencyKey()] != nil {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, sepFailure(op, codes.AlreadyExists, extcheckoutpayment.SepRetryOperationConflict)
	}

	exact := proto.Clone(old.wire).(*paymentv1.CreateCheckoutPaymentRequest)
	exact.IdempotencyKey = request.GetIdempotencyKey()
	if !proto.Equal(exact, request) {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, sepFailure(op, codes.FailedPrecondition, extcheckoutpayment.SepRetryNotEligible)
	}

	now := c.clock.Now().UTC()
	if !request.GetExpiresAt().AsTime().After(now) {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, sepFailure(op, codes.FailedPrecondition, extcheckoutpayment.SepRetryNotEligible)
	}

	result := extcheckoutpayment.CreateCheckoutPaymentResult{
		InvoiceID: old.result.InvoiceID, PaymentIntentID: externalID(), PaymentAttemptID: externalID(),
		PaymentSessionID: externalID(), Status: extcheckoutpayment.RequiresActionPaymentStatus,
		AmountMinor: old.result.AmountMinor, Currency: old.result.Currency, ExpiresAt: request.GetExpiresAt().AsTime().UTC(),
	}
	result.PaymentLink = c.paymentURL(result.PaymentSessionID)
	entry := &checkout{
		receipt: receipt[extcheckoutpayment.CreateCheckoutPaymentResult]{digest, result},
		source:  old.source, obligationID: old.obligationID, createdAt: now, status: result.Status,
		wire: proto.Clone(request).(*paymentv1.CreateCheckoutPaymentRequest), sepReplacementOf: old,
	}
	// Keep both historical attempts addressable; never change the predecessor's
	// intent, attempt, session or bank outcome.
	c.checkouts[request.GetIdempotencyKey()] = entry
	c.checkoutsByIntent[result.PaymentIntentID] = entry
	c.checkoutsBySession[result.PaymentSessionID] = entry
	admission.replacement = entry
	admission.replacementDigest = digest
	admission.value.Status = model.SepRetryConsumed
	admission.value.ReplacementPaymentIntentID = &result.PaymentIntentID
	admission.value.ReplacementPaymentAttemptID = &result.PaymentAttemptID

	if outcome == lostResponse {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, lostResponseFailure()
	}

	return result, nil
}

func (c *Client) hasSEPPositiveEvidence(target *checkout) bool {
	for _, entry := range c.checkouts {
		if entry.obligationID == target.obligationID && entry.source == target.source &&
			(entry.status == extcheckoutpayment.SucceededPaymentStatus ||
				(entry.sepEvidence != nil && entry.sepEvidence.PositiveRecorded)) {
			return true
		}
	}
	return false
}

func copySEPAdmission(value model.SepRetryAdmission) model.SepRetryAdmission {
	if value.ReplacementPaymentIntentID != nil {
		id := *value.ReplacementPaymentIntentID
		value.ReplacementPaymentIntentID = &id
	}

	if value.ReplacementPaymentAttemptID != nil {
		id := *value.ReplacementPaymentAttemptID
		value.ReplacementPaymentAttemptID = &id
	}

	return value
}

// observeSEPStatus exposes only evidence recorded in the fake state machine.
// Ordinary legacy status observations do not invent candidate fields.
func (c *Client) observeSEPStatus(entry *checkout, result *extcheckoutpayment.GetPaymentStatusResult) {
	if entry.sepEvidence == nil && entry.sepAdmission == nil && entry.sepReplacementOf == nil {
		return
	}

	retryAllowed := false
	result.RetryAllowed = &retryAllowed
	selected := entry.result.PaymentAttemptID
	result.PaymentAttemptID = &selected
	attemptStatus := extcheckoutpayment.StartedAttemptStatus
	finality := extcheckoutpayment.PendingAttemptFinality
	if entry.sepEvidence != nil && entry.sepEvidence.VerifyStartedAt != nil {
		finality = extcheckoutpayment.ReconciliationRequiredAttemptFinality
	}

	if entry.sepEvidence != nil && entry.sepEvidence.PositiveRecorded {
		finality = extcheckoutpayment.SucceededRecordedAttemptFinality
		result.SuccessfulAttemptID = &selected
	}

	switch entry.status {
	case extcheckoutpayment.SucceededPaymentStatus:
		attemptStatus = extcheckoutpayment.SucceededAttemptStatus
		finality = extcheckoutpayment.SucceededRecordedAttemptFinality
		result.SuccessfulAttemptID = &selected

	case extcheckoutpayment.FailedPaymentStatus:
		attemptStatus = extcheckoutpayment.FailedAttemptStatus

	case extcheckoutpayment.CanceledPaymentStatus, extcheckoutpayment.ExpiredPaymentStatus:
		attemptStatus = extcheckoutpayment.CanceledAttemptStatus
	}

	result.AttemptStatus = &attemptStatus
	if attemptStatus == extcheckoutpayment.StartedAttemptStatus || finality == extcheckoutpayment.SucceededRecordedAttemptFinality {
		result.AttemptFinality = &finality
	}

	if !entry.completedAt.IsZero() {
		completedAt := entry.completedAt
		result.AttemptCompletedAt = &completedAt
	}
	if entry.sepAdmission != nil {
		admission := copySEPAdmission(entry.sepAdmission.value)
		result.SepRetryAdmission = &admission
	}
}

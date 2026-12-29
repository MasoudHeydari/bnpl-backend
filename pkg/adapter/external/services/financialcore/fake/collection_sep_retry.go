//go:build development

package fake

import (
	"context"
	"fmt"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	collectiongrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/collectionpayment/grpc"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fakerules"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	external "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type collectionSepAdmission struct {
	entry             *collection
	digest            [32]byte
	value             external.SepRetryAdmission
	replacementDigest [32]byte
	replacement       external.ReplacementReceipt
}

func copyCollectionString(p *string) *string {
	if p == nil {
		return nil
	}
	x := *p
	return &x
}
func copyCollectionAdmission(a external.SepRetryAdmission) external.SepRetryAdmission {
	a.SepRetryAdmission = copySEPAdmission(a.SepRetryAdmission)
	return a
}
func collectionSepFailure(op string, code codes.Code, reason string) error {
	st, err := status.New(code, "collection command rejected").WithDetails(&errdetails.ErrorInfo{Domain: "financial", Reason: "financial.collection_sep_retry." + reason})
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	return collectiongrpc.MapCollectionCommandError(lognoop.New(), op, st.Err())
}
func (c *Client) ReleaseUnstarted(ctx context.Context, i external.ReleaseInput) (external.ReleaseReceipt, error) {
	const op = "financialcorefake.ReleaseUnstarted"
	if err := i.Validate(); err != nil {
		return external.ReleaseReceipt{}, invalid(op, "invalid snapshot")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.collectionsByID[i.CollectionPaymentID]
	if e == nil {
		return external.ReleaseReceipt{}, notFound(op)
	}
	if e.snapshot.SnapshotRevision != i.SnapshotRevision || e.startKey != "" || e.snapshot.PaymentIntentID != "" {
		return external.ReleaseReceipt{}, precondition(op, "started collection cannot be released")
	}
	if e.snapshot.ReservationReleasedAt != nil {
		return external.ReleaseReceipt{CollectionPaymentID: i.CollectionPaymentID, SnapshotRevision: i.SnapshotRevision, ReleasedAt: *e.snapshot.ReservationReleasedAt}, nil
	}
	outcome, err := fakerules.Select(ctx, c.rules, pb.CollectionPaymentService_ReleaseUnstartedCollectionPayment_FullMethodName, collectiongrpc.ReleaseRequest(i), "state")
	if err != nil {
		return external.ReleaseReceipt{}, collectiongrpc.MapCollectionCommandError(lognoop.New(), op, err)
	}
	now := c.clock.Now().UTC()
	e.snapshot.Status = external.Released
	e.snapshot.ProviderOutcome = external.ProviderNotStarted
	e.snapshot.PostingOutcome = external.NotPosted
	e.snapshot.ReservationReleasedAt = &now
	e.snapshot.AggregateRevision++
	for _, id := range e.installments {
		if c.collectionClaims[id] == e {
			delete(c.collectionClaims, id)
		}
	}
	if outcome == lostResponse {
		return external.ReleaseReceipt{}, lostResponseFailure()
	}
	return external.ReleaseReceipt{CollectionPaymentID: i.CollectionPaymentID, SnapshotRevision: i.SnapshotRevision, ReleasedAt: now}, nil
}

// SetCollectionSEPVerifyEvidence is a Development-only fixture control for the
// exact selected attempt; clock expiry alone never creates retry eligibility.
func (c *Client) SetCollectionSEPVerifyEvidence(id, intent, attempt string, evidence SEPVerifyEvidence) error {
	const op = "financialcorefake.SetCollectionSEPVerifyEvidence"
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.collectionsByID[id]
	if e == nil || e.startSettings.Provider != "sep" || e.snapshot.PaymentIntentID != intent || e.snapshot.PaymentAttemptID != attempt {
		return notFound(op)
	}
	if e.snapshot.IsAuthoritativelySettled() {
		return precondition(op, "collection posted")
	}
	if evidence.NeverDispatched && evidence.VerifyStartedAt != nil || evidence.VerifyStartedAt != nil && (evidence.VerifyStartedAt.After(c.clock.Now().UTC()) || evidence.VerifyStartedAt.Before(e.startedAt)) {
		return invalid(op, "invalid verify evidence")
	}
	if e.sepEvidence != nil && e.sepEvidence.PositiveRecorded && !evidence.PositiveRecorded {
		return precondition(op, "positive evidence is immutable")
	}
	if e.sepEvidence != nil && e.sepEvidence.VerifyStartedAt != nil && (evidence.VerifyStartedAt == nil || !evidence.VerifyStartedAt.Equal(*e.sepEvidence.VerifyStartedAt)) {
		return precondition(op, "started verify cannot be rewritten")
	}
	if e.sepAdmission != nil && e.sepAdmission.value.Status == model.SepRetryRecordedUnconsumed && e.sepEvidence != nil && e.sepEvidence.VerifyStartedAt == nil && evidence.VerifyStartedAt != nil {
		return precondition(op, "admitted predecessor cannot dispatch verify")
	}
	if evidence.VerifyStartedAt != nil {
		at := evidence.VerifyStartedAt.UTC()
		evidence.VerifyStartedAt = &at
	}
	e.sepEvidence = &evidence
	if evidence.VerifyStartedAt != nil || evidence.PositiveRecorded {
		e.snapshot.Status = external.ReconciliationRequired
		e.snapshot.ProviderOutcome = external.ProviderUnknown
		e.snapshot.PaymentLink = ""
		e.snapshot.AggregateRevision++
	}
	return nil
}
func (c *Client) AdmitCollectionSepRetry(ctx context.Context, i external.AdmitSepRetryInput) (external.SepRetryAdmission, error) {
	const op = "financialcorefake.AdmitCollectionSepRetry"
	if err := i.Validate(); err != nil {
		return external.SepRetryAdmission{}, collectionSepFailure(op, codes.InvalidArgument, "invalid_request")
	}
	digest, err := fingerprint(collectiongrpc.AdmissionRequest(i))
	if err != nil {
		return external.SepRetryAdmission{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := i.Consent.OperationID.String()
	if a := c.collectionAdmissions[key]; a != nil {
		if a.digest != digest {
			return external.SepRetryAdmission{}, collectionSepFailure(op, codes.AlreadyExists, "operation_conflict")
		}
		return copyCollectionAdmission(a.value), nil
	}
	e := c.collectionsByID[i.CollectionPaymentID]
	if e == nil || e.snapshot.SnapshotRevision != i.SnapshotRevision || e.snapshot.PaymentIntentID != i.PreviousPaymentIntentID || e.snapshot.PaymentAttemptID != i.PreviousPaymentAttemptID {
		return external.SepRetryAdmission{}, collectionSepFailure(op, codes.NotFound, "not_found")
	}
	if e.sepAdmission != nil || e.startSettings.Provider != "sep" || e.sepEvidence == nil || collectionPositive(e) {
		return external.SepRetryAdmission{}, collectionSepFailure(op, codes.FailedPrecondition, "not_eligible")
	}
	evidence := e.sepEvidence
	now := c.clock.Now().UTC()
	switch i.Consent.Mode {
	case model.SepRetryNeverDispatched:
		if !evidence.NeverDispatched || evidence.VerifyStartedAt != nil {
			return external.SepRetryAdmission{}, collectionSepFailure(op, codes.FailedPrecondition, "not_eligible")
		}
	case model.SepRetryUnresolvedAfterWindow:
		if evidence.VerifyStartedAt == nil || now.Before(evidence.VerifyStartedAt.Add(sepUnresolvedWindow)) {
			return external.SepRetryAdmission{}, collectionSepFailure(op, codes.FailedPrecondition, "not_eligible")
		}
		if !evidence.RiskPolicyEnabled {
			return external.SepRetryAdmission{}, collectionSepFailure(op, codes.FailedPrecondition, "risk_policy_disabled")
		}
	}
	outcome, err := fakerules.Select(ctx, c.rules, pb.CollectionPaymentService_AdmitCollectionSepRetry_FullMethodName, collectiongrpc.AdmissionRequest(i), "state")
	if err != nil {
		return external.SepRetryAdmission{}, collectiongrpc.MapCollectionCommandError(lognoop.New(), op, err)
	}
	a := &collectionSepAdmission{entry: e, digest: digest, value: external.SepRetryAdmission{CollectionPaymentID: i.CollectionPaymentID, SnapshotRevision: i.SnapshotRevision, PreviousPaymentIntentID: i.PreviousPaymentIntentID,
		SepRetryAdmission: model.SepRetryAdmission{ID: externalID(), PreviousPaymentAttemptID: i.PreviousPaymentAttemptID, AcceptedAt: now, Mode: i.Consent.Mode, Status: model.SepRetryRecordedUnconsumed}}}
	e.sepAdmission = a
	c.collectionAdmissions[key] = a
	e.snapshot.SepRetryLineage = &external.SepRetryLineage{AdmissionID: a.value.ID, PreviousPaymentIntentID: i.PreviousPaymentIntentID, PreviousPaymentAttemptID: i.PreviousPaymentAttemptID, Mode: i.Consent.Mode}
	e.snapshot.Status = external.ReconciliationRequired
	e.snapshot.PaymentLink = ""
	e.snapshot.AggregateRevision++
	if outcome == lostResponse {
		return external.SepRetryAdmission{}, lostResponseFailure()
	}
	return copyCollectionAdmission(a.value), nil
}
func collectionPositive(e *collection) bool {
	return e.snapshot.ReceiptFirstAccounting != nil || e.snapshot.ProviderOutcome == external.ProviderSucceeded || e.snapshot.ProviderPaidAt != nil || e.sepEvidence != nil && e.sepEvidence.PositiveRecorded
}
func (c *Client) StartCollectionSepReplacement(ctx context.Context, i external.StartSepReplacementInput) (external.ReplacementReceipt, error) {
	const op = "financialcorefake.StartCollectionSepReplacement"
	if err := i.Validate(); err != nil {
		return external.ReplacementReceipt{}, collectionSepFailure(op, codes.InvalidArgument, "invalid_request")
	}
	digest, err := fingerprint(collectiongrpc.ReplacementRequest(i))
	if err != nil {
		return external.ReplacementReceipt{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.collectionsByID[i.CollectionPaymentID]
	if e == nil || e.sepAdmission == nil {
		return external.ReplacementReceipt{}, collectionSepFailure(op, codes.NotFound, "not_found")
	}
	a := e.sepAdmission
	if a.value.ID != i.AdmissionID || a.value.SnapshotRevision != i.SnapshotRevision || a.value.PreviousPaymentIntentID != i.PreviousPaymentIntentID || a.value.PreviousPaymentAttemptID != i.PreviousPaymentAttemptID || a.value.Mode != i.Mode {
		return external.ReplacementReceipt{}, collectionSepFailure(op, codes.NotFound, "not_found")
	}
	if a.value.Status == model.SepRetryConsumed {
		if a.replacementDigest != digest {
			return external.ReplacementReceipt{}, collectionSepFailure(op, codes.AlreadyExists, "operation_conflict")
		}
		out := a.replacement
		out.ReusedIdempotentResult = true
		return out, nil
	}
	if collectionPositive(e) || i.ProviderCode != e.startSettings.Provider || i.URLs != e.startSettings.URLs || i.IdempotencyKey == e.startKey || c.collectionStartKeys[i.IdempotencyKey] != nil || c.collectionReplacementKeys[i.IdempotencyKey] {
		return external.ReplacementReceipt{}, collectionSepFailure(op, codes.FailedPrecondition, "not_eligible")
	}
	if i.Mode == model.SepRetryUnresolvedAfterWindow && !e.sepEvidence.RiskPolicyEnabled {
		return external.ReplacementReceipt{}, collectionSepFailure(op, codes.FailedPrecondition, "risk_policy_disabled")
	}
	outcome, err := fakerules.Select(ctx, c.rules, pb.CollectionPaymentService_StartCollectionSepReplacement_FullMethodName, collectiongrpc.ReplacementRequest(i), "state")
	if err != nil {
		return external.ReplacementReceipt{}, collectiongrpc.MapCollectionCommandError(lognoop.New(), op, err)
	}
	out := external.ReplacementReceipt{CollectionPaymentID: i.CollectionPaymentID, PaymentIntentID: externalID(), PaymentAttemptID: externalID(), PaymentSessionID: externalID()}
	a.value.Status = model.SepRetryConsumed
	a.value.ReplacementPaymentIntentID = &out.PaymentIntentID
	a.value.ReplacementPaymentAttemptID = &out.PaymentAttemptID
	a.replacement = out
	a.replacementDigest = digest
	c.collectionReplacementKeys[i.IdempotencyKey] = true
	if e.sepHistory == nil {
		e.sepHistory = make(map[string]string)
	}
	e.sepHistory[i.PreviousPaymentIntentID] = i.PreviousPaymentAttemptID
	e.snapshot.PaymentIntentID = out.PaymentIntentID
	e.snapshot.PaymentAttemptID = out.PaymentAttemptID
	e.snapshot.PaymentSessionID = out.PaymentSessionID
	e.snapshot.SepRetryLineage.ReplacementPaymentIntentID = &out.PaymentIntentID
	e.snapshot.SepRetryLineage.ReplacementPaymentAttemptID = &out.PaymentAttemptID
	e.snapshot.SepRetryLineage.ReplacementPaymentSessionID = &out.PaymentSessionID
	e.snapshot.PaymentLink = ""
	e.snapshot.Status = external.ReconciliationRequired
	e.snapshot.ProviderOutcome = external.ProviderUnknown
	if c.clock.Now().UTC().Before(e.expiresAt) {
		e.snapshot.Status = external.RequiresCustomerAction
		e.snapshot.ProviderOutcome = external.ProviderPending
		e.snapshot.PaymentLink = c.paymentURL(out.PaymentSessionID)
	}
	e.snapshot.AggregateRevision++
	e.outcome = ""
	e.sepEvidence = nil
	if outcome == lostResponse {
		return external.ReplacementReceipt{}, lostResponseFailure()
	}
	return out, nil
}

// RecordCollectionSEPAccounting applies a committed primary receipt once to
// the actual historical or selected attempt, without rewriting its handles.
func (c *Client) RecordCollectionSEPAccounting(id, intent, attempt string) error {
	const op = "financialcorefake.RecordCollectionSEPAccounting"
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.collectionsByID[id]
	if e == nil || e.startSettings.Provider != "sep" {
		return notFound(op)
	}
	if previous := e.snapshot.ReceiptFirstAccounting; previous != nil {
		if previous.AppliedPaymentIntentID == intent && previous.AppliedPaymentAttemptID == attempt {
			return nil
		}
		return precondition(op, "a primary receipt is already recorded")
	}
	if !(e.snapshot.PaymentIntentID == intent && e.snapshot.PaymentAttemptID == attempt || e.sepHistory[intent] == attempt && attempt != "") {
		return notFound(op)
	}
	if e.snapshot.Status == external.Released || e.snapshot.Status == external.Succeeded || e.snapshot.Status == external.Failed {
		return precondition(op, "collection not open for posting")
	}
	e.snapshot.ReceiptFirstAccounting = &external.ReceiptFirstAccounting{ReceiptID: externalID(), AppliedPaymentIntentID: intent, AppliedPaymentAttemptID: attempt, AccountedAt: c.clock.Now().UTC(), HistoricalIntentStatus: external.HistoricalIntentSucceeded, HistoricalAttemptStatus: external.HistoricalAttemptSucceeded}
	c.setCollectionOutcome(e, external.Succeeded)
	e.snapshot.ReceiptFirstAccounting.AccountedAt = *e.snapshot.PostedAt
	if e.snapshot.SepRetryLineage != nil && e.snapshot.SepRetryLineage.PreviousPaymentIntentID == intent {
		e.snapshot.SepRetryLineage.PredecessorCollected = true
	}
	return nil
}

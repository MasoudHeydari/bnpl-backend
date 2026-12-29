package grpc

import (
	"context"
	"fmt"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/status"

	pb "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	checkoutgrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/checkoutpayment/grpc"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	checkout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	external "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func ReleaseRequest(i external.ReleaseInput) *pb.ReleaseUnstartedCollectionPaymentRequest {
	return &pb.ReleaseUnstartedCollectionPaymentRequest{CollectionPaymentId: i.CollectionPaymentID, ExpectedSnapshotRevision: i.SnapshotRevision}
}
func wireCollectionMode(m model.SepRetryMode) pb.CollectionSepRetryMode {
	switch m {
	case model.SepRetryNeverDispatched:
		return pb.CollectionSepRetryMode_COLLECTION_SEP_RETRY_MODE_NEVER_DISPATCHED
	case model.SepRetryUnresolvedAfterWindow:
		return pb.CollectionSepRetryMode_COLLECTION_SEP_RETRY_MODE_UNRESOLVED_AFTER_WINDOW
	default:
		return pb.CollectionSepRetryMode_COLLECTION_SEP_RETRY_MODE_UNSPECIFIED
	}
}
func AdmissionRequest(i external.AdmitSepRetryInput) *pb.AdmitCollectionSepRetryRequest {
	return &pb.AdmitCollectionSepRetryRequest{
		CollectionPaymentId: i.CollectionPaymentID, ExpectedSnapshotRevision: i.SnapshotRevision,
		PreviousPaymentIntentId: i.PreviousPaymentIntentID, PreviousPaymentAttemptId: i.PreviousPaymentAttemptID,
		OperationId: i.Consent.OperationID.String(), ConsentEvidenceSha256: i.Consent.EvidenceSHA256,
		CustomerConfirmedRetry: i.Consent.Confirmed, RetryMode: wireCollectionMode(i.Consent.Mode), DisclosureVersion: i.Consent.DisclosureVersion,
	}
}
func ReplacementRequest(i external.StartSepReplacementInput) *pb.StartCollectionSepReplacementRequest {
	return &pb.StartCollectionSepReplacementRequest{
		Start:       StartRequest(i.CollectionPaymentID, i.IdempotencyKey, i.ProviderCode, i.URLs, i.SnapshotRevision),
		AdmissionId: i.AdmissionID, PreviousPaymentIntentId: i.PreviousPaymentIntentID, RetryMode: wireCollectionMode(i.Mode),
	}
}

func MapCollectionCommandError(logger log.Logger, op string, err error) error {
	mapped := checkoutgrpc.MapFinancialCoreDependencyError(logger, op, err)
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return mapped
	}
	var reason string
	for _, d := range st.Details() {
		info, ok := d.(*errdetails.ErrorInfo)
		if !ok || info.GetDomain() != "financial" {
			continue
		}
		switch info.GetReason() {
		case "financial.collection_sep_retry.invalid_request", "financial.collection_sep_retry.not_enabled", "financial.collection_sep_retry.risk_policy_disabled", "financial.collection_sep_retry.not_eligible", "financial.collection_sep_retry.not_found", "financial.collection_sep_retry.operation_conflict", "financial.collection_sep_retry.outcome_unavailable":
			if reason != "" && reason != info.GetReason() {
				return mapped
			}
			reason = info.GetReason()
		}
	}
	if reason == "" {
		return mapped
	}
	return &external.SepRetryFailure{Reason: reason, Cause: mapped}
}
func ambiguous(err error) error { return checkout.NewFailure(checkout.FailureClassAmbiguous, err) }

func (c *Client) ReleaseUnstarted(ctx context.Context, i external.ReleaseInput) (external.ReleaseReceipt, error) {
	const op = "collectionpayment/grpc.ReleaseUnstarted"
	if err := i.Validate(); err != nil {
		return external.ReleaseReceipt{}, cerr.InvalidArgument(err)
	}
	ctx, cancel, err := c.rpc(ctx)
	if err != nil {
		return external.ReleaseReceipt{}, err
	}
	defer cancel()
	r, err := c.api.ReleaseUnstartedCollectionPayment(ctx, ReleaseRequest(i))
	if err != nil {
		return external.ReleaseReceipt{}, MapCollectionCommandError(c.logger, op, err)
	}
	if r.GetReleasedAt() == nil || r.GetReleasedAt().CheckValid() != nil {
		return external.ReleaseReceipt{}, ambiguous(fmt.Errorf("%s: invalid release timestamp", op))
	}
	out := external.ReleaseReceipt{CollectionPaymentID: r.GetCollectionPaymentId(), SnapshotRevision: r.GetSnapshotRevision(), ReleasedAt: r.GetReleasedAt().AsTime().UTC()}
	if err := out.Validate(i); err != nil {
		return external.ReleaseReceipt{}, ambiguous(err)
	}
	return out, nil
}
func (c *Client) AdmitCollectionSepRetry(ctx context.Context, i external.AdmitSepRetryInput) (external.SepRetryAdmission, error) {
	const op = "collectionpayment/grpc.AdmitCollectionSepRetry"
	if err := i.Validate(); err != nil {
		return external.SepRetryAdmission{}, cerr.InvalidArgument(err)
	}
	ctx, cancel, err := c.rpc(ctx)
	if err != nil {
		return external.SepRetryAdmission{}, err
	}
	defer cancel()
	r, err := c.api.AdmitCollectionSepRetry(ctx, AdmissionRequest(i))
	if err != nil {
		return external.SepRetryAdmission{}, MapCollectionCommandError(c.logger, op, err)
	}
	if r.GetAcceptedAt() == nil || r.GetAcceptedAt().CheckValid() != nil {
		return external.SepRetryAdmission{}, ambiguous(fmt.Errorf("%s: invalid admission timestamp", op))
	}
	var lifecycle model.SepRetryAdmissionStatus
	switch r.GetStatus() {
	case pb.CollectionSepRetryAdmissionStatus_COLLECTION_SEP_RETRY_ADMISSION_STATUS_RECORDED_UNCONSUMED:
		lifecycle = model.SepRetryRecordedUnconsumed
	case pb.CollectionSepRetryAdmissionStatus_COLLECTION_SEP_RETRY_ADMISSION_STATUS_CONSUMED:
		lifecycle = model.SepRetryConsumed
	}
	out := external.SepRetryAdmission{CollectionPaymentID: r.GetCollectionPaymentId(), SnapshotRevision: r.GetSnapshotRevision(), PreviousPaymentIntentID: r.GetPreviousPaymentIntentId(),
		SepRetryAdmission: model.SepRetryAdmission{ID: r.GetAdmissionId(), PreviousPaymentAttemptID: r.GetPreviousPaymentAttemptId(), AcceptedAt: r.GetAcceptedAt().AsTime().UTC(), Mode: parseCollectionSepMode(r.GetRetryMode()), Status: lifecycle, ReplacementPaymentIntentID: r.ReplacementPaymentIntentId, ReplacementPaymentAttemptID: r.ReplacementPaymentAttemptId}}
	if err := out.ValidateScope(i.CollectionPaymentID, i.SnapshotRevision, i.PreviousPaymentIntentID, i.PreviousPaymentAttemptID, i.Consent.Mode); err != nil {
		return external.SepRetryAdmission{}, ambiguous(err)
	}
	return out, nil
}
func (c *Client) StartCollectionSepReplacement(ctx context.Context, i external.StartSepReplacementInput) (external.ReplacementReceipt, error) {
	const op = "collectionpayment/grpc.StartCollectionSepReplacement"
	if err := i.Validate(); err != nil {
		return external.ReplacementReceipt{}, cerr.InvalidArgument(err)
	}
	ctx, cancel, err := c.rpc(ctx)
	if err != nil {
		return external.ReplacementReceipt{}, err
	}
	defer cancel()
	r, err := c.api.StartCollectionSepReplacement(ctx, ReplacementRequest(i))
	if err != nil {
		return external.ReplacementReceipt{}, MapCollectionCommandError(c.logger, op, err)
	}
	out := external.ReplacementReceipt{CollectionPaymentID: r.GetCollectionPaymentId(), PaymentIntentID: r.GetPaymentIntentId(), PaymentAttemptID: r.GetPaymentAttemptId(), PaymentSessionID: r.GetPaymentSessionId(), ReusedIdempotentResult: r.GetReusedIdempotentResult()}
	if err := out.Validate(i); err != nil {
		return external.ReplacementReceipt{}, ambiguous(err)
	}
	return out, nil
}

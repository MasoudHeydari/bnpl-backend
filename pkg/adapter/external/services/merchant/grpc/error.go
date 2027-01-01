package grpc

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
)

const referenceErrorDomain = "parstis.merchant.reference.v1"

type referenceErrorKey struct {
	code   codes.Code
	reason string
}

var referenceErrors = map[referenceErrorKey]error{
	{codes.InvalidArgument, "INVALID_REQUEST"}:                 merchant.ErrInvalidRequest,
	{codes.InvalidArgument, "INVALID_PAGE_TOKEN"}:              merchant.ErrInvalidPageToken,
	{codes.Unauthenticated, "AUTHENTICATION_REQUIRED"}:         merchant.ErrWorkloadUnauthorized,
	{codes.PermissionDenied, "ACCESS_DENIED"}:                  merchant.ErrWorkloadUnauthorized,
	{codes.NotFound, "MERCHANT_NOT_FOUND"}:                     merchant.ErrReferenceNotFound,
	{codes.NotFound, "OUTLET_NOT_FOUND"}:                       merchant.ErrReferenceNotFound,
	{codes.NotFound, "SALES_CHANNEL_NOT_FOUND"}:                merchant.ErrSalesChannelNotFound,
	{codes.FailedPrecondition, "CONTRACTING_SUBJECT_MISMATCH"}: merchant.ErrContractingSubjectMismatch,
	{codes.FailedPrecondition, "LEGAL_DATA_NOT_VERIFIED"}:      merchant.ErrLegalDataNotVerified,
	{codes.Unavailable, "DEPENDENCY_UNAVAILABLE"}:              merchant.ErrDependencyUnavailable,
	{codes.Internal, "INTERNAL_ERROR"}:                         merchant.ErrProtocolFailure,
}

func declaredError(s *status.Status) (error, bool) {
	var info *errdetails.ErrorInfo
	for _, detail := range s.Details() {
		candidate, ok := detail.(*errdetails.ErrorInfo)
		if !ok {
			continue
		}

		if info != nil || candidate.GetDomain() != referenceErrorDomain {
			return merchant.ErrProtocolFailure, true
		}

		info = candidate
	}

	if info == nil {
		return nil, false
	}

	cause, ok := referenceErrors[referenceErrorKey{s.Code(), info.GetReason()}]
	if !ok {
		return merchant.ErrProtocolFailure, true
	}

	return cause, true
}

// isContractError excludes recognized deterministic outcomes from the breaker.
func isContractError(err error) bool {
	s, ok := status.FromError(err)
	if err == nil || !ok {
		return false
	}

	cause, ok := declaredError(s)
	return ok && !errors.Is(cause, merchant.ErrDependencyUnavailable) && !errors.Is(cause, merchant.ErrProtocolFailure)
}

func mapError(op string, err error) error {
	if err == nil {
		return nil
	}

	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%s: %w", op, context.Canceled)
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s: %w", op, context.DeadlineExceeded)
	}

	// Successful responses are validated inside the breaker. Preserve the
	// protocol category without passing through any detailed error text.
	if errors.Is(err, merchant.ErrProtocolFailure) {
		return fmt.Errorf("%s: %w", op, merchant.ErrProtocolFailure)
	}

	s, ok := status.FromError(err)
	if !ok {
		// Network/TLS/circuit failures can include peer configuration. Never
		// retain the raw message or metadata in the consumer-facing error.
		return fmt.Errorf("%s: %w", op, merchant.ErrDependencyUnavailable)
	}

	if cause, found := declaredError(s); found {
		return fmt.Errorf("%s: %w", op, cause)
	}

	switch s.Code() {
	case codes.Canceled:
		return fmt.Errorf("%s: %w", op, context.Canceled)

	case codes.DeadlineExceeded:
		return fmt.Errorf("%s: %w", op, context.DeadlineExceeded)

	case codes.Unavailable:
		return fmt.Errorf("%s: %w", op, merchant.ErrDependencyUnavailable)

	case codes.Unauthenticated, codes.PermissionDenied:
		return fmt.Errorf("%s: %w", op, merchant.ErrWorkloadUnauthorized)

	default:
		// Includes UNIMPLEMENTED: make no fallback call.
		return fmt.Errorf("%s: %s: %w", op, s.Code(), merchant.ErrProtocolFailure)
	}
}

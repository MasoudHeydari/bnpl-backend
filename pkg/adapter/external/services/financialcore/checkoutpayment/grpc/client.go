package grpc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	grpcclient "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	businesssettlementv1 "github.com/parstis/bnpl-backend/gen/proto/financial/businesssettlement/v1"
	collectionobligationv1 "github.com/parstis/bnpl-backend/gen/proto/financial/collectionobligation/v1"
	financialcommonv1 "github.com/parstis/bnpl-backend/gen/proto/financial/common/v1"
	merchantentitlementv1 "github.com/parstis/bnpl-backend/gen/proto/financial/merchantentitlement/v1"
	paymentv1 "github.com/parstis/bnpl-backend/gen/proto/financial/payment/v1"
	payoutdestinationv1 "github.com/parstis/bnpl-backend/gen/proto/financial/payoutdestination/v1"
	adaptergrpc "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/grpcclient"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/circuitbreaker"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
)

const (
	// correlationMetadataKey is required by Financial Core on outbound RPCs.
	// gRPC metadata keys are lowercase wire names (not HTTP header case).
	correlationMetadataKey = "x-correlation-id"
)

// resolveProviderCode prefers an explicit CreateCheckoutPayment provider_code
// and falls back to the configured development/local default when blank.
func resolveProviderCode(explicit string, defaultCode string) string {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		return trimmed
	}

	return strings.TrimSpace(defaultCode)
}

var _ extcheckoutpayment.Client = (*Client)(nil)

// Client calls Financial Core CheckoutPaymentService over gRPC.
type Client struct {
	client                     paymentv1.CheckoutPaymentServiceClient
	collectionObligationClient collectionobligationv1.CollectionObligationServiceClient
	merchantEntitlementClient  merchantentitlementv1.MerchantEntitlementServiceClient
	payoutReadinessClient      payoutdestinationv1.MerchantSettlementReadinessServiceClient
	businessSettlementClient   businesssettlementv1.BusinessSettlementServiceClient
	positionLookupClient       businesssettlementv1.SettlementPositionLookupServiceClient
	payoutStatusClient         businesssettlementv1.SettlementPayoutStatusServiceClient
	timeout                    time.Duration
	breaker                    circuitbreaker.CircuitBreaker
	logger                     log.Logger
	// defaultProviderCode fills CreateCheckoutPayment provider_code when the
	// use-case input leaves it empty (development/local FC: sandbox_payment).
	defaultProviderCode string
}

// New constructs a gRPC checkout payment client using the supplied connection.
//
// defaultProviderCode is applied only when CreateCheckoutPaymentInput.ProviderCode
// is blank. Pass empty to leave provider selection to Financial Core.
func New(
	conn *grpcclient.ClientConn,
	timeout time.Duration,
	breaker circuitbreaker.CircuitBreaker,
	logger log.Logger,
	defaultProviderCode string,
) (*Client, error) {
	const op = "grpc.New"

	if conn == nil {
		return nil, fmt.Errorf("%s: financial core grpc connection is required", op)
	}

	if breaker == nil {
		return nil, fmt.Errorf("%s: circuit breaker is required", op)
	}

	if logger == nil {
		return nil, fmt.Errorf("%s: logger is required", op)
	}

	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	return &Client{
		client:                     paymentv1.NewCheckoutPaymentServiceClient(conn),
		collectionObligationClient: collectionobligationv1.NewCollectionObligationServiceClient(conn),
		merchantEntitlementClient:  merchantentitlementv1.NewMerchantEntitlementServiceClient(conn),
		payoutReadinessClient:      payoutdestinationv1.NewMerchantSettlementReadinessServiceClient(conn),
		businessSettlementClient:   businesssettlementv1.NewBusinessSettlementServiceClient(conn),
		positionLookupClient:       businesssettlementv1.NewSettlementPositionLookupServiceClient(conn),
		payoutStatusClient:         businesssettlementv1.NewSettlementPayoutStatusServiceClient(conn),
		timeout:                    timeout,
		breaker:                    breaker,
		logger:                     logger,
		defaultProviderCode:        strings.TrimSpace(defaultProviderCode),
	}, nil
}

// CreateCheckoutPayment creates a checkout payment through Financial Core.
//
// BNPL payments use payer=customer (customer_id) and payee copied from
// PrepareCollectionObligation payment_recipient_*. No customer
// financial_delegation Bearer token is attached. Service identity remains a
// separate transport concern (insecure local dial in development; secure
// transport must be configured for non-local deployments).
func (c *Client) CreateCheckoutPayment(
	ctx context.Context,
	input extcheckoutpayment.CreateCheckoutPaymentInput,
) (extcheckoutpayment.CreateCheckoutPaymentResult, error) {
	const op = "grpc.Client.CreateCheckoutPayment"

	normalized, err := normalizeCreateCheckoutPaymentInput(input)
	if err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, fmt.Errorf("%s: %w", op, err)
	}

	callCtx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()

	callCtx, err = withOutboundCorrelationMetadata(callCtx)
	if err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, fmt.Errorf("%s: %w", op, err)
	}

	request := CheckoutPaymentRequest(normalized, c.defaultProviderCode)

	var response *paymentv1.CreateCheckoutPaymentResponse
	err = c.breaker.Execute(
		callCtx,
		"external.financial_core.checkout_payment.create",
		func(ctx context.Context) error {
			var callErr error
			response, callErr = c.client.CreateCheckoutPayment(ctx, request)
			return callErr
		},
	)
	if err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, MapFinancialCoreDependencyError(
			c.logger,
			op,
			fmt.Errorf("%s: financial core create checkout payment: %w", op, err),
		)
	}

	return mapCreateCheckoutPaymentResponse(response)
}

// GetPaymentStatus returns the current checkout payment status from Financial Core.
func (c *Client) GetPaymentStatus(
	ctx context.Context,
	input extcheckoutpayment.GetPaymentStatusInput,
) (extcheckoutpayment.GetPaymentStatusResult, error) {
	const op = "grpc.Client.GetPaymentStatus"

	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	callCtx, err := withOutboundCorrelationMetadata(callCtx)
	if err != nil {
		return extcheckoutpayment.GetPaymentStatusResult{}, fmt.Errorf("%s: %w", op, err)
	}

	request := PaymentStatusRequest(input)

	var response *paymentv1.GetPaymentStatusResponse
	err = c.breaker.Execute(callCtx, "external.financial_core.checkout_payment.status", func(ctx context.Context) error {
		var callErr error
		response, callErr = c.client.GetPaymentStatus(ctx, request)
		return callErr
	})
	if err != nil {
		return extcheckoutpayment.GetPaymentStatusResult{}, MapFinancialCoreDependencyError(
			c.logger,
			op,
			fmt.Errorf("%s: financial core get payment status: %w", op, err),
		)
	}

	if response == nil {
		return extcheckoutpayment.GetPaymentStatusResult{}, fmt.Errorf("%s: nil response", op)
	}

	status, err := mapCheckoutPaymentStatus(response.GetStatus())
	if err != nil {
		return extcheckoutpayment.GetPaymentStatusResult{}, err
	}

	result := extcheckoutpayment.GetPaymentStatusResult{PaymentIntentID: response.GetPaymentIntentId(), Status: status}
	if amount := response.GetPaymentAmount(); amount != nil {
		result.AmountMinor = amount.GetAmountMinor()
		result.Currency = amount.GetCurrency()
	}

	if v := response.GetCreatedAt(); v != nil {
		result.CreatedAt = v.AsTime().UTC()
	}

	if v := response.GetExpiresAt(); v != nil {
		result.ExpiresAt = v.AsTime().UTC()
	}

	if v := response.GetCompletedAt(); v != nil {
		result.CompletedAt = v.AsTime().UTC()
	}

	if err := mapV10PaymentStatusEvidence(response, &result); err != nil {
		return extcheckoutpayment.GetPaymentStatusResult{}, err
	}

	if input.PaymentAttemptID != nil && result.PaymentAttemptID != nil &&
		*input.PaymentAttemptID != *result.PaymentAttemptID {
		return extcheckoutpayment.GetPaymentStatusResult{}, fmt.Errorf("%s: Financial Core returned a different payment attempt", op)
	}

	return result, nil
}

// PrepareCollectionObligation prepares the generic pre-recognition collection instrument.
func (c *Client) PrepareCollectionObligation(
	ctx context.Context,
	input extcheckoutpayment.PrepareCollectionObligationInput,
) (extcheckoutpayment.PrepareCollectionObligationResult, error) {
	const op = "grpc.Client.PrepareCollectionObligation"

	callCtx, cancel := context.WithTimeout(ctx, time.Second*100)
	defer cancel()

	callCtx, err := withOutboundCorrelationMetadata(callCtx)
	if err != nil {
		return extcheckoutpayment.PrepareCollectionObligationResult{}, fmt.Errorf("%s: %w", op, err)
	}

	req, err := CollectionObligationRequest(input)
	if err != nil {
		return extcheckoutpayment.PrepareCollectionObligationResult{}, err
	}

	var response *collectionobligationv1.PrepareCollectionObligationResponse
	err = c.breaker.Execute(callCtx, "external.financial_core.collection_obligation.prepare", func(ctx context.Context) error {
		var callErr error
		response, callErr = c.collectionObligationClient.PrepareCollectionObligation(ctx, req)
		return callErr
	})
	if err != nil {
		return extcheckoutpayment.PrepareCollectionObligationResult{}, MapFinancialCoreDependencyError(
			c.logger,
			op,
			fmt.Errorf("%s: %w", op, err),
		)
	}

	if response == nil || strings.TrimSpace(response.GetCollectionObligationId()) == "" {
		return extcheckoutpayment.PrepareCollectionObligationResult{}, fmt.Errorf("%s: invalid response", op)
	}

	recipientType := strings.TrimSpace(response.GetPaymentRecipientType())
	if recipientType == "" {
		// Older Financial Core builds may omit payment_recipient_*. Do not invent
		// platform (or any other type); CreateCheckoutPayment requires an explicit
		// recipient from Prepare.
		return extcheckoutpayment.PrepareCollectionObligationResult{}, fmt.Errorf(
			"%s: payment_recipient_type is required",
			op,
		)
	}

	recipientID := ""
	if response.PaymentRecipientId != nil {
		recipientID = strings.TrimSpace(*response.PaymentRecipientId)
	}

	outstanding := response.GetOutstandingAmount()
	return extcheckoutpayment.PrepareCollectionObligationResult{
		CollectionObligationID: response.GetCollectionObligationId(),
		OutstandingAmountMinor: outstanding.GetAmountMinor(),
		Currency:               outstanding.GetCurrency(),
		ReusedIdempotentResult: response.GetReusedIdempotentResult(),
		PaymentRecipientType:   recipientType,
		PaymentRecipientID:     recipientID,
	}, nil
}

// RecordMerchantEntitlement synchronously records Financial Core economic recognition for contract activation.
func (c *Client) RecordMerchantEntitlement(
	ctx context.Context,
	input extcheckoutpayment.RecordMerchantEntitlementInput,
) (extcheckoutpayment.RecordMerchantEntitlementResult, error) {
	const op = "grpc.Client.RecordMerchantEntitlement"

	if input.SettlementDestination != nil && !input.SettlementDestination.IsValid() {
		return extcheckoutpayment.RecordMerchantEntitlementResult{}, cerr.InvalidArgument(fmt.Errorf("%s: incomplete settlement destination", op))
	}

	callCtx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()

	callCtx, err := withOutboundCorrelationMetadata(callCtx)
	if err != nil {
		return extcheckoutpayment.RecordMerchantEntitlementResult{}, fmt.Errorf("%s: %w", op, err)
	}

	req := MerchantEntitlementRequest(input)

	var response *merchantentitlementv1.RecordMerchantEntitlementResponse
	err = c.breaker.Execute(callCtx, "external.financial_core.merchant_entitlement.record", func(ctx context.Context) error {
		var callErr error
		response, callErr = c.merchantEntitlementClient.RecordMerchantEntitlement(ctx, req)
		return callErr
	})
	if err != nil {
		return extcheckoutpayment.RecordMerchantEntitlementResult{}, MapFinancialCoreDependencyError(
			c.logger,
			op,
			fmt.Errorf("%s: %w", op, err),
		)
	}

	if response == nil {
		return extcheckoutpayment.RecordMerchantEntitlementResult{}, fmt.Errorf("%s: invalid response", op)
	}

	entitlementID, err := model.ParseExternalMerchantEntitlementID(response.GetMerchantEntitlementId())
	if err != nil {
		return extcheckoutpayment.RecordMerchantEntitlementResult{}, extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassAmbiguous,
			fmt.Errorf("%s: invalid merchant entitlement UUID", op),
		)
	}

	var recognizedAt time.Time
	if timestamp := response.GetRecognizedAt(); timestamp != nil {
		if err = timestamp.CheckValid(); err != nil {
			return extcheckoutpayment.RecordMerchantEntitlementResult{
					MerchantEntitlementID:  entitlementID,
					ReusedIdempotentResult: response.GetReusedIdempotentResult(),
				}, extcheckoutpayment.NewFailure(
					extcheckoutpayment.FailureClassAmbiguous,
					fmt.Errorf("%s: invalid recognition timestamp: %w", op, err),
				)
		}

		recognizedAt = timestamp.AsTime()
	}

	result := extcheckoutpayment.RecordMerchantEntitlementResult{
		MerchantEntitlementID:  entitlementID,
		RecognizedAt:           recognizedAt,
		ReusedIdempotentResult: response.GetReusedIdempotentResult(),
	}
	return result, nil
}

// MapFinancialCoreDependencyError converts transport failures into core error
// classes. gRPC status codes stay in this adapter.
//
// Classification and retry policy are driven by status codes only. For diagnosis,
// the original gRPC status message and any google.rpc.ErrorInfo / BadRequest
// details are preserved in the mapped error text. Do not parse the message as an
// enum for control flow. Raw request payloads and secrets are never attached.
//
// Unavailable / circuit-open / plain transport failures map to
// cerr.ExternalServiceUnavailable (HTTP 502). A deadline or cancellation does
// not prove Financial Core failed to commit; those stay retryable with the
// original idempotency identity and are not remapped to Bad Gateway.
func MapFinancialCoreDependencyError(logger log.Logger, op string, err error) error {
	if err == nil {
		return nil
	}

	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%s: financial core call canceled: %w", op, context.Canceled)
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassAmbiguous,
			fmt.Errorf("%s: financial core deadline exceeded: %w", op, context.DeadlineExceeded),
		)
	}

	if errors.Is(err, circuitbreaker.ErrOpen) {
		return externalFinancialCoreUnavailable(
			logger,
			op,
			extcheckoutpayment.NewFailure(
				extcheckoutpayment.FailureClassTransient,
				fmt.Errorf("%s: financial core circuit open", op),
			),
		)
	}

	code := status.Code(err)
	diag := financialCoreStatusDiagnostics(err)

	switch code {
	case codes.Unavailable:
		return externalFinancialCoreUnavailable(
			logger,
			op,
			extcheckoutpayment.NewFailure(
				extcheckoutpayment.FailureClassTransient,
				fmt.Errorf("%s", financialCoreMappedMessage(op, "financial core unavailable", code, diag)),
			),
		)

	case codes.ResourceExhausted:
		// No dedicated FC retry contract. Keep conservative transient handling
		// without treating the code as proof of financial failure or success.
		return cerr.ServiceUnavailable(extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassTransient,
			fmt.Errorf("%s", financialCoreMappedMessage(op, "financial core resource exhausted", code, diag)),
		))

	case codes.DeadlineExceeded:
		return extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassAmbiguous,
			fmt.Errorf("%s: %w", financialCoreMappedMessage(op, "financial core deadline exceeded", code, diag), context.DeadlineExceeded),
		)

	case codes.Canceled:
		// gRPC Canceled is not payment status CANCELLED and is not proof the
		// RPC never executed. Keep it ambiguous so callers look up / replay
		// with the same identity. Distinct from local context.Canceled above.
		return extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassAmbiguous,
			fmt.Errorf("%s", financialCoreMappedMessage(op, "financial core call canceled", code, diag)),
		)

	case codes.Aborted:
		return cerr.Conflict(extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassRetryableConcurrency,
			fmt.Errorf("%s", financialCoreMappedMessage(op, "financial core concurrency conflict", code, diag)),
		))

	case codes.InvalidArgument, codes.OutOfRange:
		return cerr.InvalidArgument(extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassPermanentInvalidInput,
			fmt.Errorf("%s", financialCoreMappedMessage(op, "financial core rejected immutable input", code, diag)),
		))

	case codes.FailedPrecondition:
		return cerr.Conflict(extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassPermanentFailedPrecondition,
			fmt.Errorf("%s", financialCoreMappedMessage(op, "financial core precondition failed", code, diag)),
		))

	case codes.Unauthenticated:
		return cerr.Unauthorized(extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassPermanentAuth,
			fmt.Errorf("%s", financialCoreMappedMessage(op, "financial core authentication failed", code, diag)),
		))

	case codes.PermissionDenied:
		return cerr.Forbidden(extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassPermanentAuth,
			fmt.Errorf("%s", financialCoreMappedMessage(op, "financial core authorization failed", code, diag)),
		))

	case codes.AlreadyExists:
		return cerr.Conflict(extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassPermanentConflict,
			fmt.Errorf("%s", financialCoreMappedMessage(op, "financial core reported a conflicting identity", code, diag)),
		))

	case codes.NotFound:
		// Absence at lookup time after a write timeout does not prove the
		// prior operation never committed.
		return cerr.ResourceNotFound(extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassNotFound,
			fmt.Errorf("%s", financialCoreMappedMessage(op, "financial core resource not found", code, diag)),
		))

	case codes.Internal, codes.Unknown:
		if code == codes.Unknown {
			if _, ok := status.FromError(err); !ok {
				return externalFinancialCoreUnavailable(
					logger,
					op,
					extcheckoutpayment.NewFailure(
						extcheckoutpayment.FailureClassTransient,
						fmt.Errorf("%s: financial core transport unavailable: %w", op, err),
					),
				)
			}
		}

		// FC contract: Unknown/Internal require status lookup / limited replay,
		// not blind success or blind compensation.
		return cerr.InternalError(extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassAmbiguous,
			fmt.Errorf("%s", financialCoreMappedMessage(op, "financial core call failed with ambiguous outcome", code, diag)),
		))

	case codes.OK:
		return err

	default:
		return cerr.InternalError(extcheckoutpayment.NewFailure(
			extcheckoutpayment.FailureClassUnknown,
			fmt.Errorf("%s", financialCoreMappedMessage(op, "financial core call failed", code, diag)),
		))
	}
}

func externalFinancialCoreUnavailable(logger log.Logger, op string, cause error) error {
	adaptergrpc.LogUnavailable(logger, "financial_core", op, cause)
	return cerr.ExternalServiceUnavailable(cause)
}

func financialCoreMappedMessage(op, summary string, code codes.Code, diagnostics string) string {
	msg := fmt.Sprintf("%s: %s (grpc_code=%s)", op, summary, code)
	if diagnostics == "" {
		return msg
	}

	return msg + " " + diagnostics
}

// financialCoreStatusDiagnostics extracts the original gRPC status message plus
// any safe google.rpc ErrorInfo / BadRequest fields. Missing or unknown detail
// types are ignored so older FC builds still expose code + message.
func financialCoreStatusDiagnostics(err error) string {
	st, ok := status.FromError(err)
	if !ok {
		return ""
	}

	parts := make([]string, 0, 6)
	if message := sanitizeFinancialCoreStatusMessage(st.Message()); message != "" {
		parts = append(parts, "grpc_message="+message)
	}

	for _, detail := range st.Details() {
		switch d := detail.(type) {
		case *errdetails.ErrorInfo:
			if domain := strings.TrimSpace(d.GetDomain()); domain != "" {
				parts = append(parts, "domain="+domain)
			}

			if reason := strings.TrimSpace(d.GetReason()); reason != "" {
				parts = append(parts, "reason="+reason)
			}

		case *errdetails.BadRequest:
			for _, violation := range d.GetFieldViolations() {
				field := strings.TrimSpace(violation.GetField())
				description := strings.TrimSpace(violation.GetDescription())

				switch {
				case field != "" && description != "":
					parts = append(parts, "field="+field, "description="+description)

				case field != "":
					parts = append(parts, "field="+field)

				case description != "":
					parts = append(parts, "description="+description)
				}
			}
		}
	}

	return strings.Join(parts, " ")
}

func sanitizeFinancialCoreStatusMessage(message string) string {
	message = strings.Join(strings.Fields(message), " ")
	const maxLen = 256
	if len(message) <= maxLen {
		return message
	}

	return message[:maxLen]
}

// withOutboundCorrelationMetadata attaches x-correlation-id as gRPC metadata.
// Financial Core rejects calls that omit it. Callers must place the inbound
// correlation id on ctx (for example via HTTP middleware); this client never
// mints one.
func withOutboundCorrelationMetadata(ctx context.Context) (context.Context, error) {
	cid := strings.TrimSpace(trace.CorrelationID(ctx))
	if cid == "" {
		return ctx, fmt.Errorf("correlation id is required")
	}

	return metadata.AppendToOutgoingContext(ctx, correlationMetadataKey, cid), nil
}

func mapCollectionApplication(
	input extcheckoutpayment.PrepareCollectionObligationInput,
) (*collectionobligationv1.CollectionApplication, error) {
	const op = "grpc.mapCollectionApplication"

	switch input.Application {
	case extcheckoutpayment.PreRecognitionCashCollectionApplication:
		return &collectionobligationv1.CollectionApplication{
			Kind: &collectionobligationv1.CollectionApplication_PreRecognitionCash{
				PreRecognitionCash: &collectionobligationv1.PreRecognitionCashCollection{},
			},
		}, nil

	case extcheckoutpayment.ExistingReceivableCollectionApplication:
		entitlementID := input.MerchantEntitlementID
		if entitlementID.IsZero() {
			return nil, fmt.Errorf("%s: merchant entitlement id is required for existing receivable collection", op)
		}

		return &collectionobligationv1.CollectionApplication{
			Kind: &collectionobligationv1.CollectionApplication_ExistingReceivable{
				ExistingReceivable: &collectionobligationv1.ExistingReceivableCollection{
					MerchantEntitlementId: entitlementID.String(),
				},
			},
		}, nil

	default:
		return nil, fmt.Errorf("%s: unsupported collection application %q", op, input.Application)
	}
}

func mapCreateCheckoutPaymentResponse(
	response *paymentv1.CreateCheckoutPaymentResponse,
) (extcheckoutpayment.CreateCheckoutPaymentResult, error) {
	const op = "grpc.mapCreateCheckoutPaymentResponse"

	if response == nil {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, fmt.Errorf("%s: financial core returned nil checkout payment response", op)
	}

	status, err := mapCheckoutPaymentStatus(response.GetStatus())
	if err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentResult{}, err
	}

	amount := response.GetPaymentAmount()
	result := extcheckoutpayment.CreateCheckoutPaymentResult{
		InvoiceID:              response.GetInvoiceId(),
		PaymentIntentID:        response.GetPaymentIntentId(),
		PaymentAttemptID:       response.GetPaymentAttemptId(),
		PaymentSessionID:       response.GetPaymentSessionId(),
		Status:                 status,
		AmountMinor:            amount.GetAmountMinor(),
		Currency:               amount.GetCurrency(),
		PaymentLink:            response.GetPaymentLink(),
		ReusedIdempotentResult: response.GetReusedIdempotentResult(),
	}

	if expiresAt := response.GetExpiresAt(); expiresAt != nil {
		result.ExpiresAt = expiresAt.AsTime().UTC()
	}

	return result, nil
}

func mapCheckoutPaymentStatus(
	status paymentv1.CheckoutPaymentStatus,
) (extcheckoutpayment.PaymentStatus, error) {
	const op = "grpc.mapCheckoutPaymentStatus"

	switch status {
	case paymentv1.CheckoutPaymentStatus_CHECKOUT_PAYMENT_STATUS_REQUIRES_CUSTOMER_ACTION:
		return extcheckoutpayment.RequiresActionPaymentStatus, nil

	case paymentv1.CheckoutPaymentStatus_CHECKOUT_PAYMENT_STATUS_PROCESSING:
		return extcheckoutpayment.ProcessingPaymentStatus, nil

	case paymentv1.CheckoutPaymentStatus_CHECKOUT_PAYMENT_STATUS_SUCCEEDED:
		return extcheckoutpayment.SucceededPaymentStatus, nil

	case paymentv1.CheckoutPaymentStatus_CHECKOUT_PAYMENT_STATUS_FAILED:
		return extcheckoutpayment.FailedPaymentStatus, nil

	case paymentv1.CheckoutPaymentStatus_CHECKOUT_PAYMENT_STATUS_CANCELLED:
		return extcheckoutpayment.CanceledPaymentStatus, nil

	case paymentv1.CheckoutPaymentStatus_CHECKOUT_PAYMENT_STATUS_EXPIRED:
		return extcheckoutpayment.ExpiredPaymentStatus, nil

	case paymentv1.CheckoutPaymentStatus_CHECKOUT_PAYMENT_STATUS_UNSPECIFIED:
		return "", fmt.Errorf("%s: financial core checkout payment status is unspecified", op)

	default:
		return "", fmt.Errorf("%s: unsupported financial core checkout payment status: %v", op, status)
	}
}

// CheckoutPaymentRequest encodes the request used by the adapter and development matcher.
func CheckoutPaymentRequest(normalized extcheckoutpayment.CreateCheckoutPaymentInput, defaultProvider string) *paymentv1.CreateCheckoutPaymentRequest {
	sourceVersion := normalized.SourceVersion
	provider := normalized.ProviderCode
	if !normalized.ProviderCodeFrozen {
		provider = resolveProviderCode(provider, defaultProvider)
	}
	request := &paymentv1.CreateCheckoutPaymentRequest{
		Source: &financialcommonv1.BusinessSourceReference{
			Type:    normalized.SourceType,
			Id:      normalized.SourceID,
			Version: sourceVersion,
		},
		Payer: &paymentv1.FinancialParty{
			PartyType: normalized.PayerType,
			PartyId:   normalized.PayerID,
		},
		Payee: &paymentv1.FinancialParty{
			PartyType: normalized.PayeeType,
			// Empty string is intentional for platform payees (FC contract).
			PartyId: normalized.PayeeID,
		},
		PaymentAmount: &financialcommonv1.Money{
			AmountMinor: normalized.AmountMinor,
			Currency:    normalized.Currency,
		},
		ProviderCode: provider,
		ReturnUrls: &financialcommonv1.PaymentReturnUrls{
			SuccessUrl: normalized.SuccessReturnURL,
			FailureUrl: normalized.FailureReturnURL,
			CancelUrl:  normalized.CancelReturnURL,
		},
		Description:    normalized.Description,
		IdempotencyKey: normalized.IdempotencyKey,
		Target: &paymentv1.CheckoutPaymentTarget{
			Kind: &paymentv1.CheckoutPaymentTarget_CollectionObligation{
				CollectionObligation: &paymentv1.CollectionObligationCheckoutTarget{
					CollectionObligationId: normalized.CollectionObligationID,
				},
			},
		},
		ExpiresAt: timestamppb.New(normalized.ExpiresAt.UTC()),
	}

	return request
}

// PaymentStatusRequest encodes the request used by the adapter and development matcher.
func PaymentStatusRequest(input extcheckoutpayment.GetPaymentStatusInput) *paymentv1.GetPaymentStatusRequest {
	sourceVersion := input.SourceVersion
	request := &paymentv1.GetPaymentStatusRequest{
		Source: &financialcommonv1.BusinessSourceReference{
			Type:    input.SourceType,
			Id:      input.SourceID,
			Version: sourceVersion,
		},
		PaymentIntentId:  input.PaymentIntentID,
		PaymentAttemptId: input.PaymentAttemptID,
	}
	return request
}

// CollectionObligationRequest encodes the request used by the adapter and development matcher.
func CollectionObligationRequest(input extcheckoutpayment.PrepareCollectionObligationInput) (*collectionobligationv1.PrepareCollectionObligationRequest, error) {
	application, err := mapCollectionApplication(input)
	if err != nil {
		return nil, err
	}

	sourceVersion := input.SourceVersion
	req := &collectionobligationv1.PrepareCollectionObligationRequest{
		Source: &financialcommonv1.BusinessSourceReference{
			Type:    input.SourceType,
			Id:      input.SourceID,
			Version: sourceVersion,
		},
		MerchantId:  input.ExternalMerchantID,
		CustomerId:  input.ExternalCustomerID,
		Amount:      &financialcommonv1.Money{AmountMinor: input.AmountMinor, Currency: input.Currency},
		Application: application,
	}

	if input.Description != "" {
		v := input.Description
		req.Description = &v
	}

	if !input.DueAt.IsZero() {
		req.DueAt = timestamppb.New(input.DueAt.UTC())
	}

	return req, nil
}

// MerchantEntitlementRequest encodes the request used by the adapter and development matcher.
func MerchantEntitlementRequest(input extcheckoutpayment.RecordMerchantEntitlementInput) *merchantentitlementv1.RecordMerchantEntitlementRequest {
	sourceVersion := input.SourceVersion
	req := &merchantentitlementv1.RecordMerchantEntitlementRequest{
		Source: &financialcommonv1.BusinessSourceReference{
			Type:    input.SourceType,
			Id:      input.SourceID,
			Version: sourceVersion,
		},
		MerchantId: input.ExternalMerchantID,
		CustomerId: input.ExternalCustomerID,
		Economics: &merchantentitlementv1.MerchantEntitlementEconomics{
			Currency:                          input.Currency,
			CollectedCashAmountMinor:          input.CollectedCashAmountMinor,
			ReceivableAmountMinor:             input.ReceivableAmountMinor,
			MerchantPayableAmountMinor:        input.MerchantPayableAmountMinor,
			MerchantTransactionFeeAmountMinor: input.MerchantTransactionFeeAmountMinor,
		},
	}

	if destination := input.SettlementDestination; destination != nil {
		req.SettlementDestination = &merchantentitlementv1.MerchantSettlementDestinationReference{
			DestinationId:      destination.ID.String(),
			DestinationVersion: destination.Version,
		}
	}

	if input.CollectedCashPaymentIntentID != "" {
		v := input.CollectedCashPaymentIntentID
		req.CollectedCashPaymentIntentId = &v
	}

	return req
}

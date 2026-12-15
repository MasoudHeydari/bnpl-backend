package grpc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	grpcclient "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	organizationv1 "github.com/parstis/bnpl-backend/gen/proto/identity/organization/v1"
	adaptergrpc "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/grpcclient"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/circuitbreaker"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const (
	defaultTimeout = 5 * time.Second

	circuitGetOrganization = "external.identityorg.get_organization"
)

var _ identityorg.OrganizationClient = (*Client)(nil)

// Client calls the Identity Organization contract over gRPC.
//
// The contract is proposed (see proto/identity/organization/v1). The client
// fails closed: every conclusive upstream failure maps to identityorg.ErrNotFound
// or identityorg.ErrBlocked, and every transport failure maps to
// cerr.ExternalServiceUnavailable. Raw upstream status messages are never
// embedded in returned errors.
type Client struct {
	client  organizationv1.OrganizationServiceClient
	timeout time.Duration
	breaker circuitbreaker.CircuitBreaker
	logger  log.Logger
}

// New constructs a gRPC Identity organization client using the supplied
// connection.
func New(
	conn grpcclient.ClientConnInterface,
	timeout time.Duration,
	breaker circuitbreaker.CircuitBreaker,
	logger log.Logger,
) (*Client, error) {
	const op = "grpc.New"

	if conn == nil {
		return nil, fmt.Errorf("%s: identity organization grpc connection is required", op)
	}

	return newClient(
		organizationv1.NewOrganizationServiceClient(conn),
		timeout,
		breaker,
		logger,
	)
}

func newClient(
	client organizationv1.OrganizationServiceClient,
	timeout time.Duration,
	breaker circuitbreaker.CircuitBreaker,
	logger log.Logger,
) (*Client, error) {
	const op = "grpc.newClient"

	if client == nil {
		return nil, fmt.Errorf("%s: organization service client is required", op)
	}

	if breaker == nil {
		return nil, fmt.Errorf("%s: circuit breaker is required", op)
	}

	if logger == nil {
		return nil, fmt.Errorf("%s: logger is required", op)
	}

	if timeout <= 0 {
		timeout = defaultTimeout
	}

	return &Client{
		client:  client,
		timeout: timeout,
		breaker: breaker,
		logger:  logger,
	}, nil
}

// GetOrganization reads the Identity-owned organization reference.
//
// Mapping:
//   - NOT_FOUND → identityorg.ErrNotFound
//   - INVALID_ARGUMENT / UNAUTHENTICATED / PERMISSION_DENIED /
//     FAILED_PRECONDITION / ALREADY_EXISTS → identityorg.ErrBlocked
//   - DEADLINE_EXCEEDED / UNAVAILABLE / circuit open / transport →
//     cerr.ExternalServiceUnavailable
//   - malformed response (id mismatch, unspecified status) → identityorg.ErrBlocked
func (c *Client) GetOrganization(
	ctx context.Context,
	externalOrganizationID model.ExternalOrganizationID,
) (identityorg.OrganizationRef, error) {
	const op = "grpc.Client.GetOrganization"

	if externalOrganizationID.IsZero() {
		return identityorg.OrganizationRef{}, fmt.Errorf(
			"%s: external organization id is required: %w",
			op,
			identityorg.ErrBlocked,
		)
	}

	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	request := &organizationv1.GetOrganizationRequest{
		OrganizationId: externalOrganizationID.String(),
	}

	var (
		response    *organizationv1.GetOrganizationResponse
		contractErr error
	)

	err := c.breaker.Execute(callCtx, circuitGetOrganization, func(ctx context.Context) error {
		var callErr error

		response, callErr = c.client.GetOrganization(ctx, request)
		if isContractError(callErr) {
			// Deterministic input, permission, and version failures do not
			// indicate dependency ill-health and must not trip the breaker.
			contractErr = callErr

			return nil
		}

		return callErr
	})
	if err != nil {
		return identityorg.OrganizationRef{}, c.mapDependencyError(op, err)
	}

	if contractErr != nil {
		return identityorg.OrganizationRef{}, mapContractError(op, contractErr)
	}

	return toOrganizationRef(op, response, externalOrganizationID)
}

func toOrganizationRef(
	op string,
	response *organizationv1.GetOrganizationResponse,
	requested model.ExternalOrganizationID,
) (identityorg.OrganizationRef, error) {
	if response == nil {
		return identityorg.OrganizationRef{}, fmt.Errorf("%s: nil response: %w", op, identityorg.ErrBlocked)
	}

	// Wire values are used as returned. google/uuid.Parse accepts surrounding
	// whitespace, so reject it explicitly.
	idRaw := response.GetOrganizationId()
	if idRaw != strings.TrimSpace(idRaw) {
		return identityorg.OrganizationRef{}, fmt.Errorf(
			"%s: organization id has surrounding whitespace: %w",
			op,
			identityorg.ErrBlocked,
		)
	}

	externalID, err := model.ParseExternalOrganizationID(idRaw)
	if err != nil {
		return identityorg.OrganizationRef{}, fmt.Errorf("%s: parse organization id: %w", op, identityorg.ErrBlocked)
	}

	if externalID != requested {
		return identityorg.OrganizationRef{}, fmt.Errorf("%s: organization identity mismatch: %w", op, identityorg.ErrBlocked)
	}

	organizationStatus, err := mapStatus(response.GetStatus())
	if err != nil {
		return identityorg.OrganizationRef{}, fmt.Errorf("%s: %w: %w", op, err, identityorg.ErrBlocked)
	}

	if response.GetAggregateVersion() < 0 {
		return identityorg.OrganizationRef{}, fmt.Errorf("%s: negative aggregate version: %w", op, identityorg.ErrBlocked)
	}

	return identityorg.OrganizationRef{
		ExternalID:       externalID,
		DisplayName:      response.GetDisplayName(),
		LegalName:        response.GetLegalName(),
		RegistrationID:   response.GetRegistrationId(),
		Status:           organizationStatus,
		AggregateVersion: response.GetAggregateVersion(),
	}, nil
}

func mapStatus(value organizationv1.OrganizationStatus) (identityorg.Status, error) {
	switch value {
	case organizationv1.OrganizationStatus_ORGANIZATION_STATUS_ACTIVE:
		return identityorg.StatusActive, nil

	case organizationv1.OrganizationStatus_ORGANIZATION_STATUS_INACTIVE:
		return identityorg.StatusInactive, nil

	case organizationv1.OrganizationStatus_ORGANIZATION_STATUS_SUSPENDED:
		return identityorg.StatusSuspended, nil

	case organizationv1.OrganizationStatus_ORGANIZATION_STATUS_CLOSED:
		return identityorg.StatusClosed, nil

	case organizationv1.OrganizationStatus_ORGANIZATION_STATUS_UNSPECIFIED:
		return "", errors.New("organization status unspecified")

	default:
		return "", fmt.Errorf("unsupported organization status %v", value)
	}
}

// isContractError reports deterministic failures that must stay out of
// dependency-health counters. Transport failures still trip the breaker.
func isContractError(err error) bool {
	if err == nil {
		return false
	}

	switch status.Code(err) {
	case codes.InvalidArgument,
		codes.Unauthenticated,
		codes.PermissionDenied,
		codes.NotFound,
		codes.FailedPrecondition,
		codes.AlreadyExists:
		return true

	default:
		return false
	}
}

func mapContractError(op string, err error) error {
	code := status.Code(err)

	if code == codes.NotFound {
		return fmt.Errorf("%s: %w", op, identityorg.ErrNotFound)
	}

	// Status messages may carry upstream details; expose only the code.
	return fmt.Errorf("%s: grpc_code=%s: %w", op, code, identityorg.ErrBlocked)
}

func (c *Client) mapDependencyError(op string, err error) error {
	if errors.Is(err, circuitbreaker.ErrOpen) {
		return c.unavailable(op, fmt.Errorf("%s: identity organization circuit open", op))
	}

	code := status.Code(err)

	switch code {
	case codes.DeadlineExceeded, codes.Unavailable:
		return c.unavailable(
			op,
			fmt.Errorf("%s: identity organization dependency unavailable (grpc_code=%s)", op, code),
		)

	case codes.ResourceExhausted:
		return cerr.NewPublic(
			cerr.CodeTooManyRequests,
			"error.default.too_many_requests",
			fmt.Errorf("%s: identity organization rate limit exceeded (grpc_code=%s)", op, code),
			cerr.Details{},
		)

	default:
		if _, ok := status.FromError(err); ok {
			return cerr.InternalError(fmt.Errorf("%s: identity organization call failed (grpc_code=%s)", op, code))
		}

		return c.unavailable(op, fmt.Errorf("%s: identity organization transport unavailable", op))
	}
}

func (c *Client) unavailable(op string, cause error) error {
	adaptergrpc.LogUnavailable(c.logger, "identity_organization", op, cause)

	return cerr.ExternalServiceUnavailable(cause)
}

package grpc

import (
	"context"
	"fmt"
	"time"

	grpcclient "google.golang.org/grpc"

	referencev1 "github.com/parstis/bnpl-backend/gen/proto/merchant/reference/v1"
	"github.com/parstis/bnpl-backend/pkg/core/circuitbreaker"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const circuitMerchantReference = "external.merchant.reference"

var _ merchant.ReferenceClient = (*ReferenceClient)(nil)

// ReferenceClient invokes the private Merchant Reference contract.
type ReferenceClient struct {
	client  referencev1.MerchantReferenceServiceClient
	timeout time.Duration
	breaker circuitbreaker.CircuitBreaker
}

// NewReferenceClient requires the connection, deadline, and shared circuit breaker.
func NewReferenceClient(
	conn grpcclient.ClientConnInterface,
	timeout time.Duration,
	breaker circuitbreaker.CircuitBreaker,
) (*ReferenceClient, error) {
	const op = "grpc.NewReferenceClient"

	if conn == nil || timeout <= 0 || breaker == nil {
		return nil, fmt.Errorf("%s: connection, positive timeout and circuit breaker are required", op)
	}

	return &ReferenceClient{
		client:  referencev1.NewMerchantReferenceServiceClient(conn),
		timeout: timeout,
		breaker: breaker,
	}, nil
}

func (c *ReferenceClient) execute(ctx context.Context, op string, call func(context.Context) error) error {
	callCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var contractErr error
	err := c.breaker.Execute(callCtx, circuitMerchantReference, func(ctx context.Context) error {
		err := call(ctx)
		if isContractError(err) {
			contractErr = err
			return nil
		}

		return err
	})
	if err != nil {
		return mapError(op, err)
	}

	return mapError(op, contractErr)
}

// GetMerchant reads the Merchant-owned merchant reference.
func (c *ReferenceClient) GetMerchant(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
) (merchant.MerchantRef, error) {
	const op = "grpc.ReferenceClient.GetMerchant"

	if merchantID.IsZero() {
		return merchant.MerchantRef{}, fmt.Errorf("%s: merchant id required: %w", op, merchant.ErrBlocked)
	}

	request := &referencev1.GetMerchantRequest{MerchantId: merchantID.String()}
	var response *referencev1.MerchantReference
	err := c.execute(ctx, op, func(ctx context.Context) error {
		var err error
		response, err = c.client.GetMerchant(ctx, request)
		return err
	})
	if err != nil {
		return merchant.MerchantRef{}, err
	}

	return toMerchantRef(response)
}

// GetOutlet reads the Merchant-owned outlet reference used for BNPL admission.
func (c *ReferenceClient) GetOutlet(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
) (merchant.OutletRef, error) {
	const op = "grpc.ReferenceClient.GetOutlet"

	if merchantID.IsZero() || outletID.IsZero() {
		return merchant.OutletRef{}, fmt.Errorf("%s: merchant and outlet ids required: %w", op, merchant.ErrBlocked)
	}

	request := &referencev1.GetOutletRequest{
		MerchantId: merchantID.String(),
		OutletId:   outletID.String(),
	}
	var response *referencev1.OutletReference
	err := c.execute(ctx, op, func(ctx context.Context) error {
		var err error
		response, err = c.client.GetOutlet(ctx, request)
		return err
	})
	if err != nil {
		return merchant.OutletRef{}, err
	}

	return toOutletRef(response, merchantID, outletID)
}

// ListMerchantOutlets reads a page of outlet references for display.
func (c *ReferenceClient) ListMerchantOutlets(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	pageSize uint32,
	pageToken string,
) (merchant.ListOutletsResult, error) {
	const op = "grpc.ReferenceClient.ListMerchantOutlets"

	if merchantID.IsZero() {
		return merchant.ListOutletsResult{}, fmt.Errorf("%s: merchant id required: %w", op, merchant.ErrBlocked)
	}

	request := &referencev1.ListMerchantOutletsRequest{
		MerchantId: merchantID.String(),
		PageSize:   pageSize,
		PageToken:  pageToken,
	}
	var response *referencev1.ListMerchantOutletsResponse
	err := c.execute(ctx, op, func(ctx context.Context) error {
		var err error
		response, err = c.client.ListMerchantOutlets(ctx, request)
		return err
	})
	if err != nil {
		return merchant.ListOutletsResult{}, err
	}

	return toListOutletsResult(response, merchantID)
}

package grpc

import (
	"context"
	"fmt"
	"time"

	grpcclient "google.golang.org/grpc"

	referencev1 "github.com/parstis/bnpl-backend/gen/proto/parstis/merchant/reference/v1"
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

func executeReference(
	ctx context.Context,
	timeout time.Duration,
	breaker circuitbreaker.CircuitBreaker,
	circuit, op string,
	call func(context.Context) error,
) error {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var contractErr error
	err := breaker.Execute(callCtx, circuit, func(ctx context.Context) error {
		err := call(ctx)
		if isContractError(err) {
			contractErr = err

			return nil
		}

		return err
	},
	)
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
		return merchant.MerchantRef{}, fmt.Errorf("%s: merchant id required: %w", op, merchant.ErrInvalidRequest)
	}

	request := &referencev1.GetMerchantRequest{MerchantId: merchantID.String()}
	var result merchant.MerchantRef
	err := executeReference(
		ctx,
		c.timeout,
		c.breaker,
		circuitMerchantReference,
		op,
		func(ctx context.Context) error {
			response, err := c.client.GetMerchant(ctx, request)
			if err != nil {
				return err
			}

			result, err = toMerchantRef(response, merchantID)
			return err
		},
	)
	if err != nil {
		return merchant.MerchantRef{}, err
	}

	return result, nil
}

// GetOutlet reads the Merchant-owned outlet reference used for BNPL admission.
func (c *ReferenceClient) GetOutlet(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
) (merchant.OutletRef, error) {
	const op = "grpc.ReferenceClient.GetOutlet"

	if merchantID.IsZero() || outletID.IsZero() {
		return merchant.OutletRef{}, fmt.Errorf("%s: merchant and outlet ids required: %w", op, merchant.ErrInvalidRequest)
	}

	request := &referencev1.GetOutletRequest{
		MerchantId: merchantID.String(),
		OutletId:   outletID.String(),
	}
	var result merchant.OutletRef
	err := executeReference(
		ctx,
		c.timeout,
		c.breaker,
		circuitMerchantReference,
		op,
		func(ctx context.Context) error {
			response, err := c.client.GetOutlet(ctx, request)
			if err != nil {
				return err
			}

			result, err = toOutletRef(response.GetOutlet(), merchantID, outletID, response.GetObservedAt())
			return err
		},
	)
	if err != nil {
		return merchant.OutletRef{}, err
	}

	return result, nil
}

// ListMerchantOutlets reads a page of outlet references for display.
func (c *ReferenceClient) ListMerchantOutlets(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	pageSize uint32,
	pageToken string,
) (merchant.ListOutletsResult, error) {
	const op = "grpc.ReferenceClient.ListMerchantOutlets"

	if merchantID.IsZero() || pageSize > 100 {
		return merchant.ListOutletsResult{}, fmt.Errorf("%s: invalid merchant id or page size: %w", op, merchant.ErrInvalidRequest)
	}

	request := &referencev1.ListOutletsRequest{
		MerchantId: merchantID.String(),
		PageSize:   pageSize,
		PageToken:  pageToken,
	}
	var result merchant.ListOutletsResult
	err := executeReference(
		ctx,
		c.timeout,
		c.breaker,
		circuitMerchantReference,
		op,
		func(ctx context.Context) error {
			response, err := c.client.ListOutlets(ctx, request)
			if err != nil {
				return err
			}

			result, err = toListOutletsResult(response, merchantID, pageSize, pageToken)
			return err
		},
	)
	if err != nil {
		return merchant.ListOutletsResult{}, err
	}

	return result, nil
}

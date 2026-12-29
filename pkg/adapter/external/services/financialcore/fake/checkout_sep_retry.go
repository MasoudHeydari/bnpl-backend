//go:build development

package fake

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	paymentv1 "github.com/parstis/bnpl-backend/gen/proto/financial/payment/v1"
	checkoutgrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/checkoutpayment/grpc"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fakerules"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// AdmitSepRetry currently models explicit configured RPC rejection only. The
// stateful FC admission/consumption simulator is implemented with phase 10.
func (c *Client) AdmitSepRetry(ctx context.Context, input extcheckoutpayment.AdmitSepRetryInput) (model.SepRetryAdmission, error) {
	const op = "financialcorefake.Client.AdmitSepRetry"

	_, err := fakerules.Select(ctx, c.rules, paymentv1.CheckoutPaymentService_AdmitSepRetry_FullMethodName,
		checkoutgrpc.SepRetryAdmissionRequest(input), "")
	if err == nil {
		err = status.Error(codes.Unimplemented, "SEP retry simulator is not implemented yet")
	}

	return model.SepRetryAdmission{}, checkoutgrpc.MapSepRetryDependencyError(lognoop.New(), op, err)
}

// CreateSepReplacementCheckout cannot fabricate a successful replacement.
func (c *Client) CreateSepReplacementCheckout(ctx context.Context, input extcheckoutpayment.CreateSepReplacementCheckoutInput) (extcheckoutpayment.CreateCheckoutPaymentResult, error) {
	const op = "financialcorefake.Client.CreateSepReplacementCheckout"

	_, err := fakerules.Select(ctx, c.rules, paymentv1.CheckoutPaymentService_CreateSepReplacementCheckout_FullMethodName,
		checkoutgrpc.SepReplacementCheckoutRequest(input), "")
	if err == nil {
		err = status.Error(codes.Unimplemented, "SEP replacement simulator is not implemented yet")
	}

	return extcheckoutpayment.CreateCheckoutPaymentResult{}, checkoutgrpc.MapSepRetryDependencyError(lognoop.New(), op, err)
}

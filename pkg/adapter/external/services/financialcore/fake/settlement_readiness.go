//go:build development

package fake

import (
	"context"
	"fmt"

	payoutdestinationv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/payoutdestination/v1"
	checkoutgrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/checkoutpayment/grpc"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ReadSettlementDestination consumes only explicitly configured synthetic
// readiness data. An unknown merchant never receives an invented destination.
func (c *Client) ReadSettlementDestination(ctx context.Context, merchant model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
	const op = "financialcorefake.Client.ReadSettlementDestination"
	if c.rules == nil {
		return model.SettlementDestinationReference{}, cerr.ServiceUnavailable(fmt.Errorf("%s: settlement readiness fixture not configured", op))
	}
	out, err := payoutdestinationv1.NewMerchantSettlementReadinessServiceClient(c.rules).GetMerchantSettlementReadiness(ctx, &payoutdestinationv1.GetMerchantSettlementReadinessRequest{MerchantId: merchant.String()})
	if err != nil {
		return model.SettlementDestinationReference{}, checkoutgrpc.MapFinancialCoreDependencyError(lognoop.New(), op, err)
	}
	return checkoutgrpc.MapSettlementReadinessResponse(out)
}

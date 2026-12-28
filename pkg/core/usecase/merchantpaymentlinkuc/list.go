package merchantpaymentlinkuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// List returns the merchant's current (active or retiring) payment link
// versions. An empty list is success. Published Point links are included only
// for a merchant-wide workspace.
func (uc *UseCase) List(ctx context.Context, input ListInput) (ListOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.List"

	if input.ExternalMerchantID.IsZero() {
		return ListOutput{}, merchantIDRequiredError()
	}

	if !input.OutletScope.IsValid() {
		return ListOutput{}, linkOwnershipError(fmt.Errorf("%s: invalid merchant outlet scope", op))
	}

	if input.PointID != nil && !input.OutletScope.IsAllOutlets() {
		return ListOutput{}, linkOwnershipError(fmt.Errorf("%s: point payment links require merchant-wide scope", op))
	}

	var output ListOutput

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			linkQ := uc.paymentLink.Conn(conn)

			links, err := linkQ.ListManagedByMerchant(ctx, input.ExternalMerchantID, input.OutletScope, input.PointID)
			if err != nil {
				return fmt.Errorf("%s: list links: %w", op, err)
			}

			items := make([]LinkView, 0, len(links))
			now := uc.clock.Now().UTC()
			for _, link := range links {
				err = authorizeManagedLink(input.ExternalMerchantID, input.OutletScope, link)
				if err != nil {
					return err
				}

				items = append(items, toManagedLinkView(link, now))
			}

			output = ListOutput{Items: items}

			return nil
		},
	)
	if err != nil {
		return ListOutput{}, err
	}

	if output.Items == nil {
		output.Items = []LinkView{}
	}

	return output, nil
}

// ListInput identifies the merchant whose current links should be listed.
type ListInput struct {
	ExternalMerchantID model.ExternalMerchantID
	OutletScope        model.MerchantOutletScope
	PointID            *model.MerchantAcceptancePointID
}

// ListOutput is the merchant-facing current link collection.
type ListOutput struct {
	Items []LinkView
}

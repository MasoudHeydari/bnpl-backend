package merchantpaymentlinkuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// List returns the merchant's current (active or retiring) payment link
// versions. An empty list is success.
func (uc *UseCase) List(ctx context.Context, input ListInput) (ListOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.List"

	if input.ExternalMerchantID.IsZero() {
		return ListOutput{}, merchantIDRequiredError()
	}

	var output ListOutput

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			linkQ := uc.paymentLink.Conn(conn)

			links, err := linkQ.ListByMerchant(ctx, input.ExternalMerchantID)
			if err != nil {
				return fmt.Errorf("%s: list links: %w", op, err)
			}

			items := make([]LinkView, 0, len(links))
			for _, link := range links {
				items = append(items, toLinkView(link))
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

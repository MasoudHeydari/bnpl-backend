package merchantpaymentlinkuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Get returns one payment link version owned by the merchant. The public token
// is never included.
func (uc *UseCase) Get(ctx context.Context, input GetInput) (GetOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.Get"

	if input.ExternalMerchantID.IsZero() {
		return GetOutput{}, merchantIDRequiredError()
	}

	if input.LinkID.IsZero() {
		return GetOutput{}, linkIDRequiredError()
	}

	var output GetOutput

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			linkQ := uc.paymentLink.Conn(conn)

			link, err := linkQ.GetByID(ctx, input.LinkID)
			if err != nil {
				return mapLinkNotFound(fmt.Errorf("%s: load link: %w", op, err))
			}

			if link.ExternalMerchantID != input.ExternalMerchantID {
				return linkOwnershipError(
					fmt.Errorf("%s: link does not belong to merchant", op),
				)
			}

			output = GetOutput{Link: toLinkView(link)}

			return nil
		},
	)
	if err != nil {
		return GetOutput{}, err
	}

	return output, nil
}

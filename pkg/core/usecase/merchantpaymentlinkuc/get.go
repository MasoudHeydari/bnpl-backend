package merchantpaymentlinkuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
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

			link, err := linkQ.GetManagedByID(ctx, input.LinkID)
			if err != nil {
				return mapLinkNotFound(fmt.Errorf("%s: load link: %w", op, err))
			}

			err = authorizeManagedLink(input.ExternalMerchantID, input.OutletScope, link)
			if err != nil {
				return err
			}

			output = GetOutput{Link: toManagedLinkView(link, uc.clock.Now().UTC())}

			return nil
		},
	)
	if err != nil {
		return GetOutput{}, err
	}

	return output, nil
}

// GetInput identifies a payment link version (or any version in the root chain).
type GetInput struct {
	ExternalMerchantID model.ExternalMerchantID
	OutletScope        model.MerchantOutletScope
	LinkID             model.MerchantPaymentLinkID
}

// GetOutput returns one payment link version.
type GetOutput struct {
	Link LinkView
}

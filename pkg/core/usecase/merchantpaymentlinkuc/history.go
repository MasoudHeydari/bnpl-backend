package merchantpaymentlinkuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// History returns all versions of a logical payment link, newest first. Public
// tokens are never included. Historical visibility is not purchase authority.
func (uc *UseCase) History(ctx context.Context, input HistoryInput) (HistoryOutput, error) {
	const op = "merchantpaymentlinkuc.UseCase.History"

	if input.ExternalMerchantID.IsZero() {
		return HistoryOutput{}, merchantIDRequiredError()
	}

	if input.LinkID.IsZero() {
		return HistoryOutput{}, linkIDRequiredError()
	}

	var output HistoryOutput

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			linkQ := uc.paymentLink.Conn(conn)

			seed, err := linkQ.GetManagedByID(ctx, input.LinkID)
			if err != nil {
				return mapLinkNotFound(fmt.Errorf("%s: load link: %w", op, err))
			}

			err = authorizeManagedLink(input.ExternalMerchantID, input.OutletScope, seed)
			if err != nil {
				return err
			}

			links, err := linkQ.ListManagedHistoryByRoot(ctx, seed.RootLinkID)
			if err != nil {
				return fmt.Errorf("%s: list history: %w", op, err)
			}

			items := make([]LinkView, 0, len(links))
			now := uc.clock.Now().UTC()
			for _, link := range links {
				err = authorizeManagedChain(seed, link)
				if err != nil {
					return err
				}

				items = append(items, toManagedLinkView(link, now))
			}

			output = HistoryOutput{Items: items}

			return nil
		},
	)
	if err != nil {
		return HistoryOutput{}, err
	}

	if output.Items == nil {
		output.Items = []LinkView{}
	}

	return output, nil
}

// HistoryInput identifies a logical link whose versions should be listed.
type HistoryInput struct {
	ExternalMerchantID model.ExternalMerchantID
	OutletScope        model.MerchantOutletScope
	LinkID             model.MerchantPaymentLinkID
}

// HistoryOutput lists all versions of a logical link, newest first.
type HistoryOutput struct {
	Items []LinkView
}

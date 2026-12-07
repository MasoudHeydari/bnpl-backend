package merchantpaymentlinkuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// History returns all versions of a logical payment link, newest first. Public
// tokens are never included.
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

			seed, err := linkQ.GetByID(ctx, input.LinkID)
			if err != nil {
				return mapLinkNotFound(fmt.Errorf("%s: load link: %w", op, err))
			}

			if seed.ExternalMerchantID != input.ExternalMerchantID {
				return linkOwnershipError(
					fmt.Errorf("%s: link does not belong to merchant", op),
				)
			}

			links, err := linkQ.ListHistoryByRoot(ctx, seed.RootLinkID)
			if err != nil {
				return fmt.Errorf("%s: list history: %w", op, err)
			}

			items := make([]LinkView, 0, len(links))
			for _, link := range links {
				items = append(items, toLinkView(link))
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

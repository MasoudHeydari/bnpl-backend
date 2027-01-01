package merchantpaymentlinkuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func (uc *UseCase) loadUsableLink(
	ctx context.Context,
	publicToken string,
	op string,
) (model.MerchantPaymentLink, error) {
	link, err := uc.LoadHistoricalByPublicToken(ctx, publicToken)
	if err != nil {
		return model.MerchantPaymentLink{}, err
	}

	if !link.IsAcceptableAt(uc.clock.Now().UTC()) {
		return model.MerchantPaymentLink{}, linkNotUsableError(fmt.Errorf("%s: source payment link is not usable", op))
	}

	return link, nil
}

package checkoutsessionuc

import (
	"context"
	"fmt"
	"math"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PreparePointCheckout records a verified customer and exact link version
// from a trusted command. It returns no bearer token and starts no purchase.
func (uc *UseCase) PreparePointCheckout(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	link model.MerchantPaymentLinkID,
	customer model.CustomerID,
	command uuid.UUID,
	amount uint64,
	currency model.Currency,
) (model.PointCheckoutSource, error) {
	const op = "checkoutsessionuc.UseCase.PreparePointCheckout"

	if scope.MerchantProfileID.IsZero() || scope.ExternalMerchantID.IsZero() || scope.AcceptancePointID.IsZero() ||
		link.IsZero() || customer.IsZero() || command == uuid.Nil || amount == 0 || amount > math.MaxInt64 || !currency.IsValid() {
		return model.PointCheckoutSource{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid point checkout input", op), nil)
	}

	result, _, err := uc.preparePointCheckout(
		ctx,
		repo.PointCheckoutPreparation{Scope: scope, LinkID: link, CustomerID: customer, CommandID: command, AmountMinor: amount, Currency: currency},
		nil,
	)

	return result, err
}

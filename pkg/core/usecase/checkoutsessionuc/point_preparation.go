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

	token, err := model.GenerateCheckoutSessionToken(uc.random)
	if err != nil {
		return model.PointCheckoutSource{}, fmt.Errorf("%s: generate checkout token: %w", op, err)
	}

	returnURL := uc.checkoutURLs.Checkout(token)
	if returnURL == "" {
		return model.PointCheckoutSource{}, cerr.InternalError(fmt.Errorf("%s: checkout public origin is not configured", op))
	}

	var result model.PointCheckoutSource
	err = uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					sessionQ := uc.checkoutSession.Tx(tx)
					pointQ, ok := sessionQ.(repo.CheckoutSessionPointTxQueryer)
					if !ok {
						return fmt.Errorf("%s: point checkout storage unavailable", op)
					}

					now := uc.clock.Now().UTC()
					prepared, err := pointQ.PreparePointCheckout(ctx, repo.PointCheckoutPreparation{
						Scope: scope, LinkID: link, CustomerID: customer, CommandID: command,
						AmountMinor: amount, Currency: currency, Token: token, ReturnURL: returnURL,
						Now: now, ExpiresAt: now.Add(uc.ttl),
					})
					if err != nil {
						return err
					}

					result = prepared

					return nil
				},
			)
		},
	)
	if err != nil {
		return model.PointCheckoutSource{}, fmt.Errorf("%s: %w", op, err)
	}

	return result, nil
}

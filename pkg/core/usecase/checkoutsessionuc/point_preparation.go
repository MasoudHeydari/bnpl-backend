package checkoutsessionuc

import (
	"context"
	"fmt"
	"math"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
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

// PointCheckoutFromLinkInput contains the exact bearer link and a subject
// established by a trusted authentication layer, not a local customer ID.
type PointCheckoutFromLinkInput struct {
	LinkToken   string
	Subject     model.ExternalSubjectID
	CommandID   uuid.UUID
	AmountMinor uint64
	Currency    model.Currency
}

// PreparePointCheckoutFromLink connects token possession and freshly verified
// Customer evidence to an outlet-free internal checkout. It issues no
// checkout token to the caller, exposes no public endpoint and starts no charge.
func (uc *UseCase) PreparePointCheckoutFromLink(
	ctx context.Context,
	input PointCheckoutFromLinkInput,
) (model.PointCheckoutSource, error) {
	const op = "checkoutsessionuc.UseCase.PreparePointCheckoutFromLink"

	if err := merchantpaymentlink.ValidatePublicTokenFormat(input.LinkToken); err != nil {
		return model.PointCheckoutSource{}, cerr.ResourceNotFound(fmt.Errorf("%s: point link not found", op))
	}

	if input.Subject.IsZero() || input.CommandID == uuid.Nil || input.AmountMinor == 0 ||
		input.AmountMinor > math.MaxInt64 || !input.Currency.IsValid() {
		return model.PointCheckoutSource{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid point checkout input", op))
	}

	result, _, err := uc.preparePointCheckoutWithBuyer(ctx, input.Subject, repo.PointCheckoutPreparation{
		SourceLinkToken: input.LinkToken, CommandID: input.CommandID, AmountMinor: input.AmountMinor, Currency: input.Currency,
	})

	return result, err
}

// PreparePublishedPointCheckoutFromLink verifies a public Point token and
// buyer, then rechecks the exact published activation under the local write
// fence. This prepares internal evidence only; it returns no checkout token
// and never creates a financial obligation or starts a payment.
func (uc *UseCase) PreparePublishedPointCheckoutFromLink(
	ctx context.Context,
	input PointCheckoutFromLinkInput,
	readPublication func(context.Context, string) (model.PublishedMerchantPointPaymentLink, error),
) (model.PointCheckoutSource, error) {
	result, _, err := uc.preparePublishedPointCheckoutFromLink(ctx, input, readPublication)

	return result, err
}

func (uc *UseCase) preparePublishedPointCheckoutFromLink(
	ctx context.Context,
	input PointCheckoutFromLinkInput,
	readPublication func(context.Context, string) (model.PublishedMerchantPointPaymentLink, error),
) (model.PointCheckoutSource, model.CheckoutSessionToken, error) {
	const op = "checkoutsessionuc.UseCase.PreparePublishedPointCheckoutFromLink"

	if err := merchantpaymentlink.ValidatePublicTokenFormat(input.LinkToken); err != nil {
		return model.PointCheckoutSource{}, "", cerr.ResourceNotFound(fmt.Errorf("%s: point link not found", op))
	}

	if input.Subject.IsZero() || input.CommandID == uuid.Nil || input.AmountMinor == 0 ||
		input.AmountMinor > math.MaxInt64 || !input.Currency.IsValid() {
		return model.PointCheckoutSource{}, "", cerr.InvalidArgument(fmt.Errorf("%s: invalid point checkout input", op))
	}

	if readPublication == nil {
		return model.PointCheckoutSource{}, "", cerr.ServiceUnavailable(fmt.Errorf("%s: public point checkout is not configured", op))
	}

	link, err := readPublication(ctx, input.LinkToken)
	if err != nil {
		return model.PointCheckoutSource{}, "", err
	}

	if link.ActivationRevision <= 0 || link.Link.ID.IsZero() || link.Scope.MerchantProfileID.IsZero() ||
		link.Scope.ExternalMerchantID.IsZero() || link.Scope.AcceptancePointID.IsZero() {
		return model.PointCheckoutSource{}, "", cerr.ResourceNotFound(fmt.Errorf("%s: point publication is invalid", op))
	}

	return uc.preparePointCheckoutWithBuyer(ctx, input.Subject, repo.PointCheckoutPreparation{
		Scope: link.Scope, LinkID: link.Link.ID, PublishedActivationRevision: link.ActivationRevision,
		CommandID: input.CommandID, AmountMinor: input.AmountMinor, Currency: input.Currency,
	})
}

func (uc *UseCase) preparePointCheckoutWithBuyer(
	ctx context.Context,
	subject model.ExternalSubjectID,
	input repo.PointCheckoutPreparation,
) (model.PointCheckoutSource, model.CheckoutSessionToken, error) {
	resolved, err := uc.resolvePaymentLinkCustomer(ctx, subject)
	if err != nil {
		return model.PointCheckoutSource{}, "", err
	}

	return uc.preparePointCheckout(
		ctx,
		input,
		func(ctx context.Context, tx repo.Tx) (model.CustomerID, error) {
			profilesQ := uc.customerProfile.Tx(tx)
			buyer, err := profilesQ.LockByExternalSubjectID(ctx, subject)
			if err != nil {
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return model.CustomerID{}, extcustomer.VerifiedEvidenceRequired()
				}

				return model.CustomerID{}, err
			}

			if !buyer.IsActive() || buyer.ExternalSubjectID != subject ||
				buyer.ExternalCustomerID != resolved.ExternalCustomerID || buyer.CreditOwnerID.IsZero() {
				return model.CustomerID{}, extcustomer.VerifiedEvidenceRequired()
			}

			matches, err := profilesQ.MatchesNationalCode(ctx, buyer.ID, resolved.NationalCode)
			if err != nil {
				return model.CustomerID{}, err
			}

			if !matches {
				return model.CustomerID{}, extcustomer.VerifiedEvidenceRequired()
			}

			return buyer.ID, nil
		},
	)
}

func (uc *UseCase) preparePointCheckout(
	ctx context.Context,
	input repo.PointCheckoutPreparation,
	resolveBuyer func(context.Context, repo.Tx) (model.CustomerID, error),
) (model.PointCheckoutSource, model.CheckoutSessionToken, error) {
	const op = "checkoutsessionuc.UseCase.preparePointCheckout"

	token, err := model.GenerateCheckoutSessionToken(uc.random)
	if err != nil {
		return model.PointCheckoutSource{}, "", fmt.Errorf("%s: generate checkout token: %w", op, err)
	}

	returnURL := uc.checkoutURLs.Checkout(token)
	if returnURL == "" {
		return model.PointCheckoutSource{}, "", cerr.InternalError(fmt.Errorf("%s: checkout public origin is not configured", op))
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

					if resolveBuyer != nil {
						buyer, err := resolveBuyer(ctx, tx)
						if err != nil {
							return err
						}

						input.CustomerID = buyer
					}

					now := uc.clock.Now().UTC()
					input.Token = token
					input.ReturnURL = returnURL
					input.Now = now
					input.ExpiresAt = now.Add(uc.ttl)
					prepared, err := pointQ.PreparePointCheckout(ctx, input)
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
		return model.PointCheckoutSource{}, "", fmt.Errorf("%s: %w", op, err)
	}

	return result, token, nil
}

package checkoutsessionuc

import (
	"context"
	"fmt"
	"math"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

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

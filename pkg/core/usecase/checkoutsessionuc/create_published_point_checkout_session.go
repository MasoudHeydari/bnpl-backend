package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CreatePublishedPointCheckoutSession returns the stored token and a truthful
// create/replay result, never the temporary token generated for a retry.
func (uc *UseCase) CreatePublishedPointCheckoutSession(
	ctx context.Context,
	in PointCheckoutFromLinkInput,
	readPublication func(context.Context, string) (model.PublishedMerchantPointPaymentLink, error),
) (CreateFromPaymentLinkOutput, error) {
	const op = "checkoutsessionuc.UseCase.CreatePublishedPointCheckoutSession"

	source, proposed, err := uc.preparePublishedPointCheckoutFromLink(ctx, in, readPublication)
	if err != nil {
		return CreateFromPaymentLinkOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	stored, err := uc.readPublishedPointBuyerSession(ctx, repo.PublishedPointBuyerSessionQuery{
		SessionID: source.SessionID, Subject: in.Subject, LinkToken: in.LinkToken,
	})
	if err != nil {
		return CreateFromPaymentLinkOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	result := CreateResultAlreadyExists
	if stored.Session.PublicToken == proposed {
		result = CreateResultCreated
	}

	return CreateFromPaymentLinkOutput{Session: stored.Session, Result: result}, nil
}

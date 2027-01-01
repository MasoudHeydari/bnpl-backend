package bootstrap

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/paymentlinkrs"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
)

type pointBuyerHTTP struct {
	app *App
}

func (h pointBuyerHTTP) Create(
	ctx context.Context,
	in checkoutsessionuc.PointCheckoutFromLinkInput,
) (checkoutsessionuc.CreateFromPaymentLinkOutput, error) {
	return h.app.UseCases.CheckoutSession.CreatePublishedPointCheckoutSession(ctx, in, h.readPublication)
}

func (h pointBuyerHTTP) readPublication(ctx context.Context, token string) (model.PublishedMerchantPointPaymentLink, error) {
	var out model.PublishedMerchantPointPaymentLink
	links := merchantpaymentlinkrp.New()
	err := h.app.Pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		published, err := links.GetPublishedPointLinkByToken(ctx, conn, token, h.app.Infrastructure.Clock.Now().UTC())
		if err != nil {
			return err
		}

		out = published

		return nil
	})

	return out, err
}

func pointBuyerSessionInput(input paymentlinkrs.PointBuyerSession) checkoutsessionuc.PublishedPointCheckoutSessionInput {
	return checkoutsessionuc.PublishedPointCheckoutSessionInput{
		Token: input.Token, Subject: input.Subject, LinkToken: input.LinkToken,
		ConfirmationObservation: input.ConfirmationObservation,
		SepRetry:                input.SepRetry,
	}
}

func (h pointBuyerHTTP) Get(
	ctx context.Context,
	in paymentlinkrs.PointBuyerSession,
) (checkoutsessionuc.GetPaymentLinkSessionOutput, error) {
	return h.app.UseCases.CheckoutSession.GetPublishedPointCheckoutSession(ctx, h.app.runtimePointCheckoutSources(), pointBuyerSessionInput(in))
}

func (h pointBuyerHTTP) Inspect(ctx context.Context, in paymentlinkrs.PointBuyerSession) (checkoutsessionuc.GetPaymentLinkSessionOutput, error) {
	return h.app.UseCases.CheckoutSession.InspectPublishedPointCheckoutSession(ctx, pointBuyerSessionInput(in))
}

func (h pointBuyerHTTP) Select(
	ctx context.Context,
	in paymentlinkrs.PointBuyerSession,
	version model.FinancingPlanVersionID,
	generation int,
) (checkoutsessionuc.SelectSelectionOutput, error) {
	return h.app.UseCases.CheckoutSession.SelectPublishedPointCheckout(
		ctx,
		h.app.runtimePointCheckoutSources(),
		pointBuyerSessionInput(in),
		version,
		generation,
	)
}

func (h pointBuyerHTTP) Confirm(
	ctx context.Context,
	in paymentlinkrs.PointBuyerSession,
	generation int,
	command uuid.UUID,
) (checkoutsessionuc.ConfirmOutput, error) {
	const op = "bootstrap.pointBuyerHTTP.Confirm"
	session := h.app.UseCases.CheckoutSession
	sources := h.app.runtimePointCheckoutSources()
	input := pointBuyerSessionInput(in)

	confirmation, err := session.ConfirmPublishedPointCheckoutSession(
		ctx,
		sources,
		input,
		"",
		generation,
		command,
	)
	if err != nil {
		return checkoutsessionuc.ConfirmOutput{}, err
	}

	state, err := session.GetPublishedPointCheckoutSession(ctx, sources, input)
	if err != nil {
		return checkoutsessionuc.ConfirmOutput{}, err
	}

	if confirmation.Fulfillment == nil {
		if state.Offer != nil && confirmation.Outcome == model.DeniedDecisionOutcome {
			return checkoutsessionuc.ConfirmOutput{
				Session: state.Session, Offer: *state.Offer, ReconfirmRequired: true,
			}, nil
		}

		return checkoutsessionuc.ConfirmOutput{}, cerr.InternalError(fmt.Errorf("%s: confirmation result missing", op))
	}

	result := confirmation.Fulfillment

	// The freshly loaded snapshot contains both the session status and the
	// exact payable attempt. A financial result may have arrived after the
	// fulfillment returned; never expose a stale or replacement redirect.
	output := checkoutsessionuc.ConfirmOutput{Session: state.Session, Contract: result.Contract}
	if result.PaymentRequired && state.PaymentActionAttemptID != nil &&
		*state.PaymentActionAttemptID == result.PaymentAttempt.ID {
		output.PaymentRequired = true
		output.PaymentAttempt = result.PaymentAttempt
		output.Payment = result.Payment
	}

	return output, nil
}

func (h pointBuyerHTTP) Cancel(ctx context.Context, in paymentlinkrs.PointBuyerSession) (checkoutsessionuc.CancelOutput, error) {
	return h.app.UseCases.CheckoutSession.CancelPublishedPointCheckoutSession(ctx, pointBuyerSessionInput(in))
}

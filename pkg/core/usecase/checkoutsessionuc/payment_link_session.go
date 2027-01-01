package checkoutsessionuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func (uc *UseCase) withPaymentLinkCreditOptions(
	ctx context.Context,
	output GetPaymentLinkSessionOutput,
	externalCustomerID model.ExternalCustomerID,
) (GetPaymentLinkSessionOutput, error) {
	session := output.Session
	previews, previewErr := uc.buildCreditKindsPreview(ctx, session, externalCustomerID)
	if previewErr != nil {
		return GetPaymentLinkSessionOutput{}, previewErr
	}

	options := make([]CreditOption, 0, len(previews))
	for _, preview := range previews {
		options = append(options, CreditOption{
			CreditKind:           preview.Kind,
			Available:            preview.Available,
			Reason:               preview.Reason,
			RemainingAmountMinor: preview.RemainingAmountMinor,
			SpendableAmountMinor: preview.SpendableAmountMinor,
			PurchaseAllowed:      preview.Available,
			FinancingPlan:        preview.FinancingPlan,
			InstallmentCount:     preview.InstallmentCount,
		})
	}

	output.CreditOptions = options

	return output, nil
}

func (uc *UseCase) selectPaymentLinkCreditKind(
	ctx context.Context,
	input SelectPaymentLinkSelectionInput,
) (model.CheckoutSession, error) {
	const op = "checkoutsessionuc.UseCase.selectPaymentLinkCreditKind"

	var session model.CheckoutSession

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			sessionQ := uc.checkoutSession.Tx(tx)
			customerQ := uc.customerProfile.Tx(tx)

			locked, err := sessionQ.LockByPublicToken(ctx, input.Token)
			if err != nil {
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					return checkoutSessionNotFoundError(err)
				}

				return err
			}

			if err := assertPaymentLinkSession(locked, input.PaymentLinkID, op); err != nil {
				return err
			}

			profile, err := customerQ.LockByExternalCustomerID(ctx, input.ExternalCustomerID)
			if err != nil {
				return err
			}

			if err := assertBoundCustomer(locked, profile.ID); err != nil {
				return err
			}

			if locked.Status != model.OpenCheckoutSessionStatus {
				return checkoutSessionNotContinuableError(fmt.Errorf(
					"%s: checkout status %q", op, locked.Status,
				))
			}

			if locked.ContractID != nil && !locked.ContractID.IsZero() {
				return checkoutSessionNotContinuableError(fmt.Errorf(
					"%s: checkout already linked to a contract", op,
				))
			}

			now := uc.clock.Now().UTC()
			if locked.IsExpiredAt(now) {
				return checkoutSessionExpiredError()
			}

			if err := uc.requirePaymentLinkSourceTx(ctx, tx, locked); err != nil {
				return err
			}

			now = uc.clock.Now().UTC()
			if locked.IsExpiredAt(now) {
				return checkoutSessionExpiredError()
			}

			if locked.SelectedCreditKind == input.CreditKind {
				session = locked

				return nil
			}

			if locked.EvaluationGeneration != input.ExpectedEvaluationGeneration {
				return checkoutCreditKindSelectionStaleError(fmt.Errorf(
					"%s: expected evaluation generation %d but session is at %d",
					op,
					input.ExpectedEvaluationGeneration,
					locked.EvaluationGeneration,
				))
			}

			selected, replaceErr := sessionQ.ReplaceSelectedCreditKindAndInvalidateEvaluation(
				ctx,
				locked.ID,
				input.CreditKind,
				input.ExpectedEvaluationGeneration,
				locked.DecisionID,
				now,
			)
			if replaceErr != nil {
				if cerr.IsCode(replaceErr, cerr.CodeConflict) {
					return checkoutCreditKindSelectionStaleError(replaceErr)
				}

				return replaceErr
			}

			session = selected

			return nil
		})
	})

	return session, err
}

func (uc *UseCase) loadOwnedPaymentLinkSession(
	ctx context.Context,
	token model.CheckoutSessionToken,
	externalCustomerID model.ExternalCustomerID,
	paymentLinkID model.MerchantPaymentLinkID,
	op string,
) (model.CheckoutSession, model.CustomerProfile, error) {
	var (
		session model.CheckoutSession
		profile model.CustomerProfile
	)

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		sessionQ := uc.checkoutSession.Conn(conn)
		customerQ := uc.customerProfile.Conn(conn)

		found, err := sessionQ.GetByPublicToken(ctx, token)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return checkoutSessionNotFoundError(err)
			}

			return err
		}

		if err := assertPaymentLinkSession(found, paymentLinkID, op); err != nil {
			return err
		}

		loaded, err := customerQ.GetByExternalCustomerID(ctx, externalCustomerID)
		if err != nil {
			return err
		}

		if err := assertBoundCustomer(found, loaded.ID); err != nil {
			return err
		}

		session = found
		profile = loaded

		return nil
	})
	if err != nil {
		return model.CheckoutSession{}, model.CustomerProfile{}, err
	}

	return session, profile, nil
}

func assertPaymentLinkSession(
	session model.CheckoutSession,
	paymentLinkID model.MerchantPaymentLinkID,
	op string,
) error {
	if session.Origin != model.InternalCheckoutSessionOrigin {
		return checkoutSessionNotFoundError(fmt.Errorf("%s: origin is %q", op, session.Origin))
	}

	if session.PurchaseChannel != model.PaymentLinkPurchaseChannel {
		return checkoutSessionNotFoundError(fmt.Errorf(
			"%s: purchase channel is %q",
			op,
			session.PurchaseChannel,
		))
	}

	if session.MerchantPaymentLinkID == nil || session.MerchantPaymentLinkID.IsZero() {
		return checkoutSessionNotFoundError(fmt.Errorf("%s: missing source link", op))
	}

	if !paymentLinkID.IsZero() {
		if *session.MerchantPaymentLinkID != paymentLinkID {
			return checkoutCustomerIdentityConflictError(fmt.Errorf(
				"%s: checkout is not bound to the payment link",
				op,
			))
		}
	}

	return nil
}

func (uc *UseCase) checkPaymentLinkSnapshot(ctx context.Context, session model.CheckoutSession) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		merchants := uc.merchantProfile.Conn(conn)
		outlets := uc.merchantOutlet.Conn(conn)

		merchant, err := merchants.GetByID(ctx, session.MerchantProfileID)
		if err != nil {
			return err
		}

		outlet, err := outlets.GetByID(ctx, session.MerchantOutletID)
		if err != nil {
			return err
		}

		return uc.paymentLinkAdmission.CheckSnapshot(ctx, conn, *session.MerchantPaymentLinkID, merchant, outlet)
	})
}

func (uc *UseCase) requirePaymentLinkSourceTx(
	ctx context.Context,
	tx repo.Tx,
	session model.CheckoutSession,
) error {
	const op = "checkoutsessionuc.UseCase.requirePaymentLinkSourceTx"

	if err := assertPaymentLinkSession(session, model.MerchantPaymentLinkID{}, op); err != nil {
		return err
	}

	merchants := uc.merchantProfile.Tx(tx)
	outlets := uc.merchantOutlet.Tx(tx)
	merchant, err := merchants.LockByID(ctx, session.MerchantProfileID)
	if err != nil {
		return err
	}

	outlet, err := outlets.LockByID(ctx, session.MerchantOutletID)
	if err != nil {
		return err
	}

	err = uc.paymentLinkAdmission.CheckUsable(ctx, tx, *session.MerchantPaymentLinkID, merchant, outlet)
	if errors.Is(err, merchantadmission.ErrDenied) {
		return newCheckoutNotAllowedError(err)
	}

	return err
}

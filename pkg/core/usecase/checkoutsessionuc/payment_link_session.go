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

// GetPaymentLinkSessionInput reads a payment-link checkout for the JWT customer.
type GetPaymentLinkSessionInput struct {
	Token              model.CheckoutSessionToken
	ExternalCustomerID model.ExternalCustomerID
	PaymentLinkID      model.MerchantPaymentLinkID
}

// GetPaymentLinkSessionOutput is the customer projection for a payment-link checkout.
type GetPaymentLinkSessionOutput struct {
	Session       model.CheckoutSession
	CreditOptions []CreditOption
	Offer         *Offer
	// NewCommitmentAllowed is provisional local source availability, not financial approval.
	NewCommitmentAllowed bool
	// RetryPaymentAvailable refers only to the same linked contract and a resolved terminal payment.
	RetryPaymentAvailable bool
	// PaymentActionAttemptID is internal; it fences a Point Confirm response against current state.
	PaymentActionAttemptID *model.PaymentAttemptID
	// PointConfirmationObservation carries the first server observation during
	// Point confirmation classification. It is not a public DTO field.
	PointConfirmationObservation *PointConfirmationObservation
}

// GetPaymentLinkSession returns session state, credit options, and any prepared
// offer for an authenticated customer. No OTP is involved.
func (uc *UseCase) GetPaymentLinkSession(
	ctx context.Context,
	input GetPaymentLinkSessionInput,
) (GetPaymentLinkSessionOutput, error) {
	const op = "checkoutsessionuc.UseCase.GetPaymentLinkSession"

	if err := validateCheckoutSessionToken(input.Token); err != nil {
		return GetPaymentLinkSessionOutput{}, err
	}

	if input.ExternalCustomerID.IsZero() {
		return GetPaymentLinkSessionOutput{}, externalCustomerIDRequiredError()
	}

	session, _, err := uc.loadOwnedPaymentLinkSession(
		ctx,
		input.Token,
		input.ExternalCustomerID,
		input.PaymentLinkID,
		op,
	)
	if err != nil {
		return GetPaymentLinkSessionOutput{}, err
	}

	output := GetPaymentLinkSessionOutput{Session: session}
	now := uc.clock.Now().UTC()
	output.Session.Status = projectedCheckoutStatus(session, now)

	if output.Session.Status == model.OpenCheckoutSessionStatus && session.ContractID == nil {
		sourceErr := uc.checkPaymentLinkSnapshot(ctx, session)
		if sourceErr != nil && !errors.Is(sourceErr, merchantadmission.ErrDenied) {
			return GetPaymentLinkSessionOutput{}, sourceErr
		}

		if sourceErr == nil {
			output.NewCommitmentAllowed = true
			output, err = uc.withPaymentLinkCreditOptions(ctx, output, input.ExternalCustomerID)
			if err != nil {
				return GetPaymentLinkSessionOutput{}, err
			}
		}
	}

	if output.Session.Status == model.OpenCheckoutSessionStatus && session.ContractID != nil {
		contract, attempt, paymentRequired, loadErr := uc.loadCheckoutPaymentContext(ctx, session)
		if loadErr != nil {
			return GetPaymentLinkSessionOutput{}, loadErr
		}

		if paymentRequired && attempt != nil && resolvedCheckoutPaymentFailure(*attempt) && contract.AllowsCheckoutPaymentInitiationAt(now) {
			sourceErr := uc.checkPaymentLinkSnapshot(ctx, session)
			if sourceErr != nil && !errors.Is(sourceErr, merchantadmission.ErrDenied) {
				return GetPaymentLinkSessionOutput{}, sourceErr
			}

			output.RetryPaymentAvailable = sourceErr == nil
		}
	}

	if session.SelectedCreditKind == "" ||
		session.DecisionID == nil ||
		session.DecisionID.IsZero() {
		return output, nil
	}

	offer, projectErr := uc.projectPersistedOffer(ctx, session)
	if projectErr != nil {
		return GetPaymentLinkSessionOutput{}, projectErr
	}

	offer.AvailableCreditMinor = 0
	offer.ExposeAvailableCredit = false
	output.Offer = &offer

	return output, nil
}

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

// SelectPaymentLinkSelectionInput records credit-kind selection for a
// payment-link checkout owned by the authenticated customer.
type SelectPaymentLinkSelectionInput struct {
	Token                        model.CheckoutSessionToken
	ExternalCustomerID           model.ExternalCustomerID
	PaymentLinkID                model.MerchantPaymentLinkID
	CreditKind                   model.CreditKind
	ExpectedEvaluationGeneration int
}

// SelectPaymentLinkSelection records SelectedCreditKind and prepares the Offer
// without OTP.
func (uc *UseCase) SelectPaymentLinkSelection(
	ctx context.Context,
	input SelectPaymentLinkSelectionInput,
) (SelectSelectionOutput, error) {
	const op = "checkoutsessionuc.UseCase.SelectPaymentLinkSelection"

	if err := validateCheckoutSessionToken(input.Token); err != nil {
		return SelectSelectionOutput{}, err
	}

	if input.ExternalCustomerID.IsZero() {
		return SelectSelectionOutput{}, externalCustomerIDRequiredError()
	}

	if !input.CreditKind.IsValid() {
		return SelectSelectionOutput{}, validationError("INVALID", "credit_kind", "error.credit_kind_invalid")
	}

	if input.ExpectedEvaluationGeneration < 1 {
		return SelectSelectionOutput{}, validationError(
			"REQUIRED",
			"expected_evaluation_generation",
			"error.expected_evaluation_generation_required",
		)
	}

	session, err := uc.selectPaymentLinkCreditKind(ctx, input)
	if err != nil {
		return SelectSelectionOutput{}, err
	}

	prepared, offer, prepErr := uc.prepareOfferForBoundSession(ctx, session, input.ExternalCustomerID)
	if prepErr != nil {
		return SelectSelectionOutput{}, prepErr
	}

	if prepared.DecisionID == nil || prepared.DecisionID.IsZero() {
		if offer.Outcome == DeniedOfferOutcome {
			return SelectSelectionOutput{
				Session:              prepared,
				EvaluationGeneration: prepared.EvaluationGeneration,
				Offer:                offer,
			}, nil
		}

		return SelectSelectionOutput{}, checkoutOfferNotReadyError(
			fmt.Errorf("%s: selection did not produce a financing decision", op),
		)
	}

	if offer.Outcome == ApprovedOfferOutcome {
		uc.observer.OfferPrepared(ctx, prepared.ID, *prepared.DecisionID)
	}

	return SelectSelectionOutput{
		Session:              prepared,
		EvaluationGeneration: prepared.EvaluationGeneration,
		Offer:                offer,
	}, nil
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

// ConfirmPaymentLinkInput confirms a payment-link checkout without OTP.
type ConfirmPaymentLinkInput struct {
	Token                model.CheckoutSessionToken
	ExternalCustomerID   model.ExternalCustomerID
	PaymentLinkID        model.MerchantPaymentLinkID
	EvaluationGeneration int
	TenantID             model.TenantID
	ContextID            model.ContextID
	IdempotencyKey       string
}

// ConfirmPaymentLink confirms financing for a payment-link session using the
// internal Confirm path (no checkout OTP).
func (uc *UseCase) ConfirmPaymentLink(
	ctx context.Context,
	input ConfirmPaymentLinkInput,
) (ConfirmOutput, error) {
	const op = "checkoutsessionuc.UseCase.ConfirmPaymentLink"

	session, _, err := uc.loadOwnedPaymentLinkSession(
		ctx,
		input.Token,
		input.ExternalCustomerID,
		input.PaymentLinkID,
		op,
	)
	if err != nil {
		return ConfirmOutput{}, err
	}

	if session.Status == model.OpenCheckoutSessionStatus && session.ContractID == nil {
		if err := uc.checkPaymentLinkSnapshot(ctx, session); err != nil {
			if errors.Is(err, merchantadmission.ErrDenied) {
				return ConfirmOutput{}, newCheckoutNotAllowedError(err)
			}

			return ConfirmOutput{}, err
		}
	}

	return uc.Confirm(ctx, ConfirmInput{
		CheckoutSessionID:    session.ID,
		ExternalCustomerID:   input.ExternalCustomerID,
		TenantID:             input.TenantID,
		ContextID:            input.ContextID,
		EvaluationGeneration: input.EvaluationGeneration,
		IdempotencyKey:       input.IdempotencyKey,
		initialOnly:          session.ContractID == nil,
	})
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

// ExternalCustomerIDForSubject resolves the CRS external_customer_id for an
// authenticated Identity subject. Payment-link JWT routes use this after create
// so subsequent steps do not re-bind phone OTP state.
func (uc *UseCase) ExternalCustomerIDForSubject(
	ctx context.Context,
	externalSubjectID model.ExternalSubjectID,
) (model.ExternalCustomerID, error) {
	const op = "checkoutsessionuc.UseCase.ExternalCustomerIDForSubject"

	if externalSubjectID.IsZero() {
		return model.ExternalCustomerID{}, externalCustomerIDRequiredError()
	}

	var externalCustomerID model.ExternalCustomerID

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		customerQ := uc.customerProfile.Conn(conn)
		profile, err := customerQ.GetByExternalSubjectID(ctx, externalSubjectID)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return checkoutCustomerIdentityConflictError(fmt.Errorf(
					"%s: customer profile not found for subject",
					op,
				))
			}

			return err
		}

		if profile.ExternalCustomerID.IsZero() {
			return cerr.InternalError(fmt.Errorf("%s: profile missing external customer id", op))
		}

		externalCustomerID = profile.ExternalCustomerID

		return nil
	})
	if err != nil {
		return model.ExternalCustomerID{}, err
	}

	return externalCustomerID, nil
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

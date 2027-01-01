package checkoutsessionuc

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/event/checkoutlifecycle"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// checkoutSessionDecisionKeyPrefix namespaces the Decision idempotency key
// derived from a checkout session. The evaluation generation is appended so an
// expired offer can be re-evaluated without mutating Decision history: each
// generation is a new immutable Decision keyed separately.
const checkoutSessionDecisionKeyPrefix = "checkout-session:"

// purchaseContextForSession builds the Decision purchase context from the
// frozen session channel and outlet mapping. POS resolves an enabled POS/GPS
// identity for the session outlet; online uses ExternalOutletID.
func (uc *UseCase) purchaseContextForSession(
	ctx context.Context,
	conn repo.Conn,
	session model.CheckoutSession,
	outlet model.MerchantOutlet,
	channel model.PurchaseChannel,
) (decisionuc.PurchaseContext, error) {
	const op = "checkoutsessionuc.UseCase.purchaseContextForSession"

	switch channel {
	case model.OnlinePurchaseChannel, model.PaymentLinkPurchaseChannel:
		return decisionuc.PurchaseContext{
			Channel:          channel,
			ExternalOutletID: outlet.ExternalOutletID,
			MerchantOrderID:  session.MerchantOrderID,
		}, nil

	case model.POSPurchaseChannel:
		outletQ := uc.merchantOutlet.Conn(conn)
		posGpsID, err := outletQ.GetEnabledPosGpsIDByOutletID(ctx, session.MerchantOutletID)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return decisionuc.PurchaseContext{}, validationError(
					"REQUIRED",
					"external_pos_gps_id",
					"error.pos_gps_id_required",
				)
			}

			return decisionuc.PurchaseContext{}, fmt.Errorf("%s: resolve pos gps: %w", op, err)
		}

		return decisionuc.PurchaseContext{
			Channel:          model.POSPurchaseChannel,
			ExternalPosGpsID: posGpsID,
		}, nil

	default:
		return decisionuc.PurchaseContext{}, validationError(
			"INVALID",
			"purchase_channel",
			"error.purchase_channel_invalid",
		)
	}
}

// evaluateSession creates or replays the personalized Decision for a checkout
// session and records the result on the session.
//
// decisionuc.Create owns its own transaction, so it must run outside any
// transaction this use case holds.
func (uc *UseCase) evaluateSession(
	ctx context.Context,
	session model.CheckoutSession,
) (model.CheckoutSession, Offer, error) {
	const op = "checkoutsessionuc.UseCase.evaluateSession"

	channel := session.PurchaseChannel
	if !channel.IsValid() {
		return model.CheckoutSession{}, Offer{}, invalidStoredPurchaseChannelError(op)
	}

	session, err := uc.prepareEvaluationGeneration(ctx, session)
	if err != nil {
		return model.CheckoutSession{}, Offer{}, err
	}

	generation := session.EvaluationGeneration
	if generation < 1 {
		generation = 1
	}

	if session.CustomerID == nil || session.CustomerID.IsZero() {
		return model.CheckoutSession{}, Offer{}, cerr.InternalError(fmt.Errorf(
			"%s: session has no bound customer",
			op,
		))
	}

	if session.SelectedCreditKind == "" || !session.SelectedCreditKind.IsValid() {
		return model.CheckoutSession{}, Offer{}, validationError(
			"REQUIRED",
			"credit_kind",
			"error.credit_kind_required",
		)
	}

	var (
		externalSubjectID model.ExternalSubjectID
		purchaseContext   decisionuc.PurchaseContext
	)
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		customerProfileQ := uc.customerProfile.Conn(conn)
		profile, profileErr := customerProfileQ.GetByID(ctx, *session.CustomerID)
		if profileErr != nil {
			return profileErr
		}

		externalSubjectID = profile.ExternalSubjectID

		outletQ := uc.merchantOutlet.Conn(conn)
		outlet, outletErr := outletQ.GetByID(ctx, session.MerchantOutletID)
		if outletErr != nil {
			return outletErr
		}

		built, buildErr := uc.purchaseContextForSession(ctx, conn, session, outlet, channel)
		if buildErr != nil {
			return buildErr
		}

		purchaseContext = built
		return nil
	})
	if err != nil {
		return model.CheckoutSession{}, Offer{}, err
	}

	if externalSubjectID.IsZero() {
		return model.CheckoutSession{}, Offer{}, cerr.InternalError(fmt.Errorf(
			"%s: customer profile missing external_subject_id",
			op,
		))
	}

	output, err := uc.decision.Create(ctx, decisionuc.CreateInput{
		CheckoutKey: checkoutSessionDecisionKey(
			session.ID,
			generation,
		),
		ExternalSubjectID:    externalSubjectID,
		PurchaseContext:      purchaseContext,
		RequestedAmountMinor: session.RequestedAmountMinor,
		Currency:             session.Currency,
		CreditKind:           session.SelectedCreditKind,
	})
	if err != nil {
		if errors.Is(err, policymanagementuc.ErrNoEligibleCheckoutFinancingPlan) {
			// No plan was bound, so there is no governed Decision to link.
			// Leave the checkout open for an explicit selection of another kind.
			return session, deniedOffer([]string{model.MerchantCreditKindNotEnabledDecisionReason}), nil
		}

		return model.CheckoutSession{}, Offer{}, err
	}

	selectedPolicy, policyErr := uc.managedRuntime.ReadCheckoutForDecision(ctx, uc.pool, uc.checkoutPolicies, output.Decision)
	if policyErr != nil {
		return model.CheckoutSession{}, Offer{}, fmt.Errorf(
			"%s: resolve decision policy: %w", op, policyErr,
		)
	}

	offer, offerErr := offerFromDecision(output, selectedPolicy.Terms())
	if offerErr != nil {
		return model.CheckoutSession{}, Offer{}, offerErr
	}

	status := model.OpenCheckoutSessionStatus
	eventType := ""

	// Product-scoped denials keep the checkout open so the customer can select
	// another eligible financing product on the same merchant order. Session-
	// terminal denials (collections default, identity/merchant structural
	// rejection) still move to unavailable.
	if offer.Outcome == DeniedOfferOutcome &&
		isSessionTerminalDecisionDenial(output.Decision.ReasonCodes) {
		status = model.UnavailableCheckoutSessionStatus
		eventType = checkoutlifecycle.EventTypeUnavailable
	}

	updated, err := uc.recordEvaluation(
		ctx,
		session.ID,
		generation,
		output.Decision.ID,
		status,
		eventType,
	)
	if err != nil {
		return model.CheckoutSession{}, Offer{}, err
	}

	// Durable CheckoutSession state wins over this caller's local Decision
	// projection. A concurrent denied evaluation may already have terminalized
	// the session while this caller still holds an approved CreateOutput.
	if updated.Status == model.UnavailableCheckoutSessionStatus {
		if offer.Outcome == DeniedOfferOutcome {
			return updated, terminalDeniedOffer(offer.Reason), nil
		}

		return updated, terminalDeniedOffer(nil), nil
	}

	return updated, offer, nil
}

// isSessionTerminalDecisionDenial reports whether a denied Decision should
// invalidate the entire checkout rather than only the selected credit product.
func isSessionTerminalDecisionDenial(reasonCodes []string) bool {
	if len(reasonCodes) == 0 {
		// Fail closed: unknown denial reasons terminalize the session.
		return true
	}

	for _, code := range reasonCodes {
		switch code {
		case model.CreditLimitMissingDecisionReason,
			model.MerchantCreditKindNotEnabledDecisionReason,
			model.MonthlyPreviousCycleUnpaidDecisionReason,
			model.NoAvailableCreditDecisionReason,
			model.CreditLimitNotActiveDecisionReason,
			model.CreditLimitExpiredDecisionReason,
			model.RequestedAmountExceedsMerchantLimitDecisionReason,
			model.RequestedAmountExceedsSupportedRangeDecisionReason,
			model.InstallmentCountNotSupportedDecisionReason,
			model.FinancedAmountTooSmallForInstallmentCountDecisionReason:
			// Product or capacity scoped to the selected credit_kind / offer.
			continue

		case model.CollectionsDefaultBlocksNewCreditDecisionReason,
			model.CreditScopePurchaseBlockedDecisionReason,
			model.CollectionsGracePeriodExceededDecisionReason,
			model.CustomerProfileNotActiveDecisionReason,
			model.MerchantProfileNotActiveDecisionReason,
			model.MerchantOutletRequiredDecisionReason,
			model.MerchantOutletNotActiveDecisionReason,
			model.MerchantOutletDoesNotBelongToMerchantDecisionReason,
			model.CurrencyNotSupportedDecisionReason,
			model.MerchantAmountCurrencyMismatchDecisionReason,
			model.JurisdictionMismatchDecisionReason:
			// These denials apply independently of the selected product.
			return true

		default:
			// Unknown reason codes are session-terminal until explicitly reviewed.
			return true
		}
	}

	return false
}

// prepareEvaluationGeneration bumps the generation when the currently linked
// Decision has expired so the next Create uses a fresh CheckoutKey.
//
// Once a Contract is linked, the accepted Decision is immutable: expiry of the
// original offer must not clear decision_id or start a new evaluation.
func (uc *UseCase) prepareEvaluationGeneration(
	ctx context.Context,
	session model.CheckoutSession,
) (model.CheckoutSession, error) {
	if session.DecisionID == nil || session.DecisionID.IsZero() {
		return session, nil
	}

	if session.ContractID != nil && !session.ContractID.IsZero() {
		return session, nil
	}

	var decision model.Decision

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			decisionQ := uc.decisionRepo.Conn(conn)

			found, findErr := decisionQ.GetByID(ctx, *session.DecisionID)
			if findErr != nil {
				return findErr
			}

			decision = found

			return nil
		},
	)
	if err != nil {
		return model.CheckoutSession{}, err
	}

	now := uc.clock.Now().UTC()
	if decision.ExpiresAt == nil || decision.ExpiresAt.After(now) {
		return session, nil
	}

	return uc.bumpEvaluationGenerationCAS(ctx, session)
}

func checkoutSessionDecisionKey(id model.CheckoutSessionID, generation int) string {
	return checkoutSessionDecisionKeyPrefix + id.String() + ":g" + strconv.Itoa(generation)
}

func (uc *UseCase) recordEvaluation(
	ctx context.Context,
	id model.CheckoutSessionID,
	expectedGeneration int,
	decisionID model.DecisionID,
	status model.CheckoutSessionStatus,
	eventType string,
) (model.CheckoutSession, error) {
	var (
		session model.CheckoutSession
		expired bool
	)

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(
				ctx,
				func(ctx context.Context, tx repo.Tx) error {
					sessionQ := uc.checkoutSession.Tx(tx)

					locked, lockErr := sessionQ.LockByID(ctx, id)
					if lockErr != nil {
						return lockErr
					}

					now := uc.clock.Now().UTC()

					if locked.Status == model.UnavailableCheckoutSessionStatus {
						session = locked
						return nil
					}

					if locked.Status == model.OpenCheckoutSessionStatus &&
						locked.ContractID == nil &&
						locked.IsExpiredAt(now) {
						transitioned, statusErr := uc.transitionToExpired(ctx, tx, locked, now)
						if statusErr != nil {
							return statusErr
						}

						session = transitioned
						expired = true
						return nil
					}

					if !locked.Status.AllowsCustomerContinuation() {
						return checkoutSessionNotContinuableError(
							fmt.Errorf(
								"checkoutsessionuc.UseCase.recordEvaluation: checkout session status is %q",
								locked.Status,
							),
						)
					}

					if locked.EvaluationGeneration != expectedGeneration {
						return cerr.Conflict(fmt.Errorf("checkout evaluation was superseded before decision linkage"))
					}

					if locked.PurchaseChannel == model.PaymentLinkPurchaseChannel {
						if err := uc.requirePaymentLinkSourceTx(ctx, tx, locked); err != nil {
							return err
						}

						now = uc.clock.Now().UTC()
						if locked.IsExpiredAt(now) {
							return checkoutSessionExpiredError()
						}
					}

					linked, linkErr := sessionQ.LinkDecision(
						ctx,
						locked.ID,
						decisionID,
						expectedGeneration,
						now,
					)
					if linkErr != nil {
						return linkErr
					}

					updated := linked
					statusChanged := false

					if linked.Status != status {
						if transitionErr := linked.Status.ValidateTransitionTo(status); transitionErr != nil {
							return cerr.InternalError(transitionErr)
						}

						statusUpdated, statusErr := sessionQ.UpdateStatus(ctx, linked.ID, status, now)
						if statusErr != nil {
							return statusErr
						}

						updated = statusUpdated
						statusChanged = true
					}

					if eventType != "" && statusChanged {
						if enqueueErr := uc.lifecycle.Enqueue(
							ctx,
							tx,
							updated,
							eventType,
							now,
						); enqueueErr != nil {
							return enqueueErr
						}
					}

					session = updated
					return nil
				},
			)
		},
	)
	if err != nil {
		return model.CheckoutSession{}, err
	}

	if expired {
		return model.CheckoutSession{}, checkoutSessionExpiredError()
	}

	return session, nil
}

// offerFromDecision projects merchant-safe offer economics from a Decision.
//
// Internal reason codes never cross the transport boundary. A denied Partner
// or Hosted checkout normally reports only that financing is unavailable. Capacity
// shortfalls (NO_AVAILABLE_CREDIT) additionally keep AvailableCreditMinor so Partner
// on_create SelectCreditKind can show the customer why financing was refused.
func offerFromDecision(output decisionuc.CreateOutput, terms checkout.Terms) (Offer, error) {
	outcome := offerOutcome(output.Decision.Outcome)
	if outcome == DeniedOfferOutcome {
		offer := deniedOffer(output.Decision.ReasonCodes)
		if shouldExposeAvailableCreditOnDenial(output.Decision.ReasonCodes) {
			offer.AvailableCreditMinor = output.AvailableCreditMinor
			offer.ExposeAvailableCredit = true
		}

		return offer, nil
	}

	offer := Offer{
		Outcome:                        outcome,
		AvailableCreditMinor:           output.AvailableCreditMinor,
		RequestedAmountMinor:           output.RequestedAmountMinor,
		ApprovedFinancedAmountMinor:    output.ApprovedFinancedAmountMinor,
		RequiredDownPaymentAmountMinor: output.UpfrontAmountMinor,
		Currency:                       output.Currency,
		OfferExpiresAt:                 output.ExpiresAt,
		CheckoutAction:                 output.CheckoutAction,
		Installments:                   []OfferInstallment{},
	}

	attachOfferFinancingIdentity(&offer, terms)

	if output.InstallmentOffer == nil {
		return offer, nil
	}

	schedule := output.InstallmentOffer
	offer.InstallmentCount = schedule.InstallmentCount
	offer.PayableNowAmountMinor = schedule.PayableNowAmountMinor
	offer.TotalPayableAmountMinor = schedule.TotalPayableAmountMinor

	if err := attachOfferSchedule(&offer, schedule.Installments); err != nil {
		return Offer{}, err
	}

	return offer, nil
}

func attachOfferSchedule(offer *Offer, installments []model.Installment) error {
	const op = "checkoutsessionuc.attachOfferSchedule"

	offer.Installments = make([]OfferInstallment, 0, len(installments))
	for _, row := range installments {
		fee, err := model.AddAmountMinor(offer.CustomerFinancingFeeAmountMinor, row.BaseFeeAmountMinor)
		if err != nil {
			return fmt.Errorf("%s: sum installment financing fees: %w", op, err)
		}

		offer.CustomerFinancingFeeAmountMinor = fee
		offer.Installments = append(offer.Installments, OfferInstallment{
			InstallmentOrder:     row.InstallmentOrder,
			DueAt:                row.DueAt,
			PrincipalAmountMinor: row.PrincipalAmountMinor,
			BaseFeeAmountMinor:   row.BaseFeeAmountMinor,
			TotalAmountMinor:     row.TotalAmountMinor,
		})
	}

	return nil
}

func deniedOffer(reasonCodes []string) Offer {
	return Offer{Outcome: DeniedOfferOutcome, Reason: checkoutOfferDenialReason(reasonCodes)}
}

func terminalDeniedOffer(reason *CreditKindPreviewReason) Offer {
	if reason == nil {
		reason = checkoutPreviewDenial(nil)
	}

	return Offer{Outcome: DeniedOfferOutcome, Reason: reason}
}

func checkoutOfferDenialReason(reasonCodes []string) *CreditKindPreviewReason {
	if len(reasonCodes) != 1 {
		return checkoutPreviewDenial(nil)
	}

	switch reasonCodes[0] {
	case model.MerchantCreditKindNotEnabledDecisionReason:
		return &CreditKindPreviewReason{Code: "CREDIT_KIND_DISABLED", MessageKey: "error.credit_kind_not_enabled"}

	case model.MonthlyPreviousCycleUnpaidDecisionReason:
		return &CreditKindPreviewReason{
			Code:       model.MonthlyPreviousCycleUnpaidDecisionReason,
			MessageKey: "error.monthly_previous_cycle_unpaid",
		}

	case model.RequestedAmountExceedsMerchantLimitDecisionReason:
		return &CreditKindPreviewReason{
			Code:       model.RequestedAmountExceedsMerchantLimitDecisionReason,
			MessageKey: "error.checkout_merchant_purchase_limit_exceeded",
		}

	case model.RequestedAmountExceedsSupportedRangeDecisionReason:
		return &CreditKindPreviewReason{
			Code:       model.RequestedAmountExceedsSupportedRangeDecisionReason,
			MessageKey: "error.requested_amount_exceeds_supported_range",
		}

	case model.InstallmentCountNotSupportedDecisionReason:
		return &CreditKindPreviewReason{
			Code:       model.InstallmentCountNotSupportedDecisionReason,
			MessageKey: "error.checkout_installment_schedule_unavailable",
		}

	case model.FinancedAmountTooSmallForInstallmentCountDecisionReason:
		return &CreditKindPreviewReason{
			Code:       model.FinancedAmountTooSmallForInstallmentCountDecisionReason,
			MessageKey: "error.checkout_amount_too_small_for_schedule",
		}

	default:
		return checkoutPreviewDenial(reasonCodes)
	}
}

func attachOfferFinancingIdentity(offer *Offer, terms checkout.Terms) {
	offer.CreditKind = model.EffectiveCreditKind(terms.CreditKind)
	offer.FinancingPlan = terms.FinancingPlan
}

// offerOutcome maps persisted decision outcomes onto the two-value checkout
// contract. Conditional (partial financing) approvals are approvals.
func offerOutcome(outcome model.DecisionOutcome) OfferOutcome {
	switch outcome {
	case model.ApprovedDecisionOutcome, model.ConditionalDecisionOutcome:
		return ApprovedOfferOutcome

	default:
		return DeniedOfferOutcome
	}
}

// shouldExposeAvailableCreditOnDenial reports whether a denied Decision may
// surface evaluation-time available credit to Partner clients.
//
// Only capacity shortfalls qualify. Policy/eligibility denials stay opaque even
// when the customer still has a positive balance.
func shouldExposeAvailableCreditOnDenial(reasonCodes []string) bool {
	for _, code := range reasonCodes {
		if code == model.NoAvailableCreditDecisionReason {
			return true
		}
	}

	return false
}

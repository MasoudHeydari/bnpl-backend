package contractuc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func contractHasFinancialCheckoutPaymentSession(contractRow model.Contract) bool {
	return model.ContractHasFinancialCheckoutPaymentSession(contractRow)
}

func paymentAttemptHasFinancialCheckoutSession(attempt model.PaymentAttempt) bool {
	return model.PaymentAttemptHasFinancialCheckoutSession(attempt)
}

func checkoutContractSessionMatchesAttempt(contractRow model.Contract, attempt model.PaymentAttempt) bool {
	return model.CheckoutContractSessionMatchesAttempt(contractRow, attempt)
}

func checkoutPaymentOutputFromContract(contractRow model.Contract) CheckoutPaymentOutput {
	output := CheckoutPaymentOutput{
		ReusedIdempotentResult: contractRow.FinancialPaymentReusedIdempotentResult,
	}

	if contractRow.FinancialInvoiceID != nil {
		output.InvoiceID = *contractRow.FinancialInvoiceID
	}

	if contractRow.FinancialPaymentIntentID != nil {
		output.PaymentIntentID = *contractRow.FinancialPaymentIntentID
	}

	if contractRow.FinancialPaymentAttemptID != nil {
		output.PaymentAttemptID = *contractRow.FinancialPaymentAttemptID
	}

	if contractRow.FinancialPaymentSessionID != nil {
		output.PaymentSessionID = *contractRow.FinancialPaymentSessionID
	}

	if contractRow.FinancialPaymentLink != nil {
		output.PaymentLink = *contractRow.FinancialPaymentLink
	}

	// Customer-visible window is EffectivePaymentDeadline. Durable FC metadata
	// on the Contract row is not rewritten.
	if contractRow.FinancialPaymentExpiresAt != nil {
		output.ExpiresAt = contractRow.EffectivePaymentDeadline().UTC().Format(time.RFC3339)
	}

	return output
}

func checkoutPaymentOutputFromResult(
	result extcheckoutpayment.CreateCheckoutPaymentResult,
	fallbackExpiresAt time.Time,
	contractExpiresAt time.Time,
) CheckoutPaymentOutput {
	expiresAt := fallbackExpiresAt.UTC()
	if !result.ExpiresAt.IsZero() {
		expiresAt = result.ExpiresAt.UTC()
	}

	// Present the BNPL business window (min of Contract.ExpiresAt and FC expiry)
	// without mutating the authoritative FC expires_at stored separately.
	customerVisible := contractExpiresAt.UTC()
	if !expiresAt.IsZero() && expiresAt.Before(customerVisible) {
		customerVisible = expiresAt
	}

	return CheckoutPaymentOutput{
		InvoiceID:              strings.TrimSpace(result.InvoiceID),
		PaymentIntentID:        strings.TrimSpace(result.PaymentIntentID),
		PaymentAttemptID:       strings.TrimSpace(result.PaymentAttemptID),
		PaymentSessionID:       strings.TrimSpace(result.PaymentSessionID),
		PaymentLink:            strings.TrimSpace(result.PaymentLink),
		ExpiresAt:              customerVisible.Format(time.RFC3339),
		ReusedIdempotentResult: result.ReusedIdempotentResult,
	}
}

func checkoutPaymentIdempotencyKeyPrefix(contractID model.ContractID) string {
	return fmt.Sprintf("bnpl:contract:%s:checkout-payment", contractID)
}

func checkoutPaymentIdempotencyKey(contractID model.ContractID, retryIDs ...uuid.UUID) string {
	prefix := checkoutPaymentIdempotencyKeyPrefix(contractID)
	if len(retryIDs) == 0 || retryIDs[0] == uuid.Nil {
		return prefix
	}

	return fmt.Sprintf("%s:%s", prefix, retryIDs[0])
}

func isCheckoutPaymentIdempotencyKey(contractID model.ContractID, value string) bool {
	prefix := checkoutPaymentIdempotencyKeyPrefix(contractID)
	if value == prefix {
		return true
	}

	return isCheckoutPaymentRetryIdempotencyKey(contractID, value)
}

func isCheckoutPaymentRetryIdempotencyKey(contractID model.ContractID, value string) bool {
	prefix := checkoutPaymentIdempotencyKeyPrefix(contractID)
	suffix := strings.TrimPrefix(value, prefix+":")
	if suffix == value {
		return false
	}

	retryID, err := uuid.Parse(suffix)
	return err == nil && retryID != uuid.Nil
}

func checkoutPaymentRequestFingerprint(input CreateContractInput, contractRow model.Contract) string {
	// Local BNPL fingerprint for PaymentAttempt durability. Financial Core owns
	// its own request fingerprint and must not receive this value on the wire.
	raw := fmt.Sprintf(
		"contract:%s:amount:%d:currency:%s:customer:%s:merchant:%s:expires:%s:provider:%s",
		contractRow.ID,
		contractRow.PayableNowAmountMinor,
		contractRow.Currency,
		contractRow.CustomerID,
		contractRow.MerchantProfileID,
		contractRow.ExpiresAt.UTC().Format(time.RFC3339Nano),
		strings.TrimSpace(input.ProviderCode),
	)

	sum := sha256.Sum256([]byte(raw))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func financialSourceVersion() *int64 {
	v := int64(1)
	return &v
}

func (uc *UseCase) buildCheckoutPaymentInputFromAttempt(
	contractRow model.Contract,
	attempt model.PaymentAttempt,
	externalCustomerID model.ExternalCustomerID,
	payeeType string,
	payeeID string,
) (extcheckoutpayment.CreateCheckoutPaymentInput, error) {
	const op = "contractuc.UseCase.buildCheckoutPaymentInputFromAttempt"

	if err := model.ValidatePositiveAmountMinor(contractRow.PayableNowAmountMinor); err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentInput{}, cerr.InternalError(fmt.Errorf("%s: checkout payable amount: %w", op, err))
	}

	if attempt.SuccessReturnURL == nil || attempt.FailureReturnURL == nil || attempt.CancelReturnURL == nil {
		return extcheckoutpayment.CreateCheckoutPaymentInput{}, cerr.InternalError(fmt.Errorf("%s: checkout payment attempt return url is incomplete", op))
	}

	collectionObligationID := optionalStringValue(attempt.FinancialCollectionObligationID)
	if collectionObligationID == "" {
		return extcheckoutpayment.CreateCheckoutPaymentInput{}, cerr.InternalError(
			fmt.Errorf("%s: collection obligation target is required before checkout payment", op),
		)
	}

	if strings.TrimSpace(externalCustomerID.String()) == "" {
		return extcheckoutpayment.CreateCheckoutPaymentInput{}, cerr.InternalError(
			fmt.Errorf("%s: customer reference id is required", op),
		)
	}

	if strings.TrimSpace(payeeType) == "" {
		return extcheckoutpayment.CreateCheckoutPaymentInput{}, cerr.InternalError(
			fmt.Errorf("%s: prepare payment recipient is required before checkout payment", op),
		)
	}

	providerCode := uc.checkoutProviderCode
	if attempt.ProviderCode != nil && strings.TrimSpace(*attempt.ProviderCode) != "" {
		providerCode = strings.TrimSpace(*attempt.ProviderCode)
	}

	amountMinor, err := model.AmountMinorInt64(contractRow.PayableNowAmountMinor)
	if err != nil {
		return extcheckoutpayment.CreateCheckoutPaymentInput{}, cerr.InternalError(fmt.Errorf("%s: checkout payable amount: %w", op, err))
	}

	return extcheckoutpayment.CreateCheckoutPaymentInput{
		IdempotencyKey: attempt.IdempotencyKey,

		SourceType:    financialSourceType,
		SourceID:      contractRow.ID.String(),
		SourceVersion: financialSourceVersion(),

		PayerType: financialPayerType,
		PayerID:   externalCustomerID.String(),
		PayeeType: payeeType,
		PayeeID:   payeeID,

		AmountMinor: amountMinor,
		Currency:    string(contractRow.Currency),

		ProviderCode:           providerCode,
		ProviderCodeFrozen:     true,
		CollectionObligationID: collectionObligationID,

		SuccessReturnURL: strings.TrimSpace(*attempt.SuccessReturnURL),
		FailureReturnURL: strings.TrimSpace(*attempt.FailureReturnURL),
		CancelReturnURL:  strings.TrimSpace(*attempt.CancelReturnURL),

		Description: fmt.Sprintf("BNPL checkout contract %s", contractRow.ID),
		ExpiresAt:   contractRow.ExpiresAt.UTC(),
	}, nil
}

func checkoutActivationCollectionAmount(attempt model.PaymentAttempt) (uint64, error) {
	const op = "contractuc.checkoutActivationCollectionAmount"

	for _, item := range attempt.Items {
		switch item.ItemType {
		case model.PrincipalPaymentAttemptItemType, model.UpfrontPaymentAttemptItemType, model.ChargePaymentAttemptItemType:
		default:
			return 0, cerr.InternalError(fmt.Errorf("%s: unsupported item type", op))
		}
	}
	total, ok := model.PayableAmountFromItems(attempt.Items)
	if !ok || total == 0 {
		return 0, cerr.InternalError(fmt.Errorf("%s: invalid aggregate activation cash", op))
	}

	return total, nil
}

func (uc *UseCase) loadCheckoutFinancialParties(
	ctx context.Context,
	contractRow model.Contract,
) (model.CustomerProfile, model.MerchantProfile, error) {
	const op = "contractuc.UseCase.loadCheckoutFinancialParties"

	var customer model.CustomerProfile
	var merchant model.MerchantProfile

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var err error
		customerProfileQ := uc.customerProfile.Conn(conn)
		customer, err = customerProfileQ.GetByID(ctx, contractRow.CustomerID)
		if err != nil {
			return err
		}

		merchantProfileQ := uc.merchantProfile.Conn(conn)
		merchant, err = merchantProfileQ.GetByID(ctx, contractRow.MerchantProfileID)
		return err
	})
	if err != nil {
		return model.CustomerProfile{}, model.MerchantProfile{}, err
	}

	if customer.ExternalCustomerID.IsZero() || merchant.ExternalMerchantID.IsZero() {
		return model.CustomerProfile{}, model.MerchantProfile{}, cerr.InternalError(
			fmt.Errorf("%s: checkout financial party identity is missing", op),
		)
	}

	return customer, merchant, nil
}

func (uc *UseCase) ensureCheckoutCollectionObligation(
	ctx context.Context,
	contractRow model.Contract,
	attempt model.PaymentAttempt,
	customer model.CustomerProfile,
	merchant model.MerchantProfile,
) (model.PaymentAttempt, extcheckoutpayment.PrepareCollectionObligationResult, error) {
	const op = "contractuc.UseCase.ensureCheckoutCollectionObligation"

	amount, err := checkoutActivationCollectionAmount(attempt)
	if err != nil {
		return model.PaymentAttempt{}, extcheckoutpayment.PrepareCollectionObligationResult{}, err
	}

	if amount != contractRow.PayableNowAmountMinor {
		return model.PaymentAttempt{}, extcheckoutpayment.PrepareCollectionObligationResult{}, cerr.InternalError(fmt.Errorf(
			"%s: checkout payable amount must equal the immutable aggregate for FC activation",
			op,
		))
	}

	amountMinor, err := model.AmountMinorInt64(amount)
	if err != nil {
		return model.PaymentAttempt{}, extcheckoutpayment.PrepareCollectionObligationResult{}, cerr.InternalError(
			fmt.Errorf("%s: checkout activation amount: %w", op, err),
		)
	}

	// Always Prepare before CreateCheckoutPayment so payment_recipient_* is taken
	// from Financial Core. Prepare is idempotent for the same source; when the
	// attempt already stores an obligation id, it must match the Prepare result.
	prepareInput := extcheckoutpayment.PrepareCollectionObligationInput{
		SourceType:         financialSourceType,
		SourceID:           contractRow.ID.String(),
		SourceVersion:      financialSourceVersion(),
		ExternalMerchantID: merchant.ExternalMerchantID.String(),
		ExternalCustomerID: customer.ExternalCustomerID.String(),
		Currency:           string(contractRow.Currency),
		AmountMinor:        amountMinor,
		Application:        extcheckoutpayment.PreRecognitionCashCollectionApplication,
		Description:        fmt.Sprintf("BNPL checkout contract %s activation collection", contractRow.ID),
		DueAt:              contractRow.ExpiresAt.UTC(),
	}
	result, err := uc.prepareCheckoutCollectionObligation(ctx, contractRow, attempt, prepareInput)
	if err != nil {
		return model.PaymentAttempt{}, extcheckoutpayment.PrepareCollectionObligationResult{}, err
	}

	obligationID := strings.TrimSpace(result.CollectionObligationID)
	if obligationID == "" || len(obligationID) > maxFinancialIdentifierLength ||
		result.OutstandingAmountMinor != amountMinor || result.Currency != string(contractRow.Currency) {
		return model.PaymentAttempt{}, extcheckoutpayment.PrepareCollectionObligationResult{}, financialCoreCheckoutPaymentUnavailableError(
			fmt.Errorf("%s: financial core returned invalid collection obligation", op),
		)
	}

	if _, _, err := extcheckoutpayment.CheckoutPayeeFromPrepare(result); err != nil {
		return model.PaymentAttempt{}, extcheckoutpayment.PrepareCollectionObligationResult{}, financialCoreCheckoutPaymentUnavailableError(
			fmt.Errorf("%s: %w", op, err),
		)
	}

	existingObligationID := strings.TrimSpace(optionalStringValue(attempt.FinancialCollectionObligationID))
	if existingObligationID != "" {
		if existingObligationID != obligationID {
			return model.PaymentAttempt{}, extcheckoutpayment.PrepareCollectionObligationResult{}, checkoutPaymentSessionConflictError(
				"error.financial_core_conflicting_collection_obligation",
				nil,
				fmt.Errorf("%s: financial core returned conflicting collection obligation id", op),
			)
		}

		return attempt, result, nil
	}

	var saved model.PaymentAttempt
	now := uc.clock.Now().UTC()
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := uc.paymentAttempt.Tx(tx)
			locked, lockErr := q.LockByIDWithItems(ctx, attempt.ID)
			if lockErr != nil {
				return lockErr
			}

			if locked.FinancialCollectionObligationID != nil && strings.TrimSpace(*locked.FinancialCollectionObligationID) != "" {
				if strings.TrimSpace(*locked.FinancialCollectionObligationID) != obligationID {
					return checkoutPaymentSessionConflictError(
						"error.financial_core_conflicting_collection_obligation",
						nil,
						fmt.Errorf("%s: financial core returned conflicting collection obligation id", op),
					)
				}

				saved = locked
				return nil
			}

			saved, lockErr = q.BindCollectionObligationIfAbsent(ctx, locked.ID, obligationID, now)
			return lockErr
		})
	})
	if err != nil {
		return model.PaymentAttempt{}, extcheckoutpayment.PrepareCollectionObligationResult{}, err
	}

	return saved, result, nil
}

func (uc *UseCase) validateCheckoutPaymentResult(
	result extcheckoutpayment.CreateCheckoutPaymentResult,
	contractRow model.Contract,
	now time.Time,
) error {
	const op = "contractuc.UseCase.validateCheckoutPaymentResult"

	expectedAmountMinor, err := model.AmountMinorInt64(contractRow.PayableNowAmountMinor)
	if err != nil {
		return financialCoreCheckoutPaymentUnavailableError(fmt.Errorf("%s: checkout payable amount: %w", op, err))
	}

	if !contractRow.ExpiresAt.After(now) {
		return financialCoreCheckoutPaymentUnavailableError(
			errors.New("contract checkout payment expiry is invalid"),
		)
	}

	// Contract.ExpiresAt is the BNPL-requested CreateCheckoutPayment deadline.
	// An FC expiry later than that request is a soft warning, not a hard reject.
	err = extcheckoutpayment.ValidateRequiresActionCreateResult(
		result,
		extcheckoutpayment.RequiresActionCreateResultCheck{
			ExpectedAmountMinor: expectedAmountMinor,
			ExpectedCurrency:    string(contractRow.Currency),
			Now:                 now,
			MaxIdentifierLength: maxFinancialIdentifierLength,
			MaxPaymentURLLength: maxReturnURLLength,
		},
	)
	if err != nil {
		if errors.Is(err, extcheckoutpayment.ErrAmountCurrencyMismatch) {
			return financialCoreCheckoutPaymentConflictError(err)
		}

		return financialCoreCheckoutPaymentUnavailableError(err)
	}

	requestedExpiresAt := contractRow.ExpiresAt.UTC()
	extcheckoutpayment.WarnIfExpiresAtLaterThanRequested(
		uc.logger,
		requestedExpiresAt,
		result.ExpiresAt.UTC(),
		"contract_id", contractRow.ID.String(),
		"source_id", contractRow.ID.String(),
		"payment_operation_type", string(model.CheckoutFirstInstallmentFinancialCorePaymentPurpose),
	)

	return nil
}

func validateExternalPaymentURL(raw string) error {
	return extcheckoutpayment.ValidatePaymentRedirectURL(raw, maxReturnURLLength)
}

func validateConcurrentCheckoutPaymentSession(
	contractRow model.Contract,
	result extcheckoutpayment.CreateCheckoutPaymentResult,
	expiresAt time.Time,
	attempts ...model.PaymentAttempt,
) error {
	const op = "contractuc.validateConcurrentCheckoutPaymentSession"

	// Compare authoritative FC session fields, not customer-visible EffectivePaymentDeadline
	// presentation. Two FC sessions that both exceed Contract.ExpiresAt can still diverge.
	// PaymentLink is immutable for one PaymentSession; a different link is conflict.
	incomingExpires := expiresAt.UTC()
	if !result.ExpiresAt.IsZero() {
		incomingExpires = result.ExpiresAt.UTC()
	}

	storedInvoice := strings.TrimSpace(optionalStringValue(contractRow.FinancialInvoiceID))
	storedIntent := strings.TrimSpace(optionalStringValue(contractRow.FinancialPaymentIntentID))
	storedAttemptID := strings.TrimSpace(optionalStringValue(contractRow.FinancialPaymentAttemptID))
	storedSession := strings.TrimSpace(optionalStringValue(contractRow.FinancialPaymentSessionID))
	storedLink := strings.TrimSpace(optionalStringValue(contractRow.FinancialPaymentLink))

	if storedInvoice != strings.TrimSpace(result.InvoiceID) ||
		storedIntent != strings.TrimSpace(result.PaymentIntentID) ||
		storedAttemptID != strings.TrimSpace(result.PaymentAttemptID) ||
		storedSession != strings.TrimSpace(result.PaymentSessionID) ||
		storedLink != strings.TrimSpace(result.PaymentLink) ||
		contractRow.FinancialPaymentExpiresAt == nil ||
		!contractRow.FinancialPaymentExpiresAt.UTC().Equal(incomingExpires) {
		return checkoutPaymentSessionConflictError(
			"error.checkout_payment_session_financial_core_conflict",
			nil,
			fmt.Errorf("%s: financial core returned a conflicting checkout payment session for contract %s", op, contractRow.ID),
		)
	}

	if len(attempts) > 0 {
		attempt := attempts[0]
		paymentIntentID := strings.TrimSpace(result.PaymentIntentID)
		paymentSessionID := strings.TrimSpace(result.PaymentSessionID)
		if attempt.FinancialPaymentIntentID == nil || *attempt.FinancialPaymentIntentID != paymentIntentID ||
			attempt.FinancialPaymentSessionID == nil || *attempt.FinancialPaymentSessionID != paymentSessionID {
			return checkoutPaymentSessionConflictError(
				"error.checkout_payment_attempt_conflicts_with_stored_contract_session",
				nil,
				fmt.Errorf("%s: checkout payment attempt conflicts with stored contract session", op),
			)
		}
	}

	return nil
}

// replayConcurrentlySubmittedCheckout only returns the original committed
// session when current contract attribution and payment deadline still agree.
func (uc *UseCase) replayConcurrentlySubmittedCheckout(
	ctx context.Context,
	contractID model.ContractID,
	attempt model.PaymentAttempt,
) (model.Contract, model.PaymentAttempt, CheckoutPaymentOutput, error) {
	const op = "contractuc.UseCase.replayConcurrentlySubmittedCheckout"

	var current model.Contract
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		contracts := uc.contract.Conn(conn)
		var err error

		current, err = contracts.GetByID(ctx, contractID)
		return err
	})
	if err != nil {
		return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, fmt.Errorf("%s: load current contract: %w", op, err)
	}

	if !checkoutContractSessionMatchesAttempt(current, attempt) {
		return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{},
			checkoutPaymentSessionConflictError("error.checkout_payment_attempt_superseded_by_newer_retry", nil, nil)
	}

	if !model.CheckoutPaymentSessionUsableAt(current, attempt, uc.clock.Now().UTC()) {
		return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{},
			checkoutPaymentSessionExpiredError(fmt.Errorf("%s: committed session is not usable", op))
	}

	return current, attempt, checkoutPaymentOutputFromContract(current), nil
}

func (uc *UseCase) ensureCheckoutPaymentSession(
	ctx context.Context,
	contractRow model.Contract,
	attempt model.PaymentAttempt,
) (model.Contract, model.PaymentAttempt, CheckoutPaymentOutput, error) {
	const op = "contractuc.UseCase.ensureCheckoutPaymentSession"

	if attempt.ClosedBySepAdmissionCommandID != nil {
		return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, cerr.Conflict(fmt.Errorf("%s: predecessor customer action was closed by SEP admission", op))
	}

	if model.CheckoutSEPAdmissionMayExist(attempt) {
		blocked, err := uc.CheckoutSepActionBlocked(ctx, nil, attempt.ID)
		if err != nil {
			return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, err
		}
		if blocked {
			return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, financialCoreCheckoutPaymentUnavailableError(fmt.Errorf("%s: SEP admission outcome requires reconciliation", op))
		}
	}

	if attempt.ReplacementSepAdmissionCommandID != nil {
		result, err := uc.recoverCheckoutSepReplacement(ctx, contractRow, attempt)
		return result.Contract, result.PaymentAttempt, result.Payment, err
	}

	// Local preparation alone cannot authorize a Point payment. Existing
	// financial work stays on its recovery path; before new dispatch, read the
	// historical confirmation from the committed checkout.
	if contractRow.PointCheckoutSessionID != nil &&
		(attempt.FinancialSessionCreateAttemptCount == 0 ||
			strings.TrimSpace(optionalStringValue(attempt.FinancialCollectionObligationID)) == "") {
		err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			_, claimErr := uc.pointEntitlementDestination(ctx, conn, contractRow)

			return claimErr
		})
		if err != nil {
			return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, err
		}
	}

	attempt, err := uc.ensureActiveCheckoutPaymentAttempt(ctx, contractRow, attempt)
	if err != nil {
		return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, err
	}

	now := uc.clock.Now().UTC()
	if checkoutContractSessionMatchesAttempt(contractRow, attempt) {
		if attempt.State == model.FailedPaymentAttemptState || attempt.State == model.CanceledPaymentAttemptState {
			return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, checkoutPaymentAttemptTerminalStateError(attempt.State)
		}

		if !contractRow.AllowsCheckoutPaymentInitiationAt(now) {
			if !contractRow.Status.AllowsCustomerPaymentContinuation() {
				return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{},
					contractStateCannotAcceptCheckoutPaymentSessionError(contractRow.Status)
			}

			return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{},
				checkoutPaymentSessionExpiredError(
					fmt.Errorf("checkout payment deadline passed at %s",
						contractRow.EffectivePaymentDeadline().UTC()),
				)
		}

		// Identity agreement does not imply the gateway link is still usable under
		// BNPL EffectivePaymentDeadline (Contract.ExpiresAt ∩ FC session expiry).
		if !model.CheckoutPaymentSessionUsableAt(contractRow, attempt, now) {
			return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{},
				checkoutPaymentSessionExpiredError(
					fmt.Errorf("stored checkout payment session past effective deadline %s",
						contractRow.EffectivePaymentDeadline().UTC()),
				)
		}

		return contractRow, attempt, checkoutPaymentOutputFromContract(contractRow), nil
	}

	if !contractRow.AllowsCheckoutPaymentInitiationAt(now) {
		if !contractRow.Status.AllowsCustomerPaymentContinuation() {
			return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{},
				contractStateCannotAcceptCheckoutPaymentSessionError(contractRow.Status)
		}

		return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{},
			checkoutPaymentSessionExpiredError(
				fmt.Errorf("checkout payment deadline passed at %s",
					contractRow.EffectivePaymentDeadline().UTC()),
			)
	}

	// A created Attempt or an inherited collection obligation does not
	// authorize a new payment key. An already-reserved, bound attempt can
	// still recover its exact FC outcome if the rollout setting changed.
	if attempt.FinancialSessionCreateAttemptCount == 0 ||
		strings.TrimSpace(optionalStringValue(attempt.FinancialCollectionObligationID)) == "" {
		if _, err := uc.merchantSettlement.QuoteActivation(ctx, contractRow); err != nil {
			return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, err
		}
	}

	attempt, request, err := uc.checkoutSessionCreateCommand(ctx, contractRow, attempt)
	if err != nil {
		return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, err
	}

	// Every customer-triggered CreateCheckoutPayment is reserved first, including
	// a retry that finds the attempt already in reconciliation_required for
	// session-creation uncertainty. An active lease or an exhausted counter
	// must not call Financial Core. Exhaustion is uncertainty, not failure.
	now = uc.clock.Now().UTC()
	syncBudgetExhausted := false
	sessionCreateInFlight := false
	sessionSubmittedConcurrently := false
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			// A Point command cannot reserve new provider work using stale
			// contract state or a deadline checked before waiting on a lock.
			var lockedPointContract model.Contract
			if contractRow.PointCheckoutSessionID != nil {
				contractQ := uc.contract.Tx(tx)
				var lockErr error
				lockedPointContract, lockErr = contractQ.LockByID(ctx, contractRow.ID)
				if lockErr != nil {
					return lockErr
				}
			}

			paymentAttemptQ := uc.paymentAttempt.Tx(tx)
			locked, lockErr := paymentAttemptQ.LockByID(ctx, attempt.ID)
			if lockErr != nil {
				return lockErr
			}

			// A concurrent request can publish this same session between the
			// first read and reservation. Do not reserve or submit again.
			if locked.State == model.SubmittedPaymentAttemptState {
				attempt = locked
				sessionSubmittedConcurrently = true

				return nil
			}

			if contractRow.PointCheckoutSessionID != nil {
				now = uc.clock.Now().UTC()
				if !lockedPointContract.AllowsCheckoutPaymentInitiationAt(now) {
					if !lockedPointContract.Status.AllowsCustomerPaymentContinuation() {
						return contractStateCannotAcceptCheckoutPaymentSessionError(lockedPointContract.Status)
					}

					return checkoutPaymentSessionExpiredError(fmt.Errorf(
						"%s: Point payment deadline passed at %s",
						op,
						lockedPointContract.EffectivePaymentDeadline().UTC(),
					))
				}
			}

			if !locked.CanReserveFinancialSessionCreate() {
				if locked.State == model.ReconciliationRequiredPaymentAttemptState {
					return checkoutPaymentAttemptReconciliationReasonCannotAcceptSessionError(
						reconciliationReasonValue(locked.ReconciliationReason),
					)
				}

				return checkoutPaymentAttemptStateCannotAcceptSessionError(locked.State)
			}

			if locked.FinancialSessionCreateLeaseActive(now) {
				attempt = locked
				sessionCreateInFlight = true
				return nil
			}

			if locked.FinancialSessionCreateAttemptCount >= model.MaxFinancialSessionCreateAttempts {
				if locked.State == model.CreatedPaymentAttemptState {
					marked, markErr := paymentAttemptQ.MarkReconciliationRequired(
						ctx,
						locked.ID,
						model.FinancialCoreStatusStillUnknownPaymentReconciliationReason,
						nil,
						nil,
						now,
					)
					if markErr != nil {
						return markErr
					}

					attempt = marked
				} else {
					attempt = locked
				}

				syncBudgetExhausted = true
				return nil
			}

			// Another process may have bound the command while this request was
			// preparing. The first committed request is the only replay body.
			if len(locked.FinancialSessionCreateRequest) != 0 {
				var decodeErr error
				request, decodeErr = decodeCheckoutSessionCreateCommand(contractRow, locked)
				if decodeErr != nil {
					return decodeErr
				}
			} else if locked.FinancialSessionCreateAttemptCount != 0 {
				return checkoutSessionCreateCommandUnavailable()
			}

			if err := validateCheckoutSessionCreateCommand(request, contractRow, locked); err != nil {
				return err
			}

			if contractRow.PointCheckoutSessionID != nil && locked.FinancialSessionCreateAttemptCount == 0 {
				if err := uc.requireNewPointFinancialDispatch(ctx, tx, lockedPointContract); err != nil {
					return err
				}
			}

			payload, marshalErr := json.Marshal(request)
			if marshalErr != nil {
				return marshalErr
			}

			reserved, reserveErr := paymentAttemptQ.ReserveCheckoutFinancialSessionCreate(
				ctx,
				locked.ID,
				payload,
				model.MaxFinancialSessionCreateAttempts,
				now,
			)
			if reserveErr != nil {
				return reserveErr
			}

			attempt = reserved
			return nil
		})
	})
	if err != nil {
		return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, err
	}

	if sessionSubmittedConcurrently {
		return uc.replayConcurrentlySubmittedCheckout(ctx, contractRow.ID, attempt)
	}

	if sessionCreateInFlight {
		return model.Contract{}, attempt, CheckoutPaymentOutput{}, checkoutPaymentSessionCreateInProgressError()
	}

	if syncBudgetExhausted {
		return model.Contract{}, attempt, CheckoutPaymentOutput{}, checkoutPaymentSessionCreateRetryBudgetExhaustedError()
	}

	// CreateCheckoutPayment is idempotent. Retries reuse the attempt idempotency
	// key and return the same immutable PaymentIntent/PaymentSession/PaymentLink.
	// When the response was lost and no payment_intent_id is stored, this same-key
	// replay is the FC recovery path. GetPaymentStatus cannot recover a missing
	// PaymentURL. reused_idempotent_result is not monetary success — terminal
	// truth comes from GetPaymentStatus. The counter above is not reset when this
	// HTTP call is retried by the client.
	uc.observer.FinancialCoreRequestStarted(ctx, contractRow.ID, attempt.ID)

	paymentResult, err := uc.checkoutPaymentClient.CreateCheckoutPayment(ctx, request)
	if err != nil {
		uc.observer.FinancialCoreFailed(ctx, contractRow.ID, attempt.ID, err)
		return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, err
	}

	return uc.persistCheckoutPaymentCreateResult(ctx, contractRow, attempt, paymentResult)
}

// persistCheckoutPaymentCreateResult attaches the exact FC session evidence
// for both ordinary Create and the explicit admitted replacement RPC.
// It never treats a create reply or an idempotent replay as monetary success.
func (uc *UseCase) persistCheckoutPaymentCreateResult(
	ctx context.Context,
	contractRow model.Contract,
	attempt model.PaymentAttempt,
	paymentResult extcheckoutpayment.CreateCheckoutPaymentResult,
) (model.Contract, model.PaymentAttempt, CheckoutPaymentOutput, error) {
	const op = "contractuc.UseCase.persistCheckoutPaymentCreateResult"

	requestNow := uc.clock.Now().UTC()
	if err := uc.validateCheckoutPaymentResult(paymentResult, contractRow, requestNow); err != nil {
		if handled, handledContract, handledAttempt, handledOut, handledErr := uc.handleNonActionableCheckoutPaymentCreateResult(
			ctx,
			contractRow,
			attempt,
			paymentResult,
			err,
			requestNow,
		); handled {
			return handledContract, handledAttempt, handledOut, handledErr
		}

		uc.observer.FinancialCoreFailed(ctx, contractRow.ID, attempt.ID, err)
		return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, err
	}

	uc.observer.FinancialCoreResponseReceived(ctx, contractRow.ID, attempt.ID)

	paymentIntentID := strings.TrimSpace(paymentResult.PaymentIntentID)
	paymentSessionID := strings.TrimSpace(paymentResult.PaymentSessionID)
	paymentAttemptID := strings.TrimSpace(paymentResult.PaymentAttemptID)
	invoiceID := strings.TrimSpace(paymentResult.InvoiceID)
	paymentLink := strings.TrimSpace(paymentResult.PaymentLink)
	expiresAt := paymentResult.ExpiresAt.UTC()
	reusedIdempotentResult := paymentResult.ReusedIdempotentResult

	var (
		savedContract             model.Contract
		savedAttempt              model.PaymentAttempt
		auditPreviousAttemptState *model.PaymentAttemptState
		postCommitErr             error
	)
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			contractQ := uc.contract.Tx(tx)
			attemptQ := uc.paymentAttempt.Tx(tx)
			outboxQ := uc.outbox.Tx(tx)

			lockedContract, lockErr := contractQ.LockByID(ctx, contractRow.ID)
			if lockErr != nil {
				return lockErr
			}

			lockedAttempt, lockErr := attemptQ.LockByIDWithItems(ctx, attempt.ID)
			if lockErr != nil {
				return lockErr
			}

			if lockedAttempt.ContractID != lockedContract.ID ||
				lockedAttempt.Purpose != model.CheckoutFirstInstallmentFinancialCorePaymentPurpose {
				return checkoutPaymentSessionConflictError(
					"error.checkout_payment_attempt_no_longer_matches_contract",
					nil,
					errors.New("checkout payment attempt no longer matches contract"),
				)
			}

			switch lockedAttempt.State {
			case model.CreatedPaymentAttemptState:
				submitted, submitErr := attemptQ.MarkSubmitted(
					ctx,
					lockedAttempt.ID,
					paymentIntentID,
					paymentSessionID,
					optionalTrimmedString(paymentLink),
					&expiresAt,
					requestNow,
					requestNow,
				)
				if submitErr != nil {
					return submitErr
				}

				savedAttempt = submitted
				previousState := lockedAttempt.State
				auditPreviousAttemptState = &previousState

			case model.SubmittedPaymentAttemptState:
				if !paymentAttemptSessionMatchesResult(lockedAttempt, paymentResult, expiresAt) {
					return checkoutPaymentSessionConflictError(
						"error.financial_core_conflicting_session_for_submitted_checkout_attempt",
						nil,
						errors.New("financial core returned conflicting session for submitted checkout attempt"),
					)
				}

				savedAttempt = lockedAttempt

			case model.ReconciliationRequiredPaymentAttemptState:
				// Both session-creation timeout and an exhausted sync budget are
				// uncertainty about the same operation. A conflicting financial
				// identity uses a different reason and must not accept a session.
				if lockedAttempt.ReconciliationReason == nil ||
					!lockedAttempt.ReconciliationReason.AllowsRecoveredPaymentSession() {
					return checkoutPaymentAttemptReconciliationReasonCannotAcceptSessionError(
						reconciliationReasonValue(lockedAttempt.ReconciliationReason),
					)
				}

				submitted, submitErr := attemptQ.MarkSubmittedFromReconciliationRequired(
					ctx,
					lockedAttempt.ID,
					paymentIntentID,
					paymentSessionID,
					optionalTrimmedString(paymentLink),
					&expiresAt,
					requestNow,
					requestNow,
					requestNow,
				)
				if submitErr != nil {
					return submitErr
				}

				savedAttempt = submitted
				previousState := lockedAttempt.State
				auditPreviousAttemptState = &previousState

			case model.SucceededPaymentAttemptState,
				model.FailedPaymentAttemptState,
				model.CanceledPaymentAttemptState:
				enriched, enrichErr := attemptQ.EnrichFinancialPaymentSessionIfAbsent(
					ctx,
					lockedAttempt.ID,
					paymentIntentID,
					paymentSessionID,
					optionalTrimmedString(paymentAttemptID),
					paymentLink,
					expiresAt,
					requestNow,
				)
				if enrichErr != nil {
					return enrichErr
				}

				savedAttempt = enriched

				if lockedAttempt.State == model.FailedPaymentAttemptState ||
					lockedAttempt.State == model.CanceledPaymentAttemptState {
					postCommitErr = checkoutPaymentAttemptTerminalStateError(lockedAttempt.State)
				}

				if lockedContract.Status != model.PaymentPendingContractStatus &&
					lockedAttempt.State != model.SucceededPaymentAttemptState {
					savedContract = lockedContract
					return nil
				}

			default:
				return checkoutPaymentAttemptStateCannotAcceptSessionError(lockedAttempt.State)
			}

			// V10 requires the selected technical attempt identity, not merely
			// the intent/session. Retain it even before a Kafka notification.
			if paymentAttemptID != "" && (savedAttempt.FinancialPaymentAttemptID == nil ||
				*savedAttempt.FinancialPaymentAttemptID != paymentAttemptID) {
				enriched, enrichErr := attemptQ.EnrichFinancialPaymentIdentityIfAbsent(
					ctx,
					savedAttempt.ID,
					paymentIntentID,
					optionalTrimmedString(paymentSessionID),
					optionalTrimmedString(paymentAttemptID),
					requestNow,
				)
				if enrichErr != nil {
					return enrichErr
				}
				savedAttempt = enriched
			}

			if auditPreviousAttemptState != nil {
				if auditErr := uc.insertAttachCheckoutPaymentSessionAuditOutbox(
					ctx,
					outboxQ,
					attachCheckoutPaymentSessionAuditFacts{
						Contract:             lockedContract,
						PaymentAttempt:       savedAttempt,
						PreviousAttemptState: *auditPreviousAttemptState,
					},
					requestNow,
				); auditErr != nil {
					return auditErr
				}
			}

			currentAttempt, currentErr := attemptQ.GetByContractIDAndPurposeWithItems(
				ctx,
				lockedContract.ID,
				model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
			)
			if currentErr != nil {
				return currentErr
			}

			if lockedAttempt.ClosedBySepAdmissionCommandID != nil || currentAttempt.ID != lockedAttempt.ID {
				savedContract = lockedContract
				if postCommitErr == nil {
					postCommitErr = checkoutPaymentSessionConflictError(
						"error.checkout_payment_attempt_superseded_by_newer_retry",
						nil,
						errors.New("checkout payment attempt was superseded by a newer retry"),
					)
				}

				return nil
			}

			if contractHasFinancialCheckoutPaymentSession(lockedContract) {
				if concurrentErr := validateConcurrentCheckoutPaymentSession(
					lockedContract,
					paymentResult,
					expiresAt,
					savedAttempt,
				); concurrentErr == nil {
					savedContract = lockedContract
					return nil
				}

				if !isCheckoutPaymentRetryIdempotencyKey(lockedContract.ID, lockedAttempt.IdempotencyKey) {
					return checkoutPaymentSessionConflictError(
						"error.checkout_payment_session_financial_core_conflict",
						nil,
						errors.New("financial core returned a conflicting checkout payment session"),
					)
				}
			}

			canRepairAppliedSession := lockedAttempt.State == model.SucceededPaymentAttemptState &&
				isContractStateCompatibleWithAppliedCheckoutPayment(lockedContract.Status)
			if lockedContract.Status != model.PaymentPendingContractStatus && !canRepairAppliedSession {
				return contractStateCannotAcceptCheckoutPaymentSessionError(lockedContract.Status)
			}

			saved, saveErr := contractQ.SaveCheckoutPaymentSession(
				ctx,
				lockedContract.ID,
				invoiceID,
				paymentIntentID,
				paymentAttemptID,
				paymentSessionID,
				paymentLink,
				expiresAt,
				reusedIdempotentResult,
				requestNow,
			)
			if saveErr != nil {
				return saveErr
			}

			savedContract = saved
			return nil
		})
	})
	if err != nil {
		return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, err
	}

	if postCommitErr != nil {
		return model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, postCommitErr
	}

	paymentOutput := checkoutPaymentOutputFromContract(savedContract)
	if paymentOutput.PaymentSessionID == "" {
		paymentOutput = checkoutPaymentOutputFromResult(paymentResult, expiresAt, savedContract.ExpiresAt)
	}

	// The payment session is committed. The customer may now pay; this is
	// payment submission, not payment success.
	if paymentOutput.PaymentLink != "" {
		uc.observer.PaymentURLObtained(ctx, contractRow.ID, savedAttempt.ID)
	}

	return savedContract, savedAttempt, paymentOutput, nil
}

// handleNonActionableCheckoutPaymentCreateResult handles CreateCheckoutPayment
// responses that are not a usable requires_action customer session.
//
// Per FC: reused_idempotent_result is not monetary success; PROCESSING is not
// failure; final status comes from GetPaymentStatus. When a payment_intent_id is
// present we bind identity and leave outcome recovery to GetPaymentStatus.
func (uc *UseCase) handleNonActionableCheckoutPaymentCreateResult(
	ctx context.Context,
	contractRow model.Contract,
	attempt model.PaymentAttempt,
	result extcheckoutpayment.CreateCheckoutPaymentResult,
	validateErr error,
	now time.Time,
) (handled bool, outContract model.Contract, outAttempt model.PaymentAttempt, out CheckoutPaymentOutput, err error) {
	if !errors.Is(validateErr, extcheckoutpayment.ErrUnsupportedPaymentStatus) {
		return false, model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, nil
	}

	paymentIntentID := strings.TrimSpace(result.PaymentIntentID)
	if paymentIntentID == "" {
		return false, model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, nil
	}

	switch result.Status {
	case extcheckoutpayment.ProcessingPaymentStatus,
		extcheckoutpayment.SucceededPaymentStatus,
		extcheckoutpayment.FailedPaymentStatus,
		extcheckoutpayment.CanceledPaymentStatus,
		extcheckoutpayment.ExpiredPaymentStatus:
		// handled below

	default:
		return false, model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, nil
	}

	var bound model.PaymentAttempt
	bindErr := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			paymentAttemptQ := uc.paymentAttempt.Tx(tx)
			locked, lockErr := paymentAttemptQ.LockByID(ctx, attempt.ID)
			if lockErr != nil {
				return lockErr
			}

			enriched, enrichErr := paymentAttemptQ.EnrichFinancialPaymentIdentityIfAbsent(
				ctx,
				locked.ID,
				paymentIntentID,
				optionalTrimmedString(strings.TrimSpace(result.PaymentSessionID)),
				optionalTrimmedString(strings.TrimSpace(result.PaymentAttemptID)),
				now,
			)
			if enrichErr != nil {
				return enrichErr
			}

			if enriched.State == model.CreatedPaymentAttemptState ||
				enriched.State == model.SubmittedPaymentAttemptState {
				marked, markErr := paymentAttemptQ.MarkReconciliationRequired(
					ctx,
					enriched.ID,
					model.PaymentResultTimeoutPaymentReconciliationReason,
					nil,
					nil,
					now,
				)
				if markErr != nil {
					bound = enriched
					return nil
				}

				bound = marked
				return nil
			}

			bound = enriched
			return nil
		})
	})
	if bindErr != nil {
		return true, model.Contract{}, model.PaymentAttempt{}, CheckoutPaymentOutput{}, bindErr
	}

	uc.observer.FinancialCoreResponseReceived(ctx, contractRow.ID, attempt.ID)

	// PROCESSING is not failure. Terminal statuses are applied by GetPaymentStatus
	// recovery — not invented from this CreateCheckoutPayment replay.
	return true, contractRow, bound, CheckoutPaymentOutput{}, checkoutPaymentSessionCreateInProgressError()
}

func paymentAttemptSessionMatchesResult(
	attempt model.PaymentAttempt,
	result extcheckoutpayment.CreateCheckoutPaymentResult,
	expiresAt time.Time,
) bool {
	paymentIntentID := strings.TrimSpace(result.PaymentIntentID)
	paymentSessionID := strings.TrimSpace(result.PaymentSessionID)
	paymentLink := strings.TrimSpace(result.PaymentLink)
	return attempt.FinancialPaymentIntentID != nil && *attempt.FinancialPaymentIntentID == paymentIntentID &&
		attempt.FinancialPaymentSessionID != nil && *attempt.FinancialPaymentSessionID == paymentSessionID &&
		attempt.PaymentURL != nil && *attempt.PaymentURL == paymentLink &&
		attempt.FinancialPaymentExpiresAt != nil && attempt.FinancialPaymentExpiresAt.Equal(expiresAt)
}

func optionalStringValue(value *string) string {
	if value == nil {
		return ""
	}

	return strings.TrimSpace(*value)
}

func reconciliationReasonValue(reason *model.PaymentReconciliationReason) model.PaymentReconciliationReason {
	if reason == nil {
		return ""
	}

	return *reason
}

// CheckoutPaymentProjection projects persisted FC session metadata without
// submitting a new payment or re-entering Contract creation. A retrying hosted
// browser must never turn an ACTIVE Contract back into a payment request.
func CheckoutPaymentProjection(contract model.Contract) CheckoutPaymentOutput {
	return checkoutPaymentOutputFromContract(contract)
}

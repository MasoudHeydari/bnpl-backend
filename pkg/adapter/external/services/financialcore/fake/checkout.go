//go:build development

package fake

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	obligationv1 "github.com/parstis/bnpl-backend/gen/proto/financial/collectionobligation/v1"
	entitlementv1 "github.com/parstis/bnpl-backend/gen/proto/financial/merchantentitlement/v1"
	paymentv1 "github.com/parstis/bnpl-backend/gen/proto/financial/payment/v1"
	checkoutgrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/checkoutpayment/grpc"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fakerules"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type obligation struct {
	receipt[checkoutpayment.PrepareCollectionObligationResult]
	merchantID string
	customerID string
	receivable *entitlement
}

type entitlement struct {
	receipt[checkoutpayment.RecordMerchantEntitlementResult]
	source                source
	merchantID            string
	customerID            string
	currency              string
	outstanding           int64
	originalPrincipal     int64
	collectedUpfront      int64
	canceled              bool
	reserved              int64
	merchantNet           int64
	settlementAllocated   int64
	settlementDestination *model.SettlementDestinationReference
	recognitionID         string
}

type checkout struct {
	receipt[checkoutpayment.CreateCheckoutPaymentResult]
	source            source
	obligationID      string
	receivable        *entitlement
	createdAt         time.Time
	completedAt       time.Time
	status            checkoutpayment.PaymentStatus
	outcome           string
	wire              *paymentv1.CreateCheckoutPaymentRequest
	sepEvidence       *SEPVerifyEvidence
	sepAdmission      *checkoutSepAdmission
	sepReplacementOf  *checkout
	accountingReceipt *checkoutpayment.ReceiptFirstAccounting
}

// PrepareCollectionObligation creates or recovers one collection obligation for the exact source.
func (c *Client) PrepareCollectionObligation(
	ctx context.Context,
	input checkoutpayment.PrepareCollectionObligationInput,
) (checkoutpayment.PrepareCollectionObligationResult, error) {
	const op = "financialcorefake.Client.PrepareCollectionObligation"

	if err := c.rpcDependencyFailure(ctx, c.config.CheckoutOutcome); err != nil {
		return checkoutpayment.PrepareCollectionObligationResult{}, err
	}

	if strings.TrimSpace(input.SourceType) == "" || strings.TrimSpace(input.SourceID) == "" ||
		input.ExternalMerchantID == "" || input.ExternalCustomerID == "" || input.Currency == "" ||
		input.AmountMinor <= 0 || input.Description == "" || input.DueAt.IsZero() {
		return checkoutpayment.PrepareCollectionObligationResult{}, invalid(op, "incomplete collection obligation")
	}

	switch input.Application {
	case checkoutpayment.PreRecognitionCashCollectionApplication:
		if !input.MerchantEntitlementID.IsZero() {
			return checkoutpayment.PrepareCollectionObligationResult{}, invalid(op, "pre-recognition cannot reference an entitlement")
		}

	case checkoutpayment.ExistingReceivableCollectionApplication:
		if input.MerchantEntitlementID.IsZero() {
			return checkoutpayment.PrepareCollectionObligationResult{}, invalid(op, "existing receivable requires an entitlement")
		}

	default:
		return checkoutpayment.PrepareCollectionObligationResult{}, invalid(op, "unsupported collection application")
	}

	input.DueAt = input.DueAt.UTC()

	digest, err := fingerprint(input)
	if err != nil {
		return checkoutpayment.PrepareCollectionObligationResult{}, err
	}

	key := sourceRef(input.SourceType, input.SourceID, input.SourceVersion)
	c.mu.Lock()
	defer c.mu.Unlock()

	if existing, ok := c.obligations[key]; ok {
		if digest != existing.digest {
			return checkoutpayment.PrepareCollectionObligationResult{}, conflict(op)
		}

		result := existing.result
		result.ReusedIdempotentResult = true

		return result, nil
	}

	if c.rules != nil {
		request, err := checkoutgrpc.CollectionObligationRequest(input)
		if err != nil {
			return checkoutpayment.PrepareCollectionObligationResult{}, err
		}

		if _, err := c.rules.Simulate(ctx, obligationv1.CollectionObligationService_PrepareCollectionObligation_FullMethodName, request); err != nil {
			return checkoutpayment.PrepareCollectionObligationResult{}, checkoutgrpc.MapFinancialCoreDependencyError(lognoop.New(), op, err)
		}
	}

	var receivable *entitlement
	if input.Application == checkoutpayment.ExistingReceivableCollectionApplication {
		ent, ok := c.entitlementsByID[input.MerchantEntitlementID.String()]
		if !ok || ent.canceled || ent.merchantID != input.ExternalMerchantID || ent.customerID != input.ExternalCustomerID ||
			ent.currency != input.Currency || ent.outstanding < input.AmountMinor {
			return checkoutpayment.PrepareCollectionObligationResult{}, precondition(op, "collection requires matching recognized receivable")
		}

		receivable = ent
	}

	result := checkoutpayment.PrepareCollectionObligationResult{
		CollectionObligationID: externalID(),
		OutstandingAmountMinor: input.AmountMinor,
		Currency:               input.Currency,
		PaymentRecipientType:   checkoutpayment.PartyPlatform,
	}
	c.obligations[key] = obligation{
		receipt:    receipt[checkoutpayment.PrepareCollectionObligationResult]{digest, result},
		merchantID: input.ExternalMerchantID,
		customerID: input.ExternalCustomerID,
		receivable: receivable,
	}
	c.obligationsByID[result.CollectionObligationID] = key

	return result, nil
}

// SetFixtureCheckoutSessionTTL configures a shorter bank session lifetime
// before issuing any checkout. It models FC returning a session deadline
// earlier than the requested commercial deadline; the immutable original
// request and exact-replay contract remain unchanged.
func (c *Client) SetFixtureCheckoutSessionTTL(ttl time.Duration) error {
	const op = "financialcorefake.Client.SetFixtureCheckoutSessionTTL"

	c.mu.Lock()
	defer c.mu.Unlock()

	if ttl <= 0 || len(c.checkouts) != 0 {
		return invalid(op, "fixture TTL must be set before checkout creation")
	}

	c.fixtureCheckoutSessionTTL = ttl
	return nil
}

// CreateCheckoutPayment starts an actionable session, without claiming cash has settled.
func (c *Client) CreateCheckoutPayment(
	ctx context.Context,
	input checkoutpayment.CreateCheckoutPaymentInput,
) (checkoutpayment.CreateCheckoutPaymentResult, error) {
	const op = "financialcorefake.Client.CreateCheckoutPayment"

	if err := c.rpcDependencyFailure(ctx, c.config.CheckoutOutcome); err != nil {
		return checkoutpayment.CreateCheckoutPaymentResult{}, err
	}

	input.PayerType = strings.ToLower(strings.TrimSpace(input.PayerType))
	input.PayeeType = strings.ToLower(strings.TrimSpace(input.PayeeType))
	input.ExpiresAt = input.ExpiresAt.UTC()
	if strings.TrimSpace(input.IdempotencyKey) == "" || input.SourceType == "" || input.SourceID == "" ||
		input.PayerType != checkoutpayment.PartyCustomer || input.PayerID == "" || input.PayeeType == "" ||
		input.AmountMinor <= 0 || input.Currency == "" || input.Description == "" || input.ExpiresAt.IsZero() ||
		input.SuccessReturnURL == "" || input.FailureReturnURL == "" || input.CancelReturnURL == "" {
		return checkoutpayment.CreateCheckoutPaymentResult{}, invalid(op, "incomplete checkout payment")
	}

	// The FC command identity is the wire request, not BNPL's local
	// ProviderCodeFrozen marker or its current default configuration.
	wire := checkoutgrpc.CheckoutPaymentRequest(input, c.defaultProvider)
	digest, err := fingerprint(wire)
	if err != nil {
		return checkoutpayment.CreateCheckoutPaymentResult{}, err
	}

	key := sourceRef(input.SourceType, input.SourceID, input.SourceVersion)
	c.mu.Lock()
	defer c.mu.Unlock()

	if existing, ok := c.checkouts[input.IdempotencyKey]; ok {
		if digest != existing.digest {
			return checkoutpayment.CreateCheckoutPaymentResult{}, conflict(op)
		}

		result := existing.result
		result.ReusedIdempotentResult = true

		return result, nil
	}

	outcome, err := fakerules.Select(ctx, c.rules, paymentv1.CheckoutPaymentService_CreateCheckoutPayment_FullMethodName,
		wire, c.config.CheckoutOutcome)
	if err != nil {
		return checkoutpayment.CreateCheckoutPaymentResult{}, checkoutgrpc.MapFinancialCoreDependencyError(lognoop.New(), op, err)
	}

	obligationSource, ok := c.obligationsByID[input.CollectionObligationID]
	if !ok {
		return checkoutpayment.CreateCheckoutPaymentResult{}, notFound(op)
	}

	obligation := c.obligations[obligationSource]
	if obligationSource != key || obligation.customerID != input.PayerID ||
		obligation.result.PaymentRecipientType != input.PayeeType ||
		obligation.result.PaymentRecipientID != input.PayeeID ||
		obligation.result.OutstandingAmountMinor != input.AmountMinor || obligation.result.Currency != input.Currency {
		return checkoutpayment.CreateCheckoutPaymentResult{}, precondition(op, "obligation does not match source, parties, amount, and currency")
	}

	now := c.clock.Now().UTC()
	if !input.ExpiresAt.After(now) {
		return checkoutpayment.CreateCheckoutPaymentResult{}, precondition(op, "payment must have a future expiry")
	}

	for _, previous := range c.checkouts {
		if previous.obligationID != input.CollectionObligationID {
			continue
		}

		c.advanceCheckout(previous, now)
		if previous.sepAdmission != nil {
			return checkoutpayment.CreateCheckoutPaymentResult{}, precondition(op, "SEP admission requires the distinct replacement RPC")
		}

		switch previous.status {
		case checkoutpayment.FailedPaymentStatus, checkoutpayment.ExpiredPaymentStatus, checkoutpayment.CanceledPaymentStatus:
			// A definitive unsuccessful prior attempt permits a new session.

		default:
			return checkoutpayment.CreateCheckoutPaymentResult{}, precondition(op, "obligation already has an unresolved or successful payment")
		}
	}

	if obligation.receivable != nil {
		for _, existing := range c.collectionsByID {
			c.expireCollection(existing)
		}

		c.expireCheckouts(now)
		if obligation.receivable.outstanding-obligation.receivable.reserved < input.AmountMinor {
			return checkoutpayment.CreateCheckoutPaymentResult{}, precondition(op, "insufficient unreserved receivable")
		}

		obligation.receivable.reserved += input.AmountMinor
	}

	sessionExpiry := input.ExpiresAt
	if c.fixtureCheckoutSessionTTL > 0 {
		providerExpiry := now.Add(c.fixtureCheckoutSessionTTL)
		if providerExpiry.Before(sessionExpiry) {
			sessionExpiry = providerExpiry
		}
	}

	result := checkoutpayment.CreateCheckoutPaymentResult{
		InvoiceID:        externalID(),
		PaymentIntentID:  externalID(),
		PaymentAttemptID: externalID(),
		PaymentSessionID: externalID(),
		Status:           checkoutpayment.RequiresActionPaymentStatus,
		AmountMinor:      input.AmountMinor,
		Currency:         input.Currency,
		ExpiresAt:        sessionExpiry,
	}
	result.PaymentLink = c.paymentURL(result.PaymentSessionID)
	entry := &checkout{
		receipt:      receipt[checkoutpayment.CreateCheckoutPaymentResult]{digest, result},
		createdAt:    now,
		source:       key,
		obligationID: input.CollectionObligationID,
		status:       result.Status,
		outcome:      outcome,
		receivable:   obligation.receivable,
		wire:         wire,
	}
	c.checkouts[input.IdempotencyKey] = entry
	c.checkoutsByIntent[result.PaymentIntentID] = entry
	c.checkoutsBySession[result.PaymentSessionID] = entry

	if outcome == lostResponse {
		return checkoutpayment.CreateCheckoutPaymentResult{}, lostResponseFailure()
	}

	return result, nil
}

// GetPaymentStatus returns an authoritative query snapshot, not a redirect URL.
func (c *Client) GetPaymentStatus(ctx context.Context, input checkoutpayment.GetPaymentStatusInput) (checkoutpayment.GetPaymentStatusResult, error) {
	const op = "financialcorefake.Client.GetPaymentStatus"

	if err := c.rpcDependencyFailure(ctx, c.config.CheckoutOutcome); err != nil {
		return checkoutpayment.GetPaymentStatusResult{}, err
	}

	if _, err := fakerules.Select(ctx, c.rules, paymentv1.CheckoutPaymentService_GetPaymentStatus_FullMethodName,
		checkoutgrpc.PaymentStatusRequest(input), ""); err != nil {
		return checkoutpayment.GetPaymentStatusResult{}, checkoutgrpc.MapFinancialCoreDependencyError(lognoop.New(), op, err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.checkoutsByIntent[input.PaymentIntentID]
	if !ok || sourceRef(input.SourceType, input.SourceID, input.SourceVersion) != entry.source ||
		(input.PaymentAttemptID != nil && *input.PaymentAttemptID != entry.result.PaymentAttemptID) {
		return checkoutpayment.GetPaymentStatusResult{}, notFound(op)
	}

	c.advanceCheckout(entry, c.clock.Now().UTC())

	var selected *string
	if input.PaymentAttemptID != nil {
		selectedAttemptID := entry.result.PaymentAttemptID
		selected = &selectedAttemptID
	}

	result := checkoutpayment.GetPaymentStatusResult{
		PaymentAttemptID: selected,
		PaymentIntentID:  entry.result.PaymentIntentID,
		Status:           entry.status,
		AmountMinor:      entry.result.AmountMinor,
		Currency:         entry.result.Currency,
		CreatedAt:        entry.createdAt,
		ExpiresAt:        entry.result.ExpiresAt,
		CompletedAt:      entry.completedAt,
	}
	c.observeSEPStatus(entry, &result)
	if proof := c.checkoutPrimaryAccounting(entry); proof != nil {
		copy := *proof
		result.ReceiptFirstAccounting = &copy
	}
	return result, nil
}

// SetCheckoutOutcome changes one test session without a public endpoint.
func (c *Client) SetCheckoutOutcome(intentID string, status checkoutpayment.PaymentStatus) error {
	const op = "financialcorefake.Client.SetCheckoutOutcome"

	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.checkoutsByIntent[intentID]
	if !ok {
		return notFound(op)
	}

	switch entry.status {
	case checkoutpayment.RequiresActionPaymentStatus, checkoutpayment.ProcessingPaymentStatus:

	default:
		return precondition(op, "terminal payment cannot transition")
	}

	now := c.clock.Now().UTC()
	if entry.sepAdmission == nil && entry.status != checkoutpayment.ProcessingPaymentStatus && !now.Before(entry.result.ExpiresAt) {
		c.finishCheckout(entry, checkoutpayment.ExpiredPaymentStatus, entry.result.ExpiresAt)

		return precondition(op, "expired payment cannot transition")
	}

	switch status {
	case checkoutpayment.ProcessingPaymentStatus:
		entry.status = status

	case checkoutpayment.SucceededPaymentStatus, checkoutpayment.FailedPaymentStatus, checkoutpayment.CanceledPaymentStatus, checkoutpayment.ExpiredPaymentStatus:
		c.finishCheckout(entry, status, now)

	default:
		return invalid(op, "unsupported checkout transition")
	}

	return nil
}

func (c *Client) advanceCheckout(entry *checkout, now time.Time) {
	if entry.sepAdmission != nil {
		return
	}

	switch entry.status {
	case checkoutpayment.SucceededPaymentStatus, checkoutpayment.FailedPaymentStatus, checkoutpayment.ExpiredPaymentStatus, checkoutpayment.CanceledPaymentStatus:
		return

	default:
	}

	if entry.status != checkoutpayment.ProcessingPaymentStatus && !now.Before(entry.result.ExpiresAt) {
		c.finishCheckout(entry, checkoutpayment.ExpiredPaymentStatus, entry.result.ExpiresAt)

		return
	}

	switch checkoutpayment.PaymentStatus(entry.outcome) {
	case checkoutpayment.ProcessingPaymentStatus:
		entry.status = checkoutpayment.ProcessingPaymentStatus

	case checkoutpayment.SucceededPaymentStatus, checkoutpayment.FailedPaymentStatus, checkoutpayment.ExpiredPaymentStatus, checkoutpayment.CanceledPaymentStatus:
		c.finishCheckout(entry, checkoutpayment.PaymentStatus(entry.outcome), now)

	default:
	}
}

func (c *Client) expireCheckouts(now time.Time) {
	for _, entry := range c.checkouts {
		if entry.sepAdmission != nil {
			continue
		}

		switch entry.status {
		case checkoutpayment.RequiresActionPaymentStatus:
			if !now.Before(entry.result.ExpiresAt) {
				c.finishCheckout(entry, checkoutpayment.ExpiredPaymentStatus, entry.result.ExpiresAt)
			}

		default:
			// A processing or terminal payment cannot release funds by expiry scan.
		}
	}
}

func (c *Client) finishCheckout(entry *checkout, status checkoutpayment.PaymentStatus, at time.Time) {
	if status == checkoutpayment.SucceededPaymentStatus && (entry.sepAdmission != nil || entry.sepReplacementOf != nil) {
		// A linked SEP success owns only one committed primary receipt for
		// the stable debt. Other bank outcomes remain historical.
		c.recordCheckoutPrimaryAccounting(entry, at)
	}
	entry.status = status
	entry.completedAt = at
	if entry.receivable != nil {
		entry.receivable.reserved -= entry.result.AmountMinor
		if status == checkoutpayment.SucceededPaymentStatus {
			entry.receivable.outstanding -= entry.result.AmountMinor
		}
	}
}

// ValidateSettlementEntitlement checks the shared Financial Core authority without
// creating recognition or altering the payable balance.
func (c *Client) ValidateSettlementEntitlement(merchantID, entitlementID, currency string, amount int64) error {
	const op = "financialcorefake.Client.ValidateSettlementEntitlement"

	c.mu.Lock()
	defer c.mu.Unlock()

	ent, ok := c.entitlementsByID[entitlementID]
	if !ok || ent.canceled || ent.merchantID != merchantID || ent.currency != currency || amount <= 0 || amount > ent.merchantNet {
		return precondition(op, "settlement does not match a recognized payable")
	}

	return nil
}

// RecognizedReceivableReference returns fake-owned collection evidence for
// a harness building an authorized plan. No BNPL runtime contract calls it.
func (c *Client) RecognizedReceivableReference(entitlementID string) (string, error) {
	const op = "financialcorefake.Client.RecognizedReceivableReference"

	c.mu.Lock()
	defer c.mu.Unlock()

	ent, ok := c.entitlementsByID[entitlementID]
	if !ok || ent.recognitionID == "" {
		return "", notFound(op)
	}

	return ent.recognitionID, nil
}

// RecordMerchantEntitlement recognizes once per source. A cash leg requires a
// previously observed successful payment with the exact source and economics.
func (c *Client) RecordMerchantEntitlement(
	ctx context.Context,
	input checkoutpayment.RecordMerchantEntitlementInput,
) (checkoutpayment.RecordMerchantEntitlementResult, error) {
	const op = "financialcorefake.Client.RecordMerchantEntitlement"

	if err := c.rpcDependencyFailure(ctx, c.config.CheckoutOutcome); err != nil {
		return checkoutpayment.RecordMerchantEntitlementResult{}, err
	}

	if input.SourceType == "" || input.SourceID == "" || input.ExternalMerchantID == "" ||
		input.ExternalCustomerID == "" || input.Currency == "" || input.CollectedCashAmountMinor < 0 ||
		input.MerchantPayableAmountMinor <= 0 || input.ReceivableAmountMinor < 0 ||
		input.MerchantTransactionFeeAmountMinor < 0 ||
		input.MerchantTransactionFeeAmountMinor > input.MerchantPayableAmountMinor ||
		input.ReceivableAmountMinor > input.MerchantPayableAmountMinor ||
		input.CollectedCashAmountMinor != input.MerchantPayableAmountMinor-input.ReceivableAmountMinor {
		return checkoutpayment.RecordMerchantEntitlementResult{}, invalid(op, "invalid entitlement economics or source")
	}

	digest, err := fingerprint(input)
	if err != nil {
		return checkoutpayment.RecordMerchantEntitlementResult{}, err
	}

	key := sourceRef(input.SourceType, input.SourceID, input.SourceVersion)
	c.mu.Lock()
	defer c.mu.Unlock()

	if existing, ok := c.entitlements[key]; ok {
		if existing.digest != digest {
			return checkoutpayment.RecordMerchantEntitlementResult{}, conflict(op)
		}

		result := existing.result
		result.ReusedIdempotentResult = true

		return result, nil
	}

	if _, err := fakerules.Select(ctx, c.rules, entitlementv1.MerchantEntitlementService_RecordMerchantEntitlement_FullMethodName,
		checkoutgrpc.MerchantEntitlementRequest(input), ""); err != nil {
		return checkoutpayment.RecordMerchantEntitlementResult{}, checkoutgrpc.MapFinancialCoreDependencyError(lognoop.New(), op, err)
	}

	if input.CollectedCashAmountMinor > 0 {
		payment, ok := c.checkoutsByIntent[input.CollectedCashPaymentIntentID]
		if !ok || payment.source != key || !c.checkoutCashLegAccounted(payment) ||
			payment.result.AmountMinor != input.CollectedCashAmountMinor || payment.result.Currency != input.Currency {
			return checkoutpayment.RecordMerchantEntitlementResult{}, precondition(op, "cash leg requires matching confirmed payment")
		}

		facts := c.obligations[key]
		if facts.customerID != input.ExternalCustomerID || facts.merchantID != input.ExternalMerchantID {
			return checkoutpayment.RecordMerchantEntitlementResult{}, precondition(op, "cash leg parties do not match")
		}
	} else if input.CollectedCashPaymentIntentID != "" {
		return checkoutpayment.RecordMerchantEntitlementResult{}, invalid(op, "payment intent without cash leg")
	}

	result := checkoutpayment.RecordMerchantEntitlementResult{
		MerchantEntitlementID: model.ExternalMerchantEntitlementID(uuid.New()),
		RecognizedAt:          c.clock.Now().UTC(),
	}
	entry := &entitlement{
		source:            key,
		receipt:           receipt[checkoutpayment.RecordMerchantEntitlementResult]{digest, result},
		merchantID:        input.ExternalMerchantID,
		customerID:        input.ExternalCustomerID,
		currency:          input.Currency,
		outstanding:       input.ReceivableAmountMinor,
		originalPrincipal: input.ReceivableAmountMinor,
		collectedUpfront:  input.CollectedCashAmountMinor,
		merchantNet:       input.MerchantPayableAmountMinor - input.MerchantTransactionFeeAmountMinor,
	}
	if input.SettlementDestination != nil {
		destination := *input.SettlementDestination
		entry.settlementDestination = &destination
	}
	if entry.outstanding > 0 {
		entry.recognitionID = externalID()
	}

	c.entitlements[key] = entry
	c.entitlementsByID[result.MerchantEntitlementID.String()] = entry

	return result, nil
}

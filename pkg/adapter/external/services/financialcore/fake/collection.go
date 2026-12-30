//go:build development

package fake

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	collectionv1 "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	collectiongrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/collectionpayment/grpc"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fakerules"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	external "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// The accepted Financial Core snapshot has an immutable ten-minute lifetime.
const collectionSnapshotTTL = 10 * time.Minute

type collection struct {
	debits        map[*entitlement]int64
	expiresAt     time.Time
	installments  []model.InstallmentID
	snapshot      external.Result
	prepareDigest [32]byte
	startKey      string
	startDigest   [32]byte
	postings      []external.PostedAllocation
	outcome       string
	startSettings collectionStart
	startedAt     time.Time
	sepEvidence   *SEPVerifyEvidence
	sepAdmission  *collectionSepAdmission
	sepHistory    map[string]string
}

func (c *Client) ExpectedSnapshotFingerprint(plan collectionpayment.Plan) (string, error) {
	return collectiongrpc.ExpectedSnapshotFingerprint(plan)
}

// Prepare records the validated immutable plan and its posting identity.
func (c *Client) Prepare(ctx context.Context, plan collectionpayment.Plan, key string) (external.Result, error) {
	const op = "financialcorefake.Client.Prepare"

	if err := c.rpcDependencyFailure(ctx, c.config.CollectionOutcome); err != nil {
		return external.Result{}, err
	}

	if strings.TrimSpace(key) == "" {
		return external.Result{}, invalid(op, "prepare idempotency key is required")
	}

	if err := plan.Validate(); err != nil {
		return external.Result{}, invalid(op, "invalid collection plan")
	}

	if err := external.ValidateFinancialCoreCollectionPayer(plan.Payer); err != nil {
		return external.Result{}, err
	}

	payload, err := plan.CanonicalSnapshot()
	if err != nil {
		return external.Result{}, err
	}
	digest := sha256.Sum256(payload)

	c.mu.Lock()
	defer c.mu.Unlock()

	if existing, ok := c.collectionPrepareKeys[key]; ok {
		if existing.prepareDigest != digest {
			return external.Result{}, conflict(op)
		}

		c.expireCollection(existing)

		return copySnapshot(existing.snapshot), nil
	}

	if existing, ok := c.collections[plan.ID]; ok {
		if existing.prepareDigest != digest {
			return external.Result{}, conflict(op)
		}

		c.collectionPrepareKeys[key] = existing
		c.expireCollection(existing)

		return copySnapshot(existing.snapshot), nil
	}

	if c.rules != nil {
		request, err := collectiongrpc.WirePlan(plan, key)
		if err != nil {
			return external.Result{}, err
		}

		if _, err := c.rules.Simulate(ctx, collectionv1.CollectionPaymentService_PrepareCollectionPayment_FullMethodName, request); err != nil {
			return external.Result{}, fmt.Errorf("prepare FC collection: %w", err)
		}
	}

	expected, err := c.ExpectedSnapshotFingerprint(plan)
	if err != nil {
		return external.Result{}, err
	}
	now := c.clock.Now().UTC()
	entry := &collection{
		prepareDigest: digest,
		debits:        make(map[*entitlement]int64),
		expiresAt:     now.Add(collectionSnapshotTTL),
		snapshot: external.Result{
			CollectionPaymentID: externalID(),
			SourceID:            plan.ID,
			SnapshotRevision:    1,
			AggregateRevision:   1,
			AcceptedSnapshot:    &external.AcceptedSnapshot{Fingerprint: expected, AcceptedAt: now, ExpiresAt: now.Add(collectionSnapshotTTL), AmountMinor: plan.TotalMinor, Currency: plan.Currency},
			Status:              external.Prepared,
			ProviderOutcome:     external.ProviderNotStarted,
			PostingOutcome:      external.NotPosted,
		},
	}
	for _, item := range plan.Items {
		ent, ok := c.entitlementsByID[item.MerchantEntitlementID.String()]
		if !ok || ent.canceled || ent.merchantID != item.MerchantID.String() || ent.customerID != plan.ExternalCustomerID.String() ||
			ent.currency != string(plan.Currency) || ent.source.typ != "bnpl_contract" ||
			ent.source.id != item.ContractID.String() {
			return external.Result{}, precondition(op, "collection item requires matching recognized entitlement")
		}

		entry.installments = append(entry.installments, item.InstallmentID)
		for _, component := range item.Components {
			for _, allocation := range component.Allocations {
				if allocation.Purpose == collectionpayment.ReceivableRecoveryPurpose {
					amount := allocation.AmountMinor
					recognition := ent.recognitionID
					// FC V10 treats the recognized entitlement as an opaque
					// recognition reference for principal-only recovery. The
					// simulated ledger must still hold the actual recognition.
					if len(item.FundingShares) == 0 {
						recognition = item.MerchantEntitlementID.String()
					}
					if amount > math.MaxInt64 || allocation.EntitlementReference != item.MerchantEntitlementID.String() ||
						component.FinancialClaimID != item.MerchantEntitlementID.String() ||
						ent.recognitionID == "" || allocation.RecognitionReference != recognition {
						return external.Result{}, precondition(op, "allocation requires matching recognized receivable")
					}

					// Plan.Validate already bounds the sum of all allocations to MaxInt64.
					entry.debits[ent] += int64(amount)
				} else if component.Kind == collectionpayment.PrincipalComponent {
					return external.Result{}, precondition(op, "principal must debit its recognized receivable")
				}

				entry.postings = append(entry.postings, external.PostedAllocation{
					ItemID:           item.ID,
					ComponentID:      component.ID,
					AllocationID:     allocation.ID,
					AmountMinor:      allocation.AmountMinor,
					PostingReference: externalID(),
				})
			}
		}
	}

	for ent, amount := range entry.debits {
		if amount > ent.outstanding {
			return external.Result{}, precondition(op, "collection exceeds outstanding recognized receivable")
		}
	}

	for _, id := range entry.installments {
		if existing := c.collectionClaims[id]; existing != nil {
			return external.Result{}, precondition(op, "installment already belongs to an unreleased or posted collection")
		}
	}
	for _, id := range entry.installments {
		c.collectionClaims[id] = entry
	}

	c.collections[plan.ID] = entry
	c.collectionsByID[entry.snapshot.CollectionPaymentID] = entry
	c.collectionPrepareKeys[key] = entry

	return copySnapshot(entry.snapshot), nil
}

type collectionStart struct {
	ID       string
	Provider string
	URLs     external.ReturnURLs
	Revision int64
}

// Start accepts one provider session against the prepared revision.
func (c *Client) Start(
	ctx context.Context,
	id string,
	key string,
	provider string,
	urls external.ReturnURLs,
	revision int64,
) (external.Result, error) {
	const op = "financialcorefake.Client.Start"

	if err := c.rpcDependencyFailure(ctx, c.config.CollectionOutcome); err != nil {
		return external.Result{}, err
	}

	if strings.TrimSpace(key) == "" || strings.TrimSpace(id) == "" ||
		strings.TrimSpace(provider) == "" || !urls.IsComplete() || revision < 1 {
		return external.Result{}, invalid(op, "start requires id, idempotency key, provider, return URLs, and revision")
	}

	digest, err := fingerprint(collectionStart{id, provider, urls, revision})
	if err != nil {
		return external.Result{}, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if existing, ok := c.collectionStartKeys[key]; ok {
		if existing.startDigest != digest {
			return external.Result{}, conflict(op)
		}

		c.expireCollection(existing)

		return copySnapshot(existing.snapshot), nil
	}

	outcome, err := fakerules.Select(ctx, c.rules, collectionv1.CollectionPaymentService_StartCollectionPayment_FullMethodName,
		collectiongrpc.StartRequest(id, key, provider, urls, revision), c.config.CollectionOutcome)
	if err != nil {
		return external.Result{}, fmt.Errorf("start FC collection: %w", err)
	}

	entry, ok := c.collectionsByID[id]
	if !ok {
		return external.Result{}, notFound(op)
	}

	c.expireCollection(entry)
	if entry.startKey != "" || entry.snapshot.Status != external.Prepared || entry.snapshot.SnapshotRevision != revision {
		return external.Result{}, precondition(op, "prepared revision is no longer startable")
	}

	for _, id := range entry.installments {
		if existing, claimed := c.collectionClaims[id]; claimed && existing != entry {
			c.advanceCollection(existing)
			if c.collectionClaims[id] != nil {
				return external.Result{}, precondition(op, "installment already belongs to an unresolved or posted collection")
			}
		}
	}

	for _, existing := range c.collectionsByID {
		c.expireCollection(existing)
	}

	c.expireCheckouts(c.clock.Now().UTC())
	for ent, amount := range entry.debits {
		if amount > ent.outstanding-ent.reserved {
			return external.Result{}, precondition(op, "insufficient unreserved receivable")
		}
	}

	for ent, amount := range entry.debits {
		ent.reserved += amount
	}

	for _, id := range entry.installments {
		c.collectionClaims[id] = entry
	}

	entry.startSettings = collectionStart{id, provider, urls, revision}
	entry.startedAt = c.clock.Now().UTC()
	entry.startDigest = digest
	entry.startKey = key
	entry.outcome = outcome
	entry.snapshot.AggregateRevision++
	entry.snapshot.Status = external.RequiresCustomerAction
	entry.snapshot.ProviderOutcome = external.ProviderPending
	entry.snapshot.PaymentIntentID = externalID()
	entry.snapshot.PaymentAttemptID = externalID()
	entry.snapshot.PaymentSessionID = externalID()
	entry.snapshot.PaymentLink = c.paymentURL(entry.snapshot.PaymentSessionID)
	c.collectionStartKeys[key] = entry

	if outcome == lostResponse {
		return external.Result{}, lostResponseFailure()
	}

	return copySnapshot(entry.snapshot), nil
}

// GetByID returns the current authoritative collection snapshot.
func (c *Client) GetByID(ctx context.Context, id string) (external.Result, error) {
	const op = "financialcorefake.Client.GetByID"

	if err := c.rpcDependencyFailure(ctx, c.config.CollectionOutcome); err != nil {
		return external.Result{}, err
	}

	if _, err := fakerules.Select(ctx, c.rules, collectionv1.CollectionPaymentService_GetCollectionPayment_FullMethodName,
		collectiongrpc.GetByIDRequest(id), ""); err != nil {
		return external.Result{}, fmt.Errorf("get FC collection by ID: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.collectionsByID[id]
	if !ok {
		return external.Result{}, notFound(op)
	}

	c.advanceCollection(entry)

	return copySnapshot(entry.snapshot), nil
}

// GetBySource recovers an existing collection when the caller lost the response.
func (c *Client) GetBySource(ctx context.Context, id uuid.UUID) (external.Result, error) {
	const op = "financialcorefake.Client.GetBySource"

	if err := c.rpcDependencyFailure(ctx, c.config.CollectionOutcome); err != nil {
		return external.Result{}, err
	}

	if _, err := fakerules.Select(ctx, c.rules, collectionv1.CollectionPaymentService_GetCollectionPayment_FullMethodName,
		collectiongrpc.GetBySourceRequest(id), ""); err != nil {
		if status.Code(err) == codes.NotFound {
			return external.Result{}, cerr.ResourceNotFound(fmt.Errorf("FC collection source is not found: %w", err))
		}

		return external.Result{}, fmt.Errorf("get FC collection by source: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.collections[id]
	if !ok {
		return external.Result{}, notFound(op)
	}

	c.advanceCollection(entry)

	return copySnapshot(entry.snapshot), nil
}

func (c *Client) advanceCollection(entry *collection) {
	c.expireCollection(entry)
	if entry.snapshot.Status != external.RequiresCustomerAction {
		return
	}

	switch external.CollectionStatus(entry.outcome) {
	case external.AccountingPending:
		c.setCollectionOutcome(entry, external.AccountingPending)

	case external.Succeeded:
		c.setCollectionOutcome(entry, external.Succeeded)

	case external.Failed:
		c.setCollectionOutcome(entry, external.Failed)

	case external.Expired:
		c.setCollectionOutcome(entry, external.Expired)

	default:
	}
}

func (c *Client) expireCollection(entry *collection) {
	if c.clock.Now().Before(entry.expiresAt) {
		return
	}

	switch entry.snapshot.Status {
	case external.Prepared:
		entry.snapshot.Status = external.Expired
		entry.snapshot.AggregateRevision++
		entry.snapshot.ProviderOutcome = external.ProviderNotStarted
	case external.RequiresCustomerAction:
		if entry.startSettings.Provider == "sep" {
			entry.snapshot.Status = external.ReconciliationRequired
			entry.snapshot.ProviderOutcome = external.ProviderUnknown
			entry.snapshot.PaymentLink = ""
			entry.snapshot.AggregateRevision++
		} else {
			c.setCollectionOutcome(entry, external.Expired)
		}

	default:
		// Confirmed provider success awaiting accounting is still payable.
	}
}

// SetCollectionOutcome changes one simulation after Start through the fake
// instance, never through an HTTP endpoint or a BNPL persistence operation.
func (c *Client) SetCollectionOutcome(id string, status external.CollectionStatus) error {
	const op = "financialcorefake.Client.SetCollectionOutcome"

	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.collectionsByID[id]
	if !ok {
		return notFound(op)
	}

	c.expireCollection(entry)
	switch entry.snapshot.Status {
	case external.RequiresCustomerAction:
		switch status {
		case external.AccountingPending, external.Succeeded, external.Failed, external.Expired:

		default:
			return invalid(op, "unsupported collection transition")
		}

	case external.AccountingPending:
		if status != external.Succeeded {
			return precondition(op, "provider success awaiting posting cannot be declared unpaid")
		}

	default:
		return precondition(op, "collection status cannot change")
	}

	c.setCollectionOutcome(entry, status)

	return nil
}

func (c *Client) setCollectionOutcome(entry *collection, status external.CollectionStatus) {
	now := c.clock.Now().UTC()
	entry.snapshot.Status = status
	entry.snapshot.PaymentLink = ""
	entry.snapshot.AggregateRevision++
	switch status {
	case external.AccountingPending:
		entry.snapshot.ProviderOutcome = external.ProviderSucceeded
		entry.snapshot.PostingOutcome = external.PostingPending
		entry.snapshot.ProviderPaidAt = &now

	case external.Succeeded:
		for ent, amount := range entry.debits {
			ent.reserved -= amount
			ent.outstanding -= amount
		}

		entry.snapshot.ProviderOutcome = external.ProviderSucceeded
		entry.snapshot.PostingOutcome = external.Posted
		if entry.snapshot.ProviderPaidAt == nil {
			entry.snapshot.ProviderPaidAt = &now
		}

		entry.snapshot.PostedAt = &now
		entry.snapshot.PostedAllocations = slices.Clone(entry.postings)
		if entry.startSettings.Provider == "sep" && entry.snapshot.ReceiptFirstAccounting == nil {
			entry.snapshot.ReceiptFirstAccounting = &external.ReceiptFirstAccounting{ReceiptID: externalID(), AppliedPaymentIntentID: entry.snapshot.PaymentIntentID, AppliedPaymentAttemptID: entry.snapshot.PaymentAttemptID, AccountedAt: now, HistoricalIntentStatus: external.HistoricalIntentSucceeded, HistoricalAttemptStatus: external.HistoricalAttemptSucceeded}
		}

	case external.Failed:
		entry.snapshot.ProviderOutcome = external.ProviderFailed
		entry.snapshot.PostingOutcome = external.NotPosted
		entry.snapshot.ReasonCode = "payment_failed"

	case external.Expired:
		entry.snapshot.ProviderOutcome = external.ProviderFailed
		entry.snapshot.PostingOutcome = external.NotPosted
		entry.snapshot.ReasonCode = "payment_expired"
	}

	if (status == external.Failed || status == external.Expired) && entry.startKey != "" {
		for ent, amount := range entry.debits {
			ent.reserved -= amount
		}

		for _, id := range entry.installments {
			if c.collectionClaims[id] == entry {
				delete(c.collectionClaims, id)
			}
		}
	}
}

func copySnapshot(result external.Result) external.Result {
	if result.AcceptedSnapshot != nil {
		x := *result.AcceptedSnapshot
		result.AcceptedSnapshot = &x
	}
	if result.ReservationReleasedAt != nil {
		x := *result.ReservationReleasedAt
		result.ReservationReleasedAt = &x
	}
	if result.SepRetryLineage != nil {
		x := *result.SepRetryLineage
		x.ReplacementPaymentIntentID = copyCollectionString(x.ReplacementPaymentIntentID)
		x.ReplacementPaymentAttemptID = copyCollectionString(x.ReplacementPaymentAttemptID)
		x.ReplacementPaymentSessionID = copyCollectionString(x.ReplacementPaymentSessionID)
		result.SepRetryLineage = &x
	}
	if result.ReceiptFirstAccounting != nil {
		x := *result.ReceiptFirstAccounting
		result.ReceiptFirstAccounting = &x
	}
	if result.ProviderPaidAt != nil {
		paidAt := *result.ProviderPaidAt
		result.ProviderPaidAt = &paidAt
	}

	if result.PostedAt != nil {
		postedAt := *result.PostedAt
		result.PostedAt = &postedAt
	}

	result.PostedAllocations = slices.Clone(result.PostedAllocations)

	return result
}

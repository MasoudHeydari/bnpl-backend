//go:build development

package fake

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func copyCancellation(r contractcancellation.FinancingCancellationReceipt) contractcancellation.FinancingCancellationReceipt {
	if r.WalletRefund != nil {
		w := *r.WalletRefund
		r.WalletRefund = &w
	}
	return r
}

// ApplyFinancingCancellation simulates committed effects derived from a
// fixture's recognized entitlement, never from caller-chosen expected amounts.
func (c *Client) ApplyFinancingCancellation(ctx context.Context, cmd contractcancellation.FinancingCancellationCommand) (contractcancellation.FinancingCancellationReceipt, error) {
	var zero contractcancellation.FinancingCancellationReceipt
	if err := dependencyFailure(ctx, c.config.CancellationOutcome); err != nil {
		return zero, contractcancellation.Retryable(err)
	}
	if err := cmd.Validate(); err != nil {
		return zero, err
	}
	digest, err := fingerprint(cmd)
	if err != nil {
		return zero, err
	}
	key := sourceRef(cmd.SourceType, cmd.SourceID, &cmd.SourceVersion)
	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, ok := c.cancellations[key]; ok {
		if existing.digest != digest {
			return zero, contractcancellation.Ambiguous(conflict("financialcorefake.ApplyFinancingCancellation"))
		}
		return copyCancellation(existing.result), nil
	}
	ent := c.entitlementsByID[cmd.MerchantEntitlementID]
	if ent == nil || ent.canceled || ent.outstanding != ent.originalPrincipal || ent.reserved != 0 || ent.settlementAllocated != 0 ||
		ent.outstanding <= 0 {
		return zero, contractcancellation.Ambiguous(fmt.Errorf("fixture entitlement not eligible for complete cancellation"))
	}
	// A prepared or active repayment obligation blocks cancellation unless
	// explicitly released. No inference from expiration or unknown outcome.
	for _, batch := range c.collections {
		if _, ok := batch.debits[ent]; ok && batch.snapshot.ReservationReleasedAt == nil {
			return zero, contractcancellation.Ambiguous(fmt.Errorf("fixture repayment activity exists"))
		}
	}
	for _, ob := range c.obligations {
		if ob.receivable == ent {
			return zero, contractcancellation.Ambiguous(fmt.Errorf("fixture repayment obligation exists"))
		}
	}
	if c.config.CancellationOutcome != "accepted" && c.config.CancellationOutcome != lostResponse {
		return zero, contractcancellation.Ambiguous(fmt.Errorf("fixture financing cancellation not enabled"))
	}
	r := contractcancellation.FinancingCancellationReceipt{
		CancellationID: externalID(), MerchantEntitlementID: cmd.MerchantEntitlementID, CommittedAt: c.clock.Now().UTC(),
		DebtAdjustment: contractcancellation.CancellationDebtAdjustment{AdjustmentID: externalID(), Currency: model.Currency(ent.currency), PrincipalMinor: uint64(ent.outstanding)},
	}
	if ent.collectedUpfront > 0 {
		r.WalletRefund = &contractcancellation.CancellationWalletRefund{WalletPostingID: externalID(), Currency: model.Currency(ent.currency), RefundedMinor: uint64(ent.collectedUpfront), WalletBalanceAfterMinor: uint64(ent.collectedUpfront)}
	}
	if err := r.Validate(cmd); err != nil {
		return zero, contractcancellation.Ambiguous(err)
	}
	ent.canceled = true
	ent.outstanding = 0
	c.cancellations[key] = receipt[contractcancellation.FinancingCancellationReceipt]{digest, r}
	if c.config.CancellationOutcome == lostResponse {
		return zero, contractcancellation.Retryable(lostResponseFailure())
	}
	return copyCancellation(r), nil
}

func (c *Client) GetFinancingCancellationStatus(ctx context.Context, cmd contractcancellation.FinancingCancellationCommand) (contractcancellation.FinancingCancellationReceipt, error) {
	var zero contractcancellation.FinancingCancellationReceipt
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if err := cmd.Validate(); err != nil {
		return zero, err
	}
	digest, err := fingerprint(cmd)
	if err != nil {
		return zero, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	existing, ok := c.cancellations[sourceRef(cmd.SourceType, cmd.SourceID, &cmd.SourceVersion)]
	if !ok {
		return zero, contractcancellation.ErrReceiptNotFound
	}
	if existing.digest != digest {
		return zero, contractcancellation.Ambiguous(conflict("financialcorefake.GetFinancingCancellationStatus"))
	}
	return copyCancellation(existing.result), nil
}

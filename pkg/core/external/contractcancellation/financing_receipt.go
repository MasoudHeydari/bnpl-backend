package contractcancellation

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// FinancingCancellationCommand identifies one immutable, owner-approved
// financial operation. Only Source and MerchantEntitlementID cross the wire;
// Expected describes the BNPL-owned amounts against which to verify the receipt.
type FinancingCancellationCommand struct {
	SourceType            string
	SourceID              string
	SourceVersion         int64
	MerchantEntitlementID string
	Expected              ExpectedCancellationEffects
}

type ExpectedCancellationEffects struct {
	Currency           model.Currency
	PrincipalMinor     uint64
	UpfrontRefundMinor uint64
}

func (c FinancingCancellationCommand) Validate() error {
	if strings.TrimSpace(c.SourceType) == "" || strings.TrimSpace(c.SourceID) == "" ||
		c.SourceVersion < 1 || !validCancellationUUID(c.MerchantEntitlementID) ||
		!c.Expected.Currency.IsValid() || c.Expected.PrincipalMinor == 0 ||
		c.Expected.PrincipalMinor > math.MaxInt64 || c.Expected.UpfrontRefundMinor > math.MaxInt64 {
		return fmt.Errorf("incomplete financing cancellation source or expected effects")
	}
	return nil
}

// FinancingCancellationReceipt is proof of committed FC effects, not an
// acceptance flag or a BNPL credit-balance projection.
type FinancingCancellationReceipt struct {
	CancellationID        string
	MerchantEntitlementID string
	CommittedAt           time.Time
	DebtAdjustment        CancellationDebtAdjustment
	WalletRefund          *CancellationWalletRefund
}

type CancellationDebtAdjustment struct {
	AdjustmentID   string
	Currency       model.Currency
	PrincipalMinor uint64
}

type CancellationWalletRefund struct {
	WalletPostingID         string
	Currency                model.Currency
	RefundedMinor           uint64
	WalletBalanceAfterMinor uint64
}

func (r FinancingCancellationReceipt) Validate(c FinancingCancellationCommand) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if !validCancellationUUID(r.CancellationID) || r.MerchantEntitlementID != c.MerchantEntitlementID || r.CommittedAt.IsZero() ||
		!validCancellationUUID(r.DebtAdjustment.AdjustmentID) || r.DebtAdjustment.Currency != c.Expected.Currency ||
		r.DebtAdjustment.PrincipalMinor != c.Expected.PrincipalMinor {
		return fmt.Errorf("FC cancellation receipt does not establish the exact debt adjustment")
	}
	if c.Expected.UpfrontRefundMinor == 0 {
		if r.WalletRefund != nil {
			return fmt.Errorf("unexpected wallet refund on zero-upfront cancellation")
		}
		return nil
	}
	if r.WalletRefund == nil || !validCancellationUUID(r.WalletRefund.WalletPostingID) ||
		r.WalletRefund.Currency != c.Expected.Currency || r.WalletRefund.RefundedMinor != c.Expected.UpfrontRefundMinor ||
		r.WalletRefund.WalletBalanceAfterMinor > math.MaxInt64 {
		return fmt.Errorf("FC cancellation receipt does not establish the exact upfront wallet refund")
	}
	return nil
}

func validCancellationUUID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}

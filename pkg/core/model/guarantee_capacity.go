package model

import (
	"errors"
	"fmt"
	"time"
)

// ErrInvalidGuaranteeCapacity is returned when guarantee capacity inputs are
// inconsistent (for example mixed currencies).
var ErrInvalidGuaranteeCapacity = errors.New("invalid guarantee capacity")

// GuaranteeCapacity is the conservative view of how much of a business
// partner's organizational credit guarantee is already committed.
//
// All amounts are minor units in Currency.
type GuaranteeCapacity struct {
	// Currency is the currency of every amount.
	Currency Currency

	// GuaranteedLimit is the guarantee ceiling from the agreement.
	GuaranteedLimit uint64

	// Used is the guarantee already committed by member credit accounts.
	Used uint64

	// Remaining is GuaranteedLimit - Used, floored at zero.
	Remaining uint64
}

// IsOverCommitted reports whether committed credit exceeds the ceiling.
func (c GuaranteeCapacity) IsOverCommitted() bool { return c.Used > c.GuaranteedLimit }

// CanCommit reports whether amount more minor units fit in the remaining
// guarantee. A zero amount always fits.
func (c GuaranteeCapacity) CanCommit(amount uint64) bool { return amount <= c.Remaining }

// ComputeGuaranteeCapacity computes the conservative guarantee capacity of a
// guarantee ceiling against the credit accounts it backs.
//
// Callers pass only the accounts that draw on this guarantee (organizational
// scope accounts of the partner's members). The formula never double-counts a
// single account:
//   - a usable account (active and not expired at `at`) reserves its whole
//     LimitAmountMinor, because that limit may still be consumed; the exposure
//     inside it is already part of that limit. If exposure exceeds the limit
//     (limit reduced after use), the larger exposure is reserved.
//   - a non-usable account (expired or revoked) can no longer grow, so it
//     reserves only the ExposureAmountMinor that is still outstanding.
//
// Remaining is floored at zero; use IsOverCommitted to detect a breach. An
// error is returned for an invalid ceiling, a mixed-currency account, or
// arithmetic overflow.
func ComputeGuaranteeCapacity(
	guaranteedLimitMinor uint64,
	currency Currency,
	accounts []CreditAccount,
	at time.Time,
) (GuaranteeCapacity, error) {
	projected := make([]GuaranteeAccountCommitment, len(accounts))
	for i, account := range accounts {
		projected[i] = GuaranteeAccountCommitment{CreditAccount: account, CurrentAttribution: true}
	}

	return ComputeProjectedGuaranteeCapacity(
		guaranteedLimitMinor,
		currency,
		projected,
		at,
		nil,
	)
}

// GuaranteeCapacity computes the capacity of this guarantee agreement against
// the credit accounts it backs. It fails when the agreement is not an
// organizational credit guarantee.
func (a Agreement) GuaranteeCapacity(
	accounts []CreditAccount,
	at time.Time,
) (GuaranteeCapacity, error) {
	const op = "model.Agreement.GuaranteeCapacity"

	if a.AgreementType != OrganizationalCreditGuaranteeAgreementType {
		return GuaranteeCapacity{}, fmt.Errorf("%s: %w: %s agreement has no guarantee", op, ErrInvalidGuaranteeCapacity, a.AgreementType)
	}

	capacity, err := ComputeGuaranteeCapacity(a.GuaranteedLimitMinor, a.GuaranteedLimitCurrency, accounts, at)
	if err != nil {
		return GuaranteeCapacity{}, fmt.Errorf("%s: %w", op, err)
	}

	return capacity, nil
}

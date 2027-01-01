package model

import (
	"fmt"
	"math"
	"time"
)

// GuaranteeAccountCommitment keeps settled exposure distinct from irrevocably
// pending principal. A checkout browsing/confirmation claim alone spends
// nothing. A durable payment-pending Contract can become exposure without
// a second origination, so only its not-yet-booked principal is included.
type GuaranteeAccountCommitment struct {
	CreditAccount
	CurrentAttribution bool   `db:"current_attribution"`
	PendingPrincipal   uint64 `db:"pending_principal"`
}

// Amount reports the commitment counted against this account's original
// sponsor. A historical or otherwise unusable account only retains its actual
// obligations. Current accounts also hold a commitment for undrawn credit.
func (a GuaranteeAccountCommitment) Amount(currency Currency, at time.Time) (uint64, error) {
	if !currency.IsValid() || a.Currency != currency {
		return 0, fmt.Errorf("%w: account currency does not match guarantee", ErrInvalidGuaranteeCapacity)
	}

	if a.ExposureAmountMinor > math.MaxUint64-a.PendingPrincipal {
		return 0, ErrAmountMinorOverflow
	}

	outstanding := a.ExposureAmountMinor + a.PendingPrincipal
	if a.CurrentAttribution && a.IsUsableAt(at) {
		return max(outstanding, a.LimitAmountMinor), nil
	}

	return outstanding, nil
}

// WithLimit grants/renews the nominal limit on an already-authorized current
// account. A historical account cannot be revived by the guarantee check.
func (a GuaranteeAccountCommitment) WithLimit(newLimit uint64) (GuaranteeAccountCommitment, error) {
	if !a.CurrentAttribution {
		return GuaranteeAccountCommitment{}, fmt.Errorf("%w: historical account cannot receive a limit", ErrInvalidGuaranteeCapacity)
	}

	if err := ValidateNonNegativeAmountMinor(newLimit); err != nil {
		return GuaranteeAccountCommitment{}, err
	}

	a.Status, a.ExpiresAt, a.LimitAmountMinor = ActiveCreditAccountStatus, nil, newLimit
	return a, nil
}

// ComputeProjectedGuaranteeCapacity evaluates the read and allocation paths
// using the same domain commitment. An optional limit change replaces the
// account's commitment rather than adding the nominal value a second time.
func ComputeProjectedGuaranteeCapacity(limit uint64, currency Currency, accounts []GuaranteeAccountCommitment, at time.Time, changed *GuaranteeAccountCommitment) (GuaranteeCapacity, error) {
	if !currency.IsValid() {
		return GuaranteeCapacity{}, fmt.Errorf("%w: invalid guarantee currency", ErrInvalidGuaranteeCapacity)
	}

	if err := ValidateNonNegativeAmountMinor(limit); err != nil {
		return GuaranteeCapacity{}, fmt.Errorf("%w: invalid guarantee ceiling: %w", ErrInvalidGuaranteeCapacity, err)
	}

	var used uint64
	matched := changed == nil || changed.ID.IsZero()
	add := func(a GuaranteeAccountCommitment) error {
		amount, err := a.Amount(currency, at)
		if err != nil {
			return err
		}

		if used > math.MaxUint64-amount {
			return ErrAmountMinorOverflow
		}

		used += amount
		return nil
	}
	for _, a := range accounts {
		if changed != nil && !changed.ID.IsZero() && a.ID == changed.ID {
			matched = true
			a = *changed
		}

		if err := add(a); err != nil {
			return GuaranteeCapacity{}, err
		}
	}

	if !matched {
		return GuaranteeCapacity{}, fmt.Errorf("%w: earlier account missing from its guarantee", ErrInvalidGuaranteeCapacity)
	}

	if changed != nil && changed.ID.IsZero() {
		if err := add(*changed); err != nil {
			return GuaranteeCapacity{}, err
		}
	}

	var remaining uint64
	if limit > used {
		remaining = limit - used
	}

	return GuaranteeCapacity{Currency: currency, GuaranteedLimit: limit, Used: used, Remaining: remaining}, nil
}

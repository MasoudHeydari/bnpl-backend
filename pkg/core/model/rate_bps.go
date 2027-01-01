package model

import (
	"fmt"
)

// RateBPS is an integer rate in basis points (1% = 100 bps, 100% = 10_000 bps).
type RateBPS int

// MaxRateBPS is 100% expressed in basis points.
const MaxRateBPS RateBPS = 10_000

// Validate reports whether bps is in [0, 10000]. Zero is an explicit valid rate.
func (r RateBPS) Validate() error {
	const op = "model.RateBPS.Validate"

	if r < 0 || r > MaxRateBPS {
		return fmt.Errorf("%s: rate_bps %d out of range [0, %d]", op, r, MaxRateBPS)
	}

	return nil
}

// ApplyBPS multiplies amountMinor by rate using integer arithmetic.
//
// Rounding is half-up away from zero on the fractional part of
// (amount * rate) / 10000. Overflow against MaxAmountMinor is rejected.
func ApplyBPS(amountMinor uint64, rate RateBPS) (uint64, error) {
	const op = "model.ApplyBPS"

	if err := ValidateNonNegativeAmountMinor(amountMinor); err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}

	if err := rate.Validate(); err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}

	if amountMinor == 0 || rate == 0 {
		return 0, nil
	}

	// (amount * rate + 5000) / 10000 with overflow checks.
	if amountMinor > MaxAmountMinor/uint64(rate) {
		// Still may fit after division; use big intermediate carefully.
		hi, lo := mulUint64(amountMinor, uint64(rate))
		lo, carry := addUint64(lo, 5000)
		hi += carry

		quot, remOK := divUint64By10000(hi, lo)
		if !remOK || quot > MaxAmountMinor {
			return 0, fmt.Errorf("%s: %w", op, ErrAmountMinorOverflow)
		}

		return quot, nil
	}

	product := amountMinor * uint64(rate)
	result := (product + 5000) / 10_000
	if result > MaxAmountMinor {
		return 0, fmt.Errorf("%s: %w", op, ErrAmountMinorOverflow)
	}

	return result, nil
}

func mulUint64(a, b uint64) (hi, lo uint64) {
	const mask32 = 1<<32 - 1

	a0 := a & mask32
	a1 := a >> 32
	b0 := b & mask32
	b1 := b >> 32

	w0 := a0 * b0
	t := a1*b0 + (w0 >> 32)
	w1 := t & mask32
	w2 := t >> 32
	w1 += a0 * b1
	hi = a1*b1 + w2 + (w1 >> 32)
	lo = (w1 << 32) | (w0 & mask32)

	return hi, lo
}

func addUint64(a, b uint64) (sum uint64, carry uint64) {
	sum = a + b
	if sum < a {
		carry = 1
	}

	return sum, carry
}

func divUint64By10000(hi, lo uint64) (uint64, bool) {
	const d = uint64(10_000)

	if hi >= d {
		// Quotient would exceed 64 bits for our monetary domain.
		return 0, false
	}

	// long division of 128-bit (hi,lo) by 10000 into 64-bit quotient.
	var quot uint64
	rem := hi
	for i := 0; i < 64; i++ {
		rem = (rem << 1) | (lo >> 63)
		lo <<= 1
		quot <<= 1

		if rem >= d {
			rem -= d
			quot |= 1
		}
	}

	return quot, true
}

// AllocateByShareBPS splits totalMinor across share weights that must sum to
// MaxRateBPS (10_000). Each non-final share uses floor division
// (total * share) / 10000; the final share absorbs the remainder so parts sum
// exactly to totalMinor. Empty shares or a sum other than MaxRateBPS fails.
func AllocateByShareBPS(totalMinor uint64, shares []RateBPS) ([]uint64, error) {
	const op = "model.AllocateByShareBPS"

	if err := ValidateNonNegativeAmountMinor(totalMinor); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	if len(shares) == 0 {
		return nil, fmt.Errorf("%s: shares are required", op)
	}

	var sum RateBPS
	for i, share := range shares {
		if err := share.Validate(); err != nil {
			return nil, fmt.Errorf("%s: share[%d]: %w", op, i, err)
		}

		sum += share
		if sum > MaxRateBPS {
			return nil, fmt.Errorf("%s: share_bps sum %d exceeds %d", op, sum, MaxRateBPS)
		}
	}

	if sum != MaxRateBPS {
		return nil, fmt.Errorf("%s: share_bps sum %d must equal %d", op, sum, MaxRateBPS)
	}

	out := make([]uint64, len(shares))
	var allocated uint64

	for i := 0; i < len(shares)-1; i++ {
		part, err := floorBPS(totalMinor, shares[i])
		if err != nil {
			return nil, fmt.Errorf("%s: share[%d]: %w", op, i, err)
		}

		out[i] = part
		allocated, err = AddAmountMinor(allocated, part)
		if err != nil {
			return nil, fmt.Errorf("%s: accumulate share[%d]: %w", op, i, err)
		}
	}

	remainder, err := SubtractAmountMinor(totalMinor, allocated)
	if err != nil {
		return nil, fmt.Errorf("%s: remainder: %w", op, err)
	}

	out[len(shares)-1] = remainder

	return out, nil
}

// floorBPS returns floor((amount * rate) / 10000) with overflow checks.
func floorBPS(amountMinor uint64, rate RateBPS) (uint64, error) {
	const op = "model.floorBPS"

	if amountMinor == 0 || rate == 0 {
		return 0, nil
	}

	if amountMinor > MaxAmountMinor/uint64(rate) {
		hi, lo := mulUint64(amountMinor, uint64(rate))
		quot, remOK := divUint64By10000Floor(hi, lo)
		if !remOK || quot > MaxAmountMinor {
			return 0, fmt.Errorf("%s: %w", op, ErrAmountMinorOverflow)
		}

		return quot, nil
	}

	return (amountMinor * uint64(rate)) / 10_000, nil
}

func divUint64By10000Floor(hi, lo uint64) (uint64, bool) {
	const d = uint64(10_000)

	if hi >= d {
		return 0, false
	}

	var quot uint64
	rem := hi
	for i := 0; i < 64; i++ {
		rem = (rem << 1) | (lo >> 63)
		lo <<= 1
		quot <<= 1

		if rem >= d {
			rem -= d
			quot |= 1
		}
	}

	return quot, true
}

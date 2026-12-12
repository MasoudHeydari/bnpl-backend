package model

import (
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestGuaranteeCommitmentActualBeforeAndAfter(t *testing.T) {
	at := time.Date(
		2026,
		12,
		8,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	id := CreditAccountID(uuid.New())
	expired := at.Add(-time.Hour)
	for _, tc := range []struct {
		name      string
		current   bool
		expires   *time.Time
		limit     uint64
		exposure  uint64
		pending   uint64
		newLimit  uint64
		oldAmount uint64
		newAmount uint64
	}{
		{"new", true, nil, 0, 0, 0, 50, 0, 50},
		{"equal expired renewal", true, &expired, 50, 12, 8, 50, 20, 50},
		{"active increase", true, nil, 50, 12, 0, 60, 50, 60},
		{"active decrease with pending above new limit", true, nil, 100, 30, 45, 50, 100, 75},
		{"exposure already exceeds nominal", true, nil, 30, 75, 0, 20, 75, 75},
		{"historical scope never lends", false, nil, 100, 12, 8, 80, 20, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prior := GuaranteeAccountCommitment{CurrentAttribution: tc.current, PendingPrincipal: tc.pending, CreditAccount: CreditAccount{
				ID: id, Currency: IRRCurrency, Status: ActiveCreditAccountStatus, ExpiresAt: tc.expires,
				LimitAmountMinor: tc.limit, ExposureAmountMinor: tc.exposure,
			}}
			if tc.name == "new" {
				prior.ID = CreditAccountID{}
			}

			old, err := prior.Amount(IRRCurrency, at)
			require.NoError(t, err)
			require.Equal(t, tc.oldAmount, old)
			changed, err := prior.WithLimit(tc.newLimit)
			if !tc.current {
				require.ErrorIs(t, err, ErrInvalidGuaranteeCapacity)
				return
			}

			require.NoError(t, err)

			var existing []GuaranteeAccountCommitment
			if !prior.ID.IsZero() {
				existing = append(existing, prior)
			}

			cap, err := ComputeProjectedGuaranteeCapacity(
				1_000,
				IRRCurrency,
				existing,
				at,
				&changed,
			)
			require.NoError(t, err)
			require.Equal(t, tc.newAmount, cap.Used)
		})
	}
}

func TestGuaranteeCommitmentRejectsCurrencyDriftAndOverflow(t *testing.T) {
	a := GuaranteeAccountCommitment{PendingPrincipal: 1, CreditAccount: CreditAccount{Currency: IRRCurrency, ExposureAmountMinor: math.MaxUint64}}
	_, err := a.Amount(IRRCurrency, time.Time{})
	require.ErrorIs(t, err, ErrAmountMinorOverflow)
	_, err = a.Amount(USDCurrency, time.Time{})
	require.ErrorIs(t, err, ErrInvalidGuaranteeCapacity)
}

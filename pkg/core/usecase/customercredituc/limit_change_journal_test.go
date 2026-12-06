package customercredituc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestLimitChangeJournal(t *testing.T) {
	t.Parallel()

	t.Run("create uses limit_set absolute amount", func(t *testing.T) {
		t.Parallel()

		txType, amount := limitChangeJournal(model.CreditAccount{}, false, 100)
		require.Equal(t, model.LimitSetCreditTransactionType, txType)
		require.Equal(t, uint64(100), amount)
	})

	t.Run("increase journals positive delta", func(t *testing.T) {
		t.Parallel()

		existing := model.CreditAccount{LimitAmountMinor: 100}
		txType, amount := limitChangeJournal(existing, true, 150)
		require.Equal(t, model.LimitIncreasedCreditTransactionType, txType)
		require.Equal(t, uint64(50), amount)
	})

	t.Run("decrease journals positive delta without touching exposure", func(t *testing.T) {
		t.Parallel()

		existing := model.CreditAccount{LimitAmountMinor: 100, ExposureAmountMinor: 80}
		txType, amount := limitChangeJournal(existing, true, 60)
		require.Equal(t, model.LimitDecreasedCreditTransactionType, txType)
		require.Equal(t, uint64(40), amount)
		require.Equal(t, uint64(80), existing.ExposureAmountMinor)
	})

	t.Run("same amount refresh uses limit_set absolute amount", func(t *testing.T) {
		t.Parallel()

		existing := model.CreditAccount{LimitAmountMinor: 100}
		txType, amount := limitChangeJournal(existing, true, 100)
		require.Equal(t, model.LimitSetCreditTransactionType, txType)
		require.Equal(t, uint64(100), amount)
	})
}

func TestOrganizationalLimitIncrease(t *testing.T) {
	t.Parallel()

	t.Run("create reserves the full new limit", func(t *testing.T) {
		t.Parallel()

		require.Equal(t, uint64(250), organizationalLimitIncrease(model.CreditAccount{}, false, 250))
	})

	t.Run("increase reserves only the delta", func(t *testing.T) {
		t.Parallel()

		existing := model.CreditAccount{LimitAmountMinor: 100}
		require.Equal(t, uint64(50), organizationalLimitIncrease(existing, true, 150))
	})

	t.Run("decrease and same amount reserve nothing", func(t *testing.T) {
		t.Parallel()

		existing := model.CreditAccount{LimitAmountMinor: 100}
		require.Zero(t, organizationalLimitIncrease(existing, true, 60))
		require.Zero(t, organizationalLimitIncrease(existing, true, 100))
	})
}

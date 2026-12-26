//go:build integration && development

package installmentrp_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestPostgreSQLListUnpaidByContractIDs(t *testing.T) {
	f := newReminderCandidateFixture(t, "UTC")
	dueAt := f.now.Add(-24 * time.Hour)

	_, overdueID := f.seedInstallment(t, dueAt, 0, model.OverdueInstallmentStatus)
	_, canceledID := f.seedInstallment(t, dueAt, 0, model.CanceledInstallmentStatus)
	_, unrequestedID := f.seedInstallment(t, dueAt, 0, model.ScheduledInstallmentStatus)

	contractOf := func(id model.InstallmentID) model.ContractID {
		var contractID model.ContractID
		require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT contract_id FROM installments WHERE id=$1`, id).Scan(&contractID))

		return contractID
	}

	list := func(contractIDs []model.ContractID) []model.Installment {
		var rows []model.Installment
		err := f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
			installmentQ := installmentrp.New().Conn(c)

			listed, listErr := installmentQ.ListUnpaidByContractIDs(ctx, contractIDs)
			if listErr != nil {
				return listErr
			}

			rows = listed

			return nil
		})
		require.NoError(t, err)

		return rows
	}

	empty := list(nil)
	require.NotNil(t, empty)
	require.Empty(t, empty)

	rows := list([]model.ContractID{contractOf(overdueID), contractOf(canceledID)})
	require.Len(t, rows, 1)
	require.Equal(t, overdueID, rows[0].ID)
	require.NotEqual(t, unrequestedID, rows[0].ID)
}

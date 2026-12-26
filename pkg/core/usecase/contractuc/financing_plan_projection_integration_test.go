//go:build development && integration

package contractuc

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
)

func TestPostgreSQLCustomerContractProjectsHistoricalFinancingPlan(t *testing.T) {
	f := newActivationFixture(t, true)
	f.exec(
		t,
		`INSERT INTO financing_plan_versions (
			id, plan_id, version, installment_count, initial_payment_required,
			schedule, created_by, created_at, published_at, published_by
		) SELECT $1, plan_id, 2, 4, false,
			'{"installments":[{"sequence":1,"due_kind":"months_after_purchase","months":1},
			{"sequence":2,"due_kind":"months_after_purchase","months":2},
			{"sequence":3,"due_kind":"months_after_purchase","months":3},
			{"sequence":4,"due_kind":"months_after_purchase","months":4}]}'::jsonb,
			created_by, now(), now(), published_by
		  FROM financing_plan_versions WHERE id = $2`,
		uuid.New(),
		financingplanfixture.PayIn3VersionID,
	)
	f.exec(t, `UPDATE financing_plans SET current_version=2 WHERE id=$1`, financingplanfixture.PayIn3PlanID)

	customerID := model.CustomerID(f.customer)
	contracts := contractrp.New()
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		contractQ := contracts.Conn(conn)
		contract, err := contractQ.GetByIDAndCustomerID(ctx, model.ContractID(f.contract), customerID)
		require.NoError(t, err)
		require.Equal(t, "pay_in_3", contract.FinancingPlanCode)
		require.Equal(t, 1, contract.FinancingPlanVersion)
		require.Equal(t, 3, contract.FinancingPlanInstallmentCount)
		require.False(t, contract.FinancingInitialPayment)

		list, err := contractQ.ListActiveByCustomerID(ctx, customerID, pagination.KeysetRequest{Limit: 10})
		require.NoError(t, err)
		require.Len(t, list, 1)
		require.Equal(t, contract.FinancingPlanCode, list[0].FinancingPlanCode)
		require.Equal(t, contract.FinancingPlanVersion, list[0].FinancingPlanVersion)
		require.False(t, list[0].FinancingInitialPayment)

		return nil
	}))
}

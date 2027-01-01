//go:build development && integration

package invariants

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/paymentview"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// The generated UUID and the Go projection must agree for real PostgreSQL.
// The repository lookup cannot use another customer's payment identifier.
func TestLogicalCheckoutPaymentIdentity(t *testing.T) {
	f := newFixture(t, true)
	logicalID := paymentview.CheckoutID(model.ContractID(f.contract))
	var actual uuid.UUID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, "SELECT checkout_payment_id FROM contracts WHERE id=$1", f.contract).Scan(&actual))
	require.Equal(t, logicalID, actual)
	require.NotEqual(t, f.contract, actual)
	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := contractrp.New().Tx(tx)
			row, err := q.GetByCheckoutPaymentIDAndCustomerID(ctx, actual, model.CustomerID(f.customer))
			require.NoError(t, err)
			require.Equal(t, f.contract, row.ID.UUID())
			_, err = q.GetByCheckoutPaymentIDAndCustomerID(ctx, actual, model.CustomerID(uuid.New()))
			require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
			return nil
		})
	}))
}

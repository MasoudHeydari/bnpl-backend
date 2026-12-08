package creditallocationuc

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/commandreceiptfixture"
)

func TestNewRequiresCommandReceiptRepository(t *testing.T) {
	t.Parallel()

	pool := mock.NewPool(t)
	allocation := mock.NewCreditAllocation(t)
	clk := adapterclock.NewFixed(time.Unix(0, 0), time.UTC)
	outbox := mock.NewOutbox(t)
	idGenerator := uuidgen.New()
	receipts := commandreceiptfixture.New()
	for _, tt := range []struct {
		name      string
		receipts  repo.CommandReceipts
		wantError string
	}{
		{name: "missing command receipt repository", wantError: "command receipt repository is required"},
		{name: "valid allocation use case", receipts: receipts},
	} {
		t.Run(tt.name, func(t *testing.T) {
			uc, err := New(
				pool,
				allocation,
				clk,
				outbox,
				idGenerator,
				"audit",
				1,
				tt.receipts,
			)
			if tt.wantError != "" {
				require.ErrorContains(t, err, tt.wantError)
				require.Nil(t, uc)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, uc)
		})
	}
}

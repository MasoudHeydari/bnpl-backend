//go:build development && integration

package merchantsettlementuc

import (
	"testing"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
)

func TestPointSettlementDurableReplayPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	verifyPointSettlementLifecycle(t, f.pool, commandreceiptrp.New())
}

//go:build development && integration

package merchantsettlementuc

import (
	"testing"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
)

func TestPointSettlementDurableReplayPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	verifyPointSettlementLifecycle(t, f.pool, commandreceiptrp.New(), financialcommandexecutionrp.New())
}

func TestPointSettlementSharedPositionEntitlementFencingPostgreSQL(t *testing.T) {
	f := newPGSettlementFixture(t, settlementTwoMonths)
	verifySharedPositionEntitlementFencing(t, f.pool, commandreceiptrp.New(), financialcommandexecutionrp.New())
}

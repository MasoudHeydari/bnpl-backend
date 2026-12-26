package merchanteligibilityuc_test

import "github.com/parstis/bnpl-backend/test/support/commandreceiptfixture"

func newTestCommandReceipts() *commandreceiptfixture.Store {
	return commandreceiptfixture.New()
}

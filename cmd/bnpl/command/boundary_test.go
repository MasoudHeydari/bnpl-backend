package command

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRuntimeHasNoDatabaseAdministrationCommands(t *testing.T) {
	for _, name := range []string{"db", "migrate", "init-dev", "init-prod", "ownership", "privileges", "policy-assignment"} {
		cmd, _, e := rootCmd.Find([]string{name})
		require.True(t, e != nil || cmd == rootCmd, name)
	}
}

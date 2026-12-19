package bootstrap

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
)

func TestDevelopmentSimulatorDoesNotBindWhenDisabled(t *testing.T) {
	t.Parallel()

	app := &App{Config: &config.Config{}}
	server, listener, err := app.newDevelopmentSimulatorHTTPServer()
	require.NoError(t, err)
	require.Nil(t, server)
	require.Nil(t, listener)
}

func TestDevelopmentSimulatorCannotBindInForbiddenRuntime(t *testing.T) {
	t.Parallel()

	for _, env := range []string{"production", "staging", "invalid"} {
		t.Run(env, func(t *testing.T) {
			app := &App{Config: &config.Config{
				Runtime: config.Runtime{
					Environment:        env,
					DevelopmentControl: config.DevelopmentControl{Enabled: true},
				},
			}}
			server, listener, err := app.newDevelopmentSimulatorHTTPServer()
			require.Error(t, err)
			require.Nil(t, server)
			require.Nil(t, listener)
		})
	}
}

package migrationsuc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestValidateInitDBDependencies(t *testing.T) {
	for _, env := range []model.RuntimeEnvironment{model.DevelopmentRuntimeEnvironment, model.ProductionRuntimeEnvironment} {
		t.Run(string(env), func(t *testing.T) {
			require.ErrorContains(t, NewInitDB(nil, env, nil).Validate(), "schema settings")
			// Query logging is optional. Its adapter validates the logger when
			// logging is enabled; schema startup validation must not require it.
			require.NoError(t, NewInitDB(mock.NewSchemaSettings(t), env, nil).Validate())
		})
	}
}

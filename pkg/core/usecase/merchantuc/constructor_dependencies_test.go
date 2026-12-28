package merchantuc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/mock"
)

func TestValidateRequiredMerchantDependencies(t *testing.T) {
	cases := []struct {
		name string
		omit func(*UseCase)
	}{
		{"pool", func(u *UseCase) { u.pool = nil }},
		{"merchant profile repository", func(u *UseCase) { u.merchantProfile = nil }},
		{"merchant outlet repository", func(u *UseCase) { u.outlet = nil }},
		{"contract repository", func(u *UseCase) { u.contract = nil }},
		{"complete configuration", nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := New(mock.NewPool(t), mock.NewMerchantProfile(t), mock.NewMerchantOutlet(t), mock.NewContract(t))
			if tc.omit == nil {
				require.NoError(t, u.Validate())
				return
			}

			tc.omit(u)
			require.ErrorContains(t, u.Validate(), tc.name)
		})
	}
}

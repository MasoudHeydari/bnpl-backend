package contractuc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/contractfixture"
)

type contractGuaranteeEvidenceStub struct {
	contractfixture.PersonalCreditUsage
	resolve func(context.Context, repo.Tx, model.CustomerID, model.Currency, time.Time) (*model.AgreementID, error)
}

func (s contractGuaranteeEvidenceStub) ResolveGuaranteeForCheckout(ctx context.Context, tx repo.Tx, id model.CustomerID, currency model.Currency, at time.Time) (*model.AgreementID, error) {
	return s.resolve(ctx, tx, id, currency, at)
}

func TestContractAdmissionRequiresExactGuaranteeEvidenceInWriteTransaction(t *testing.T) {
	t.Parallel()

	frozenID := model.AgreementID(uuid.New())
	successor := model.AgreementID(uuid.New())
	missing := purchasegate.NewBlockedError(purchasegate.ReasonGuaranteeMissing)
	for _, tc := range []struct {
		name          string
		frozen        *model.AgreementID
		current       *model.AgreementID
		resolverError error
		wantError     error
	}{
		{name: "personal preserves absence"},
		{name: "organizational uses frozen governing ID", frozen: &frozenID, current: &frozenID},
		{name: "missing or revoked organizational guarantee", frozen: &frozenID, resolverError: missing, wantError: missing},
		{name: "replacement cannot originate original offer", frozen: &frozenID, current: &successor, wantError: merchantadmission.ErrDenied},
		{name: "organizational scope cannot reuse personal offer", current: &successor, wantError: merchantadmission.ErrDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tx := mock.NewTx(t)
			now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
			customerID := model.CustomerID(uuid.New())
			allocation := model.CheckoutDecisionAllocation{
				CustomerID:           customerID,
				Currency:             model.IRRCurrency,
				GuaranteeAgreementID: tc.frozen,
			}
			resolved := false
			admitted := false
			uc := &UseCase{
				clock: adapterclock.NewFixed(now, time.UTC),
				newCreditUsageGuard: contractGuaranteeEvidenceStub{
					resolve: func(_ context.Context, gotTx repo.Tx, id model.CustomerID, currency model.Currency, at time.Time) (*model.AgreementID, error) {
						require.Same(t, tx, gotTx)
						require.Equal(t, customerID, id)
						require.Equal(t, model.IRRCurrency, currency)
						require.Equal(t, now, at)
						resolved = true

						return tc.current, tc.resolverError
					},
				},
				merchantAdmission: contractfixture.Admission{
					Check: func(_ context.Context, gotTx repo.Tx, frozen model.CheckoutDecisionAllocation, _ extmerchant.AdmissionEvidence) (model.MerchantProfile, error) {
						require.Same(t, tx, gotTx)
						require.True(t, resolved)
						require.Equal(t, allocation, frozen)
						admitted = true

						return model.MerchantProfile{}, nil
					},
				},
			}
			_, err := uc.requireMerchantAdmission(
				context.Background(),
				tx,
				CreateContractInput{},
				allocation,
			)
			require.ErrorIs(t, err, tc.wantError)
			require.True(t, resolved)
			require.Equal(t, tc.wantError == nil, admitted)
		})
	}
}

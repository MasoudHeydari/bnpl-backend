package contractuc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	checkoutv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
	checkoutv2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v2"
)

func feeCharge(installmentID model.InstallmentID, amount uint64) model.InstallmentCharge {
	return model.InstallmentCharge{
		ID:            model.InstallmentChargeID(uuid.New()),
		InstallmentID: installmentID,
		ChargeType:    model.BNPLFeeInstallmentChargeType,
		ChargeStatus:  model.OfferedInstallmentChargeStatus,
		PayerType:     model.CustomerInstallmentChargePayerType,
		RecipientType: model.PlatformInstallmentChargeRecipientType,
		AmountMinor:   amount,
		Currency:      model.IRRCurrency,
	}
}

// A non-zero first-installment fee is carried through the payment attempt
// snapshot, the payable-now aggregate, and the contract plan without touching
// principal, exposure, or merchant-entitlement cash.
func TestFirstInstallmentFee_SnapshotPayableAndPlanAreConsistent(t *testing.T) {
	t.Parallel()

	first := model.Installment{
		ID:                   model.InstallmentID(uuid.New()),
		Currency:             model.IRRCurrency,
		InstallmentOrder:     1,
		PrincipalAmountMinor: 25_000,
		UpfrontAmountMinor:   25_000,
		BaseFeeAmountMinor:   500,
		TotalAmountMinor:     50_500,
		Status:               model.OfferedInstallmentStatus,
	}
	charges := []model.InstallmentCharge{feeCharge(first.ID, 500)}

	items, err := model.BuildPaymentAttemptItems(first, charges)
	require.NoError(t, err)

	payable, ok := model.PayableAmountFromItems(items)
	require.True(t, ok)
	require.Equal(t, uint64(50_500), payable)
	require.Equal(t, first.TotalAmountMinor, payable)

	require.NoError(t, validateCheckoutPaymentAttemptSnapshot(first, charges, items))
	require.NoError(t, validateFirstInstallmentFeeSnapshot(first, charges))

	plan, err := buildContractPlan(
		checkoutv1.New(),
		model.CheckoutDecisionAllocation{
			RequestedAmountMinor:        125_000,
			ApprovedFinancedAmountMinor: 100_000,
			UpfrontAmountMinor:          25_000,
		},
		first,
	)
	require.NoError(t, err)
	require.Equal(t, payable, plan.InitialPaymentAmountMinor)
	require.Equal(t, uint64(500), plan.InitialPaymentFeeAmountMinor)
	require.Equal(t, uint64(50_000), plan.CollectedCashAmountMinor)
	require.Equal(t, uint64(75_000), plan.ActiveExposureAmountMinor)
	require.Equal(t, uint64(75_000), plan.ReceivableAmountMinor)
}

func TestValidateFirstInstallmentFeeSnapshot_RejectsMismatchAndNonCustomerPayer(t *testing.T) {
	t.Parallel()

	first := model.Installment{
		ID:                 model.InstallmentID(uuid.New()),
		BaseFeeAmountMinor: 500,
	}

	// Fee snapshot without the matching bnpl_fee charge would silently drop
	// the fee from the customer payable amount.
	require.Error(t, validateFirstInstallmentFeeSnapshot(first, nil))
	require.Error(t, validateFirstInstallmentFeeSnapshot(first, []model.InstallmentCharge{feeCharge(first.ID, 400)}))

	merchantPaid := feeCharge(first.ID, 500)
	merchantPaid.PayerType = model.MerchantInstallmentChargePayerType
	require.Error(t, validateFirstInstallmentFeeSnapshot(first, []model.InstallmentCharge{merchantPaid}))

	require.NoError(t, validateFirstInstallmentFeeSnapshot(first, []model.InstallmentCharge{feeCharge(first.ID, 500)}))

	// Zero fee with no fee charge stays valid.
	zero := model.Installment{ID: model.InstallmentID(uuid.New())}
	require.NoError(t, validateFirstInstallmentFeeSnapshot(zero, nil))
}

// Activation-time due-date finalization must replay the decision-time fee
// snapshot instead of dropping it or re-resolving policy.
func TestFinalizeOfferedInstallmentDueDates_PreservesFeeSnapshot(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	activationAt := time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)
	selected := checkoutv2.New()

	contractRow := model.Contract{
		ID:                          model.ContractID(uuid.New()),
		ApprovedFinancedAmountMinor: 90_000,
		InstallmentCount:            3,
	}

	// 30_000 principal each. Non-zero first fee (900) plus later fees (300).
	fees := []uint64{900, 300, 300}
	installments := make([]model.Installment, 0, 3)

	for order := 1; order <= 3; order++ {
		installments = append(installments, model.Installment{
			ID:                   model.InstallmentID(uuid.New()),
			InstallmentOrder:     order,
			PrincipalAmountMinor: 30_000,
			BaseFeeAmountMinor:   fees[order-1],
			TotalAmountMinor:     30_000 + fees[order-1],
			Status:               model.OfferedInstallmentStatus,
		})
	}

	installmentQ := mock.NewInstallmentTxQueryer(t)
	installmentQ.EXPECT().
		UpdateOfferedDueAt(ctx, testifymock.Anything, testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(
			_ context.Context,
			id model.InstallmentID,
			dueAt time.Time,
			_ time.Time,
		) (model.Installment, error) {
			for _, installment := range installments {
				if installment.ID == id {
					installment.DueAt = dueAt

					return installment, nil
				}
			}

			return model.Installment{}, nil
		}).
		Times(3)

	plan, err := buildContractPlan(
		selected,
		model.CheckoutDecisionAllocation{
			RequestedAmountMinor:        contractRow.ApprovedFinancedAmountMinor,
			ApprovedFinancedAmountMinor: contractRow.ApprovedFinancedAmountMinor,
		},
		installments[0],
	)
	require.NoError(t, err)

	updated, err := finalizeOfferedInstallmentDueDatesAtActivation(
		ctx,
		installmentQ,
		selected,
		contractRow,
		installments,
		plan,
		activationAt,
		activationAt,
	)
	require.NoError(t, err)
	require.Len(t, updated, 3)
	require.Equal(t, uint64(900), updated[0].BaseFeeAmountMinor)
	require.Equal(t, uint64(30_900), updated[0].TotalAmountMinor)
	require.False(t, updated[0].DueAt.IsZero())
}

func TestFinalizeOfferedInstallmentDueDates_RejectsFeeSnapshotWithWrongTotal(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	activationAt := time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)
	selected := checkoutv2.New()

	contractRow := model.Contract{
		ID:                          model.ContractID(uuid.New()),
		ApprovedFinancedAmountMinor: 90_000,
		InstallmentCount:            3,
	}

	installments := make([]model.Installment, 0, 3)

	for order := 1; order <= 3; order++ {
		installments = append(installments, model.Installment{
			ID:                   model.InstallmentID(uuid.New()),
			InstallmentOrder:     order,
			PrincipalAmountMinor: 30_000,
			BaseFeeAmountMinor:   300,
			// Total omits the fee: snapshot economics are inconsistent.
			TotalAmountMinor: 30_000,
			Status:           model.OfferedInstallmentStatus,
		})
	}

	installmentQ := mock.NewInstallmentTxQueryer(t)

	_, err := finalizeOfferedInstallmentDueDatesAtActivation(
		ctx,
		installmentQ,
		selected,
		contractRow,
		installments,
		checkout.ContractPlan{},
		activationAt,
		activationAt,
	)
	require.Error(t, err)
}

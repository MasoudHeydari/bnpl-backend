package decisionuc_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/event/audit"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	checkoutv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
)

// TestCreate_Approved_CustomerFinancingFeeIncludesFirstInstallment proves a
// non-zero first-installment customer fee is evaluated on installment
// principal, persisted in base_fee_amount_minor, and materialized as a
// customer-paid bnpl_fee charge for installment #1 as well as later ones.
func TestCreate_Approved_CustomerFinancingFeeIncludesFirstInstallment(t *testing.T) {
	t.Parallel()

	ctx := testRequestContext()
	now := time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)
	deps := newCreateDeps(t, now)
	deps.customerFee = &customerFeeRates{first: 200, subsequent: 100}

	externalSubjectID, posGpsID, customerProfile, merchantProfile, branch, creditAccount := eligibleFixtures(now)
	decisionID := model.DecisionID(uuid.New())
	expiresAt := now.Add(checkoutv1.New().Terms().DecisionTTL)

	deps.expectPeekOutlet(t, ctx, posGpsID, branch, nil)
	deps.expectConnTx(ctx)
	deps.expectTxBindings()
	deps.decisionTx.EXPECT().GetByIdempotencyKey(ctx, testifymock.Anything).
		Return(model.Decision{}, cerr.ResourceNotFound(errors.New("missing"))).Once()
	deps.customerProfileTx.EXPECT().LockByExternalSubjectID(ctx, externalSubjectID).Return(customerProfile, nil).Once()
	deps.merchantOutletTx.EXPECT().LockByPosGpsID(ctx, posGpsID).Return(branch, nil).Once()
	deps.merchantProfileTx.EXPECT().LockByMerchantID(ctx, branch.ExternalMerchantID).Return(merchantProfile, nil).Once()
	deps.expectMerchantCreditKindEnabled(ctx, merchantProfile.ID, model.PayInInstallmentsCreditKind)
	deps.creditAccountTx.EXPECT().GetByCustomerIDAndCurrency(
		ctx, customerProfile.ID, model.IRRCurrency,
	).Return(creditAccount, nil).Once()

	deps.decisionTx.EXPECT().Create(
		ctx,
		model.ContractApprovalDecisionType,
		model.CheckoutKeyDecisionTargetType,
		testifymock.Anything,
		model.ApprovedDecisionOutcome,
		[]string{model.ApprovedFullFinancingDecisionReason},
		"checkout_contract_approval",
		"v1",
		model.IRJurisdiction,
		model.SystemDecisionActorType,
		(*uuid.UUID)(nil),
		(*model.DecisionID)(nil),
		(*time.Time)(nil),
		testifymock.Anything,
		now,
		now,
		testifymock.Anything,
		testifymock.Anything,
	).Return(model.Decision{
		ID:             decisionID,
		Type:           model.ContractApprovalDecisionType,
		Outcome:        model.ApprovedDecisionOutcome,
		ReasonCodes:    []string{model.ApprovedFullFinancingDecisionReason},
		DecidedAt:      now,
		PolicyID:       "checkout_contract_approval",
		PolicyVersion:  "v1",
		ActorType:      model.SystemDecisionActorType,
		IdempotencyKey: "checkout-key",
		ExpiresAt:      &expiresAt,
	}, nil).Once()

	allocation := model.CheckoutDecisionAllocation{
		DecisionID:                  decisionID,
		CheckoutKey:                 "checkout-key",
		CustomerID:                  customerProfile.ID,
		MerchantProfileID:           merchantProfile.ID,
		MerchantOutletID:            &branch.ID,
		RequestedAmountMinor:        100_000,
		ApprovedFinancedAmountMinor: 100_000,
		UpfrontAmountMinor:          0,
		AvailableCreditMinor:        500_000,
		Currency:                    model.IRRCurrency,
		InstallmentCount:            4,
		FinancingPlanCode:           "pay_in_4_upfront",
		ExpiresAt:                   expiresAt,
	}
	deps.allocationTx.EXPECT().Create(
		ctx,
		decisionID,
		"checkout-key",
		customerProfile.ID,
		merchantProfile.ID,
		&branch.ID,
		model.POSPurchaseChannel,
		posGpsID.UUID(),
		(*string)(nil),
		uint64(100_000),
		uint64(100_000),
		uint64(0),
		uint64(500_000),
		model.IRRCurrency,
		4,
		testifymock.Anything,
		testifymock.Anything,
		"checkout_full_financing_only",
		"v1",
		testifymock.Anything,
		now,
	).Return(allocation, nil).Once()

	type persistedInstallment struct {
		principal uint64
		fee       uint64
		total     uint64
	}

	persisted := make(map[int]persistedInstallment, 4)
	installmentIDs := make(map[int]model.InstallmentID, 4)

	for order := 1; order <= 4; order++ {
		order := order
		installmentID := model.InstallmentID(uuid.New())
		installmentIDs[order] = installmentID

		deps.installmentTx.EXPECT().Create(
			ctx,
			decisionID,
			(*model.ContractID)(nil),
			allocation.CustomerID,
			allocation.MerchantProfileID,
			allocation.MerchantOutletID,
			order,
			allocation.Currency,
			testifymock.Anything,
			testifymock.Anything,
			testifymock.Anything,
			testifymock.Anything,
			testifymock.Anything,
			testifymock.Anything,
			testifymock.Anything,
			testifymock.Anything,
			testifymock.Anything,
			model.OfferedInstallmentStatus,
			uint64(0),
			(*time.Time)(nil),
			now,
			now,
		).RunAndReturn(func(
			_ context.Context,
			_ model.DecisionID,
			_ *model.ContractID,
			_ model.CustomerID,
			_ model.MerchantProfileID,
			_ *model.MerchantOutletID,
			installmentOrder int,
			currency model.Currency,
			principal uint64,
			upfront uint64,
			baseFee uint64,
			total uint64,
			dueAt time.Time,
			_ uint,
			_ string,
			_ string,
			_ uint,
			status model.InstallmentStatus,
			_ uint64,
			_ *time.Time,
			_ time.Time,
			_ time.Time,
		) (model.Installment, error) {
			persisted[installmentOrder] = persistedInstallment{principal: principal, fee: baseFee, total: total}

			return model.Installment{
				ID:                   installmentID,
				DecisionID:           decisionID,
				CustomerID:           allocation.CustomerID,
				MerchantProfileID:    allocation.MerchantProfileID,
				MerchantOutletID:     allocation.MerchantOutletID,
				InstallmentOrder:     installmentOrder,
				Currency:             currency,
				PrincipalAmountMinor: principal,
				UpfrontAmountMinor:   upfront,
				BaseFeeAmountMinor:   baseFee,
				TotalAmountMinor:     total,
				DueAt:                dueAt,
				Status:               status,
			}, nil
		}).Once()
	}

	chargeByInstallment := make(map[model.InstallmentID]uint64, 4)
	chargeMetadata := make(map[model.InstallmentID]json.RawMessage, 4)

	deps.installmentChargeTx.EXPECT().Create(
		ctx,
		testifymock.Anything,
		model.InstallmentChargeType(model.BNPLFeeInstallmentChargeType),
		model.InstallmentChargeStatus(model.OfferedInstallmentChargeStatus),
		testifymock.Anything,
		model.IRRCurrency,
		model.CustomerInstallmentChargePayerType,
		model.PlatformInstallmentChargeRecipientType,
		"checkout_contract_approval",
		"v1",
		now,
		testifymock.Anything,
		(*time.Time)(nil),
		testifymock.Anything,
		now,
		now,
	).RunAndReturn(func(
		_ context.Context,
		installmentID model.InstallmentID,
		chargeType model.InstallmentChargeType,
		chargeStatus model.InstallmentChargeStatus,
		amountMinor uint64,
		currency model.Currency,
		payerType model.InstallmentChargePayerType,
		recipientType model.InstallmentChargeRecipientType,
		policyID string,
		policyVersion string,
		_ time.Time,
		_ *time.Time,
		_ *time.Time,
		metadata json.RawMessage,
		_ time.Time,
		_ time.Time,
	) (model.InstallmentCharge, error) {
		chargeByInstallment[installmentID] = amountMinor
		chargeMetadata[installmentID] = metadata

		return model.InstallmentCharge{
			ID:            model.InstallmentChargeID(uuid.New()),
			InstallmentID: installmentID,
			ChargeType:    chargeType,
			ChargeStatus:  chargeStatus,
			AmountMinor:   amountMinor,
			Currency:      currency,
			PayerType:     payerType,
			RecipientType: recipientType,
			PolicyID:      policyID,
			PolicyVersion: policyVersion,
			Metadata:      metadata,
		}, nil
	}).Times(4)

	deps.expectAuditOutbox(t, ctx, "audit-fee", decisionID, externalSubjectID, audit.SucceededOutcome)

	output, err := deps.newUseCase(t).Create(ctx, decisionuc.CreateInput{
		CheckoutKey:       "checkout-key",
		ExternalSubjectID: externalSubjectID,
		PurchaseContext: decisionuc.PurchaseContext{
			Channel:          model.POSPurchaseChannel,
			ExternalPosGpsID: posGpsID,
		},
		CreditKind:           model.PayInInstallmentsCreditKind,
		RequestedAmountMinor: 100_000,
		Currency:             model.IRRCurrency,
	})
	require.NoError(t, err)
	require.NotNil(t, output.InstallmentOffer)

	// 200 bps of 25_000 = 500 on installment #1; 100 bps = 250 afterwards.
	require.Equal(t, uint64(500), persisted[1].fee)
	require.Equal(t, uint64(25_500), persisted[1].total)

	for order := 2; order <= 4; order++ {
		require.Equal(t, uint64(250), persisted[order].fee, "installment %d", order)
		require.Equal(t, uint64(25_250), persisted[order].total, "installment %d", order)
	}

	// Financed principal and credit allocation never include the customer fee.
	require.Equal(t, uint64(100_000), output.ApprovedFinancedAmountMinor)

	var principalSum uint64
	for order := 1; order <= 4; order++ {
		principalSum += persisted[order].principal

		require.Equal(t, persisted[order].fee, chargeByInstallment[installmentIDs[order]], "installment %d charge", order)
	}

	require.Equal(t, uint64(100_000), principalSum)

	// Payable now is installment #1 principal + first fee; the fee is customer-paid.
	require.Equal(t, uint64(25_500), output.InstallmentOffer.PayableNowAmountMinor)
	require.Equal(t, uint64(101_250), output.InstallmentOffer.TotalPayableAmountMinor)
	require.Len(t, output.InstallmentOffer.InstallmentCharges, 4)

	var metadata struct {
		Source                 string `json:"source"`
		InstallmentOrder       int    `json:"installment_order"`
		RateBPS                int    `json:"rate_bps"`
		FeeBasePrincipalMinor  uint64 `json:"fee_base_principal_minor"`
		FeeBaseExcludesUpfront bool   `json:"fee_base_excludes_upfront"`
		FeePolicyID            string `json:"fee_policy_id"`
	}

	require.NoError(t, json.Unmarshal(chargeMetadata[installmentIDs[1]], &metadata))
	require.Equal(t, "customer_financing_fee", metadata.Source)
	require.Equal(t, 1, metadata.InstallmentOrder)
	require.Equal(t, 200, metadata.RateBPS)
	require.Equal(t, uint64(25_000), metadata.FeeBasePrincipalMinor)
	require.True(t, metadata.FeeBaseExcludesUpfront)
	require.Equal(t, "customer_financing_fee_test", metadata.FeePolicyID)
}

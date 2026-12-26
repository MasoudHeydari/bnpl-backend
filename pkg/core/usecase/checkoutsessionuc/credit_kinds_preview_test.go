package checkoutsessionuc

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/calendar/jalali"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	checkoutcatalog "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	checkoutv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/decisionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// Hosted GET owns credit_options after customer bind. Partner Create must not
// return customer credit facts; those stay on the Hosted boundary.
func TestCreatePartner_DoesNotReturnCreditKindsPreview(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(0, 3)
	h.expectActiveMerchant()
	h.expectKeyNotFound()

	previous := h.session(
		withStatus(model.ExpiredCheckoutSessionStatus),
		func(s *model.CheckoutSession) { s.IdempotencyKey = "attempt-0" },
	)
	h.expectPartnerOrderLookup(previous)

	created := h.expectNewAttemptCreated()
	created.SelectedCreditKind = ""
	created.PreferredCreditKind = ""
	unbound := created
	bound := created
	bound.CustomerID = &h.customerID
	h.expectPartnerCreateCustomerBind(unbound, bound)

	output, err := h.uc.CreatePartner(h.ctx, h.partnerRequest())
	require.NoError(t, err)
	require.Equal(t, CreateResultCreated, output.Result)
	require.Equal(t, model.OpenCheckoutSessionStatus, output.Session.Status)
	// Partner Create response has no credit_kinds / Offer surface.
	require.Empty(t, h.decisions.calls)
}

// differingCheckoutPreviewPolicy spies on the terms actually rendered by the
// preview; its terms deliberately differ from the compiled catalog.
type differingCheckoutPreviewPolicy struct {
	checkout.Policy
	terms checkout.Terms
}

func (p differingCheckoutPreviewPolicy) Terms() checkout.Terms { return p.terms }

func TestCreditKindsPreview_UsesResolvedFinancingPlanAndDoesNotFallback(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(1, 1)

	session := h.session(func(s *model.CheckoutSession) {
		s.PurchaseChannel = model.PaymentLinkPurchaseChannel
	})
	profile := h.customerProfile()
	profile.CreditOwnerID = model.CreditOwnerID(uuid.New())

	customerRepo := mock.NewCustomerProfile(t)
	customerQ := mock.NewCustomerProfileTxQueryer(t)
	customerRepo.EXPECT().Tx(h.tx).Return(customerQ).Once()
	customerQ.EXPECT().GetByExternalCustomerID(h.ctx, profile.ExternalCustomerID).Return(profile, nil).Once()
	h.uc.customerProfile = customerRepo
	h.expectHostedPreviewMerchant()

	accountRepo := mock.NewCreditAccount(t)
	accountQ := mock.NewCreditAccountProductTxQueryer(t)
	accountRepo.EXPECT().Tx(h.tx).Return(accountQ).Once()
	accountQ.EXPECT().GetByCustomerIDCurrencyAndKind(
		h.ctx,
		profile.ID,
		session.Currency,
		model.PayInInstallmentsCreditKind,
	).Return(model.CreditAccount{
		LimitAmountMinor: session.RequestedAmountMinor,
		Currency:         session.Currency,
		Status:           model.ActiveCreditAccountStatus,
	}, nil).Once()
	accountQ.EXPECT().GetByCustomerIDCurrencyAndKind(
		h.ctx,
		profile.ID,
		session.Currency,
		model.PayNextMonthCreditKind,
	).Return(model.CreditAccount{}, cerr.ResourceNotFound(nil)).Once()
	cutoff, err := jalali.StartOfFollowingTehranMonth(h.now)
	require.NoError(t, err)
	accountQ.EXPECT().HasUnpaidMonthlyCycleBefore(h.ctx, profile.ID, session.Currency, cutoff).
		Return(false, nil).Once()
	h.uc.creditAccount = accountRepo

	compiled, err := h.uc.checkoutPolicies.Resolve(checkoutcatalog.DefaultRef())
	require.NoError(t, err)
	currentTerms := compiled.Terms()
	currentTerms.InstallmentCount = 6
	currentTerms.FinancingPlan = model.FinancingPlanPresentation{
		Code: "merchant_in_six_upfront", Version: 3, InstallmentCount: 6, InitialPaymentRequired: true,
	}

	currentTerms.FinancingMode = checkout.FullFinancingOnly
	var kinds []model.CreditKind
	h.decisions.preview = func(input decisionuc.CheckoutFinancingPreviewInput) (checkout.Policy, error) {
		kinds = append(kinds, input.Kind)
		require.Equal(t, profile.CreditOwnerID, input.OwnerID)
		require.Equal(t, session.MerchantProfileID, input.MerchantID)
		require.Equal(t, session.Currency, input.Currency)
		require.Equal(t, session.RequestedAmountMinor, input.Amount)
		require.Equal(t, model.PaymentLinkPurchaseChannel, input.Channel)

		if input.Kind == model.PayNextMonthCreditKind {
			return nil, policymanagementuc.ErrNoEligibleCheckoutFinancingPlan
		}

		return differingCheckoutPreviewPolicy{Policy: compiled, terms: currentTerms}, nil
	}

	got, err := h.uc.buildCreditKindsPreview(h.ctx, session, profile.ExternalCustomerID)
	require.NoError(t, err)
	require.Equal(t, checkoutPreviewKinds(), kinds)
	require.Len(t, got, 2)
	require.True(t, got[0].Available)
	require.Equal(t, currentTerms.InstallmentCount, got[0].InstallmentCount)
	require.Equal(t, currentTerms.FinancingPlan, got[0].FinancingPlan)
	require.False(t, got[1].Available)
	require.Zero(t, got[1].InstallmentCount)
	require.Equal(t, "POLICY_NOT_CONFIGURED", got[1].Reason.Code)
}

func TestCreditKindsPreview_EvaluatorAndAdvisoryCapacity(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		kind          model.CreditKind
		cap           uint64
		merchantLimit uint64
		accountErr    error
		expired       bool
		priorCycle    bool
		creditBlock   *CreditKindPreviewReason
		policyErr     error
		feeErr        error
		wantReason    string
		wantAvailable bool
		wantRemaining uint64
		wantSpendable uint64
	}{
		{
			name: "eligible result agrees with authoritative evaluator", wantAvailable: true,
			wantRemaining: 100_000_000, wantSpendable: 100_000_000,
		},
		{
			name: "policy cap blocks purchase but does not consume product balance", cap: 50_000_000,
			wantReason: "CREDIT_PURCHASE_NOT_ALLOWED", wantRemaining: 100_000_000, wantSpendable: 100_000_000,
		},
		{
			name: "merchant maximum blocks otherwise eligible financing", merchantLimit: 50_000_000,
			wantReason: "CREDIT_PURCHASE_NOT_ALLOWED", wantRemaining: 100_000_000, wantSpendable: 100_000_000,
		},
		{
			name: "missing account", accountErr: cerr.ResourceNotFound(nil), wantReason: "CREDIT_NOT_ASSIGNED",
		},
		{
			name: "expired account", expired: true, wantReason: "CREDIT_ACCOUNT_UNUSABLE",
		},
		{
			name: "monthly cycle keeps remaining and clears spendable", kind: model.PayNextMonthCreditKind, priorCycle: true,
			wantReason: model.MonthlyPreviousCycleUnpaidDecisionReason, wantRemaining: 100_000_000,
		},
		{
			name:        "global restriction keeps real remaining but clears spendable",
			creditBlock: &CreditKindPreviewReason{Code: "CREDIT_PURCHASE_NOT_ALLOWED"},
			wantReason:  "CREDIT_PURCHASE_NOT_ALLOWED", wantRemaining: 100_000_000,
		},
		{
			name: "ineligible channel or plan", policyErr: policymanagementuc.ErrNoEligibleCheckoutFinancingPlan,
			wantReason: "POLICY_NOT_CONFIGURED", wantRemaining: 100_000_000, wantSpendable: 100_000_000,
		},
		{
			name:      "required commercial policy unavailable",
			policyErr: cerr.ServiceUnavailable(dynamicpolicy.ErrNotConfigured),
		},
		{
			name: "technical policy lookup error", policyErr: errors.New("policy store unavailable"),
		},
		{
			name: "mandatory customer fee missing", feeErr: dynamicpolicy.ErrNotConfigured,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			s := h.session()
			customer := h.customerProfile()
			merchant := model.MerchantProfile{
				ID: h.merchantPID, ExternalMerchantID: h.merchantID, Status: model.ActiveMerchantStatus,
				Currencies: []model.Currency{s.Currency}, Currency: s.Currency, MaxAmountMinor: test.merchantLimit,
			}
			outlet := model.MerchantOutlet{Status: model.ActiveOutletStatus, ExternalMerchantID: h.merchantID}
			kind := model.EffectiveCreditKind(test.kind)
			account := model.CreditAccount{
				Currency: s.Currency, Status: model.ActiveCreditAccountStatus, LimitAmountMinor: 100_000_000,
			}
			if test.expired {
				account.ExpiresAt = new(h.now.Add(-time.Second))
			}

			facts := checkout.EligibilityInput{
				Now: h.now, CustomerProfile: customer, MerchantProfile: merchant, MerchantOutlet: &outlet,
				RequestedAmountMinor: 70_000_000, Currency: s.Currency,
			}
			compiled := checkoutv1.New()
			terms := compiled.Terms()
			terms.FinancingMode = checkout.FullFinancingOnly
			terms.MaxFinancedAmountMinor = account.LimitAmountMinor
			terms.FinancingPlan = model.FinancingPlanPresentation{
				Code: "originating_plan", Version: 3, InstallmentCount: terms.InstallmentCount,
			}
			if test.cap != 0 {
				terms.MaxFinancedAmountMinor = test.cap
			}

			actual := checkoutv1.NewConfigured(compiled.Ref(), terms)
			h.decisions.preview = func(input decisionuc.CheckoutFinancingPreviewInput) (checkout.Policy, error) {
				return actual, test.policyErr
			}
			h.decisions.previewFeeErr = test.feeErr
			accountQ := mock.NewCreditAccountProductTxQueryer(t)
			returnedAccount := account
			if test.accountErr != nil {
				returnedAccount = model.CreditAccount{}
			}

			accountQ.EXPECT().GetByCustomerIDCurrencyAndKind(h.ctx, customer.ID, s.Currency, kind).
				Return(returnedAccount, test.accountErr).Once()
			if kind == model.PayNextMonthCreditKind {
				cutoff, err := jalali.StartOfFollowingTehranMonth(h.now)
				require.NoError(t, err)
				accountQ.EXPECT().HasUnpaidMonthlyCycleBefore(h.ctx, customer.ID, s.Currency, cutoff).
					Return(test.priorCycle, nil).Once()
			}

			got, err := h.uc.previewCreditKind(
				h.ctx,
				h.tx,
				accountQ,
				s.PurchaseChannel,
				kind,
				facts,
				test.creditBlock,
			)
			if test.policyErr != nil && !errors.Is(test.policyErr, policymanagementuc.ErrNoEligibleCheckoutFinancingPlan) {
				require.ErrorIs(t, err, test.policyErr)
				require.False(t, got.Available)
				return
			}

			if test.feeErr != nil {
				require.ErrorIs(t, err, test.feeErr)
				require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable))
				require.False(t, got.Available)
				return
			}

			require.NoError(t, err)
			require.Equal(t, test.wantAvailable, got.Available)
			require.Equal(t, test.wantRemaining, got.RemainingAmountMinor)
			require.Equal(t, test.wantSpendable, got.SpendableAmountMinor)
			if test.wantReason != "" {
				require.NotNil(t, got.Reason)
				require.Equal(t, test.wantReason, got.Reason.Code)
			}

			if test.creditBlock == nil && !test.priorCycle && test.policyErr == nil {
				facts.CreditAccount = returnedAccount
				facts.HasCreditAccount = test.accountErr == nil
				_, financing := checkout.EvaluateTerms(actual, facts)
				require.Equal(t, financing.Outcome == model.ApprovedDecisionOutcome, got.Available)
			}

			require.Empty(t, h.decisions.calls)
			require.Empty(t, h.contracts.calls)
			require.Empty(t, h.notificationCalls)
		})
	}
}

func TestCreditKindsPreview_FailsClosedForUntrustedPurchaseChannel(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	s := h.session(func(s *model.CheckoutSession) {
		s.PurchaseChannel = ""
	})

	_, err := h.uc.buildCreditKindsPreview(h.ctx, s, h.profileID)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable))
	require.Empty(t, h.decisions.calls)
}

func TestCreditKindsPreview_MapsScopeAndGuaranteeFailuresWithoutLeakingReason(t *testing.T) {
	t.Parallel()

	for _, reason := range []purchasegate.Reason{
		purchasegate.ReasonMembershipSuspended,
		purchasegate.ReasonGuaranteeMissing,
		purchasegate.ReasonGuaranteeCapacity,
	} {
		t.Run(reason.String(), func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			h.decisions.previewCreditErr = purchasegate.NewBlockedError(reason)
			block, err := h.uc.previewCustomerCreditBlock(
				h.ctx,
				h.tx,
				h.customerProfile(),
				model.IRRCurrency,
				h.now,
			)
			require.NoError(t, err)
			require.NotNil(t, block)
			require.Equal(t, "CREDIT_PURCHASE_NOT_ALLOWED", block.Code)
		})
	}
}

func TestCreditKindsPreview_InactiveProfileDoesNotReadOrDiscloseBalance(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.expectPool(1, 0)
	session := h.session()
	profile := h.customerProfile()
	profile.Status = model.DeactivatedCustomerStatus
	h.customerTx.EXPECT().GetByExternalCustomerID(h.ctx, profile.ExternalCustomerID).
		Return(profile, nil).Once()

	// No merchant, account, or policy reads are expected for an inactive
	// profile, even though its existing session still has a valid binding.
	preview, err := h.uc.buildCreditKindsPreview(h.ctx, session, profile.ExternalCustomerID)
	require.NoError(t, err)
	require.Len(t, preview, len(checkoutPreviewKinds()))
	for _, option := range preview {
		require.False(t, option.Available)
		require.Zero(t, option.RemainingAmountMinor)
		require.Zero(t, option.SpendableAmountMinor)
		require.NotNil(t, option.Reason)
		require.Equal(t, "CUSTOMER_NOT_ACTIVE", option.Reason.Code)
	}

	require.Empty(t, h.decisions.calls)
}

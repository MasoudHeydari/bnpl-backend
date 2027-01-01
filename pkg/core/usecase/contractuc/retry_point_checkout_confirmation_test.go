package contractuc

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

func TestPointReplacementRequiresAllAuthoritativeUnsuccessfulAttempts(t *testing.T) {
	t.Parallel()
	now := time.Unix(100, 0).UTC()
	contract := model.Contract{ID: model.ContractID{1}, Status: model.PaymentPendingContractStatus, FinancingInitialPayment: true, ExpiresAt: now.Add(time.Hour)}
	failed := model.PaymentAttempt{ContractID: contract.ID, Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose, State: model.FailedPaymentAttemptState, FinancialOutcomeResolved: true}
	canceled := failed
	canceled.State = model.CanceledPaymentAttemptState
	for _, tc := range []struct {
		name string
		edit func(*model.Contract, *[]model.PaymentAttempt)
		want bool
	}{
		{name: "definitive failed", want: true},
		{name: "multiple failed and canceled", want: true, edit: func(_ *model.Contract, a *[]model.PaymentAttempt) { *a = append(*a, canceled) }},
		{name: "unknown", edit: func(_ *model.Contract, a *[]model.PaymentAttempt) { (*a)[0].FinancialOutcomeResolved = false }},
		{name: "unresolved cancellation", edit: func(_ *model.Contract, a *[]model.PaymentAttempt) {
			(*a)[0] = canceled
			(*a)[0].FinancialOutcomeResolved = false
		}},
		{name: "created", edit: func(_ *model.Contract, a *[]model.PaymentAttempt) { (*a)[0].State = model.CreatedPaymentAttemptState }},
		{name: "submitted", edit: func(_ *model.Contract, a *[]model.PaymentAttempt) { (*a)[0].State = model.SubmittedPaymentAttemptState }},
		{name: "reconciliation required", edit: func(_ *model.Contract, a *[]model.PaymentAttempt) {
			(*a)[0].State = model.ReconciliationRequiredPaymentAttemptState
		}},
		{name: "manual review", edit: func(_ *model.Contract, a *[]model.PaymentAttempt) {
			(*a)[0].State = model.ManualReviewRequiredPaymentAttemptState
		}},
		{name: "late paid", edit: func(_ *model.Contract, a *[]model.PaymentAttempt) { (*a)[0].FinancialPaidAt = &now }},
		{name: "previous success", edit: func(_ *model.Contract, a *[]model.PaymentAttempt) {
			success := failed
			success.State = model.SucceededPaymentAttemptState
			*a = append(*a, success)
		}},
		{name: "applied attempt", edit: func(_ *model.Contract, a *[]model.PaymentAttempt) { (*a)[0].AppliedAt = &now }},
		{name: "empty", edit: func(_ *model.Contract, a *[]model.PaymentAttempt) { *a = nil }},
		{name: "no upfront", edit: func(c *model.Contract, _ *[]model.PaymentAttempt) { c.FinancingInitialPayment = false }},
		{name: "closed contract", edit: func(c *model.Contract, _ *[]model.PaymentAttempt) { c.Status = model.CanceledContractStatus }},
		{name: "active contract", edit: func(c *model.Contract, _ *[]model.PaymentAttempt) { c.Status = model.ActiveContractStatus }},
		{name: "completed contract", edit: func(c *model.Contract, _ *[]model.PaymentAttempt) { c.Status = model.CompletedContractStatus }},
		{name: "expired contract", edit: func(c *model.Contract, _ *[]model.PaymentAttempt) { c.Status = model.ExpiredContractStatus }},
		{name: "contract deadline", edit: func(c *model.Contract, _ *[]model.PaymentAttempt) { c.ExpiresAt = now }},
		{name: "FC effective deadline", edit: func(c *model.Contract, _ *[]model.PaymentAttempt) { c.FinancialPaymentExpiresAt = &now }},
		{name: "entitlement exists", edit: func(c *model.Contract, _ *[]model.PaymentAttempt) {
			id := model.ExternalMerchantEntitlementID{1}
			c.FinancialMerchantEntitlementID = &id
		}},
		{name: "successful financial attempt", edit: func(c *model.Contract, _ *[]model.PaymentAttempt) {
			s := "success"
			c.SuccessfulFinancialPaymentAttemptID = &s
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := contract
			attempts := []model.PaymentAttempt{failed}
			if tc.edit != nil {
				tc.edit(&c, &attempts)
			}

			err := requirePointRetryableContract(c, c.FinancingInitialPayment, attempts, now)
			if tc.want {
				require.NoError(t, err)
			} else {
				require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
			}
		})
	}
}

func TestPointRetryLegalAdmissionReturnsConflict(t *testing.T) {
	t.Parallel()
	for _, cause := range []error{model.ErrPointTermsNotCovered, agreementuc.ErrPointCheckoutLegalEvidenceRequired} {
		err := pointLegalAdmissionError(fmt.Errorf("legal check: %w", cause))
		require.True(t, cerr.IsCode(err, cerr.CodeConflict))
		require.ErrorIs(t, err, cause)
	}
	for _, existing := range []error{
		cerr.Conflict(model.ErrPointTermsNotCovered),
		cerr.ServiceUnavailable(model.ErrPointTermsNotCovered),
		cerr.ServiceUnavailable(fmt.Errorf("provider temporarily unavailable")),
		fmt.Errorf("unexpected persistence error"),
	} {
		require.Same(t, existing, pointLegalAdmissionError(existing))
	}
}

func TestPointRetryCreatesExactSnapshotWithStableCommandKey(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	now := time.Unix(100, 0).UTC()
	contract := model.Contract{ID: model.ContractID{1}, Currency: model.IRRCurrency, PayableNowAmountMinor: 100}
	url, provider, obligation := "https://checkout.test/checkout/session", "provider", "obligation-1"
	original := model.PaymentAttempt{
		ID: model.PaymentAttemptID{3}, ContractID: contract.ID, InstallmentID: model.InstallmentID{2}, AmountMinor: 100,
		Currency: model.IRRCurrency, Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose, Channel: model.GatewayPaymentChannel,
		IdempotencyKey: checkoutPaymentIdempotencyKey(contract.ID), RequestFingerprint: "immutable-request", State: model.FailedPaymentAttemptState,
		ProviderCode: &provider, SuccessReturnURL: &url, FailureReturnURL: &url, CancelReturnURL: &url, FinancialCollectionObligationID: &obligation,
		Items: []model.PaymentAttemptItem{{ItemType: model.PrincipalPaymentAttemptItemType, SourceID: uuid.New(), AmountMinor: 100, Effect: model.DebitPaymentAttemptItemEffect}},
	}
	command := uuid.New()
	key := checkoutPaymentIdempotencyKey(contract.ID, command)
	created := original
	created.ID = model.PaymentAttemptID{4}
	created.IdempotencyKey = key
	created.RetryOfAttemptID = &original.ID
	created.State = model.CreatedPaymentAttemptState
	created.FinancialCollectionObligationID = nil
	bound := created
	bound.FinancialCollectionObligationID = &obligation
	bound.Items = nil

	q := mock.NewPaymentAttemptTxQueryer(t)
	q.EXPECT().CreateCheckoutWithItems(
		ctx,
		contract.ID,
		original.InstallmentID,
		original.AmountMinor,
		original.Currency,
		original.Channel,
		key,
		original.RequestFingerprint,
		"",
		"",
		original.ProviderCode,
		url,
		url,
		url,
		original.Items,
		&original.ID,
		now,
		now,
	).Return(created, nil).Once()
	q.EXPECT().BindCollectionObligationIfAbsent(ctx, created.ID, obligation, now).Return(bound, nil).Once()

	attempt, err := createPointRetryAttempt(ctx, q, contract, original, key, now)
	require.NoError(t, err)
	require.NotEqual(t, original.ID, attempt.ID)
	require.Equal(t, key, attempt.IdempotencyKey)
	require.Equal(t, original.Items, attempt.Items)
	require.Equal(t, obligation, *attempt.FinancialCollectionObligationID)
}

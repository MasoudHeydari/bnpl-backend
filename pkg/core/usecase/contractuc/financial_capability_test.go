package contractuc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
	"github.com/parstis/bnpl-backend/test/support/contractfixture"
)

type quoteGateTestSettlement struct {
	contractfixture.Settlement
	t   *testing.T
	err error
}

func (s quoteGateTestSettlement) QuoteActivation(
	context.Context,
	model.Contract,
) (merchantsettlementuc.ActivationQuote, error) {
	if s.err == nil {
		s.t.Fatal("same reserved payment identity should not require new origination capability")
	}

	return merchantsettlementuc.ActivationQuote{}, s.err
}

func TestEnsureCheckoutPaymentSession_PreflightsFrozenTermsBeforeStartingMoney(t *testing.T) {
	t.Parallel()

	boundObligation := "previous-payment-obligation"
	tests := []struct {
		name       string
		cause      error
		obligation *string
	}{
		{name: "fee_capability_off", cause: merchantsettlementuc.ErrFinancialCoreFeeNotEnabled},
		{name: "existing_obligation_without_payment_reservation", cause: merchantsettlementuc.ErrFinancialCoreFeeNotEnabled, obligation: &boundObligation},
		{name: "assessment_missing", cause: errors.New("frozen merchant quote not found")},
		{name: "settlement_missing", cause: errors.New("frozen settlement policy missing")},
		{name: "technical_failure", cause: errors.New("could not load frozen merchant terms")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
			deps := newCheckoutSessionDeps(t, now)
			uc := deps.newUseCase(t)
			uc.merchantSettlement = quoteGateTestSettlement{t: t, err: cerr.ServiceUnavailable(tc.cause)}
			id := model.ContractID(uuid.New())
			contract := model.Contract{ID: id, Status: model.PaymentPendingContractStatus, ExpiresAt: now.Add(time.Hour)}
			attempt := model.PaymentAttempt{
				ContractID: id, State: model.CreatedPaymentAttemptState,
				FinancialCollectionObligationID: tc.obligation,
			}

			_, _, _, err := uc.ensureCheckoutPaymentSession(context.Background(), contract, attempt)
			require.ErrorIs(t, err, tc.cause)
			require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable))
			deps.checkoutPayment.AssertNumberOfCalls(t, "PrepareCollectionObligation", 0)
			deps.checkoutPayment.AssertNumberOfCalls(t, "CreateCheckoutPayment", 0)
			deps.checkoutPayment.AssertNumberOfCalls(t, "RecordMerchantEntitlement", 0)
		})
	}
}

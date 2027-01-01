package checkoutsessionuc

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/paymentview"
)

func TestLogicalCheckoutPaymentRequiresExactScope(t *testing.T) {
	for _, scenario := range []string{"matching", "retry", "other_subject", "other_tenant", "other_context", "unscoped"} {
		t.Run(scenario, func(t *testing.T) {
			h := newHarness(t)
			h.expectPool(1, 0)
			subject := model.ExternalSubjectID(uuid.New())
			tenant := model.TenantID(uuid.New())
			contextID := model.ContextID(uuid.New())
			in := GetLogicalPaymentInput{PaymentID: paymentview.CheckoutID(h.contractID), Subject: subject, Tenant: tenant, Context: contextID}
			if scenario == "other_subject" {
				in.Subject = model.ExternalSubjectID(uuid.New())
				h.customerTx.EXPECT().GetByExternalSubjectID(h.ctx, in.Subject).Return(model.CustomerProfile{}, cerr.ResourceNotFound(errors.New("customer not found"))).Once()
			} else {
				h.customerTx.EXPECT().GetByExternalSubjectID(h.ctx, subject).Return(model.CustomerProfile{ID: h.customerID}, nil).Once()
				h.contractTx.EXPECT().GetByCheckoutPaymentIDAndCustomerID(h.ctx, in.PaymentID, h.customerID).Return(model.Contract{ID: h.contractID, CustomerID: h.customerID}, nil).Once()
				tenantValue, contextValue := tenant.String(), contextID.String()
				attempt := model.PaymentAttempt{ID: h.attemptID, ContractID: h.contractID, Purpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose, AmountMinor: 100, Currency: model.IRRCurrency, TenantID: &tenantValue, ContextID: &contextValue}
				switch scenario {
				case "other_tenant":
					in.Tenant = model.TenantID(uuid.New())
				case "other_context":
					in.Context = model.ContextID(uuid.New())
				case "unscoped":
					attempt.TenantID, attempt.ContextID = nil, nil
				}
				h.attemptTx.EXPECT().GetByContractIDAndPurposeWithItems(h.ctx, h.contractID, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose).Return(attempt, nil).Once()
			}
			if scenario == "retry" {
				err := h.uc.RequireLogicalPaymentConfirmation(h.ctx, in)
				require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
				return
			}
			out, err := h.uc.GetLogicalPaymentForCustomer(h.ctx, in)
			if scenario == "matching" {
				require.NoError(t, err)
				require.Equal(t, in.PaymentID, out.ID)
				require.Equal(t, paymentview.Processing, out.Status)
				require.Empty(t, out.RedirectURL)
				return
			}
			require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
		})
	}
}

package checkoutsessionuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/paymentview"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GetLogicalPaymentInput carries the exact authenticated scope from Gateway.
type GetLogicalPaymentInput struct {
	PaymentID uuid.UUID
	Subject   model.ExternalSubjectID
	Tenant    model.TenantID
	Context   model.ContextID
}

// GetLogicalPaymentForCustomer reads a checkout logical payment only in its
// exact authenticated customer, tenant and context. It does not authorize
// browser continuation or retry; the checkout's Token/OTP/confirm boundary
// still owns that authority. No FC network request or write occurs here.
func (uc *UseCase) GetLogicalPaymentForCustomer(ctx context.Context, in GetLogicalPaymentInput) (paymentview.View, error) {
	const op = "checkoutsessionuc.UseCase.GetLogicalPaymentForCustomer"
	if in.PaymentID == uuid.Nil || in.Subject.IsZero() || in.Tenant.IsZero() || in.Context.IsZero() {
		return paymentview.View{}, cerr.InvalidArgument(fmt.Errorf("%s: authenticated scope and payment are required", op))
	}
	var out paymentview.View
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			customerQ := uc.customerProfile.Tx(tx)
			contractQ := uc.contract.Tx(tx)
			attemptQ := uc.paymentAttempt.Tx(tx)
			profile, err := customerQ.GetByExternalSubjectID(ctx, in.Subject)
			if err != nil {
				return err
			}
			contract, err := contractQ.GetByCheckoutPaymentIDAndCustomerID(ctx, in.PaymentID, profile.ID)
			if err != nil {
				return err
			}
			attempt, err := attemptQ.GetByContractIDAndPurposeWithItems(ctx, contract.ID, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose)
			if err != nil {
				return err
			}
			if attempt.TenantID == nil || attempt.ContextID == nil || *attempt.TenantID != in.Tenant.String() || *attempt.ContextID != in.Context.String() {
				return cerr.ResourceNotFound(fmt.Errorf("%s: payment not found in authenticated scope", op))
			}
			view := paymentview.Checkout(contract.ID, attempt)
			if view == nil || view.ID != in.PaymentID {
				return cerr.ResourceNotFound(fmt.Errorf("%s: payment not found", op))
			}
			out = *view
			return nil
		})
	})
	return out, err
}

package repaymentbatchuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CreateSingleForCustomer prepares one installment through the shared durable
// Collection lifecycle, preserving the existing single-payment priority and
// expected contract identity. The public API cannot supply financial terms.
func (uc *UseCase) CreateSingleForCustomer(
	ctx context.Context,
	subject model.ExternalSubjectID,
	contractID model.ContractID,
	installmentID model.InstallmentID,
	channel model.PaymentChannel,
	key string,
) (repo.RepaymentBatchRow, error) {
	const op = "repaymentbatchuc.UseCase.CreateSingleForCustomer"

	if contractID.IsZero() || installmentID.IsZero() || !channel.IsValid() {
		return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid contract, installment or channel", op))
	}

	return uc.createForCustomer(ctx, subject, []model.InstallmentID{installmentID}, key,
		&singlePaymentSelection{contractID: contractID, channel: channel})
}

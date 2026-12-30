package customeraccountuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListPayments returns the authenticated customer's finalized installment payment history,
// newest first.
//
// Finalized legacy attempts and actual committed Collection allocations are
// included. Pending Collections never become successful payment history.
// An empty list is a successful result, including when no customer profile exists
// for the external subject ID.
func (uc *UseCase) ListPayments(ctx context.Context, input ListPaymentsInput) (ListPaymentsOutput, error) {
	if input.ExternalSubjectID.IsZero() {
		return ListPaymentsOutput{}, externalSubjectIDRequiredError()
	}

	page := input.Page
	page.Order = pagination.OrderDesc
	page.Normalize()
	if err := page.Validate(); err != nil {
		return ListPaymentsOutput{}, invalidPaginationError(err)
	}

	fetchLimit := page.Limit + 1
	fetchPage := page
	fetchPage.Limit = fetchLimit

	var payments []Payment

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			customerProfileQ := uc.customerProfile.Conn(conn)
			profile, err := customerProfileQ.GetByExternalSubjectID(ctx, input.ExternalSubjectID)
			if err != nil {
				if cerr.IsCode(err, cerr.CodeResourceNotFound) {
					payments = nil
					return nil
				}

				return err
			}

			paymentAttemptQ := uc.paymentAttempt.Conn(conn)
			rows, listErr := paymentAttemptQ.ListFinalizedInstallmentPaymentsByCustomerID(
				ctx,
				profile.ID,
				fetchPage,
			)
			if listErr != nil {
				return listErr
			}

			payments = make([]Payment, 0, len(rows))
			for _, row := range rows {
				payment, mapErr := toPayment(row)
				if mapErr != nil {
					return mapErr
				}

				payments = append(payments, payment)
			}

			return nil
		},
	)
	if err != nil {
		return ListPaymentsOutput{}, err
	}

	hasNext := len(payments) > page.Limit
	if hasNext {
		payments = payments[:page.Limit]
	}

	meta := pagination.KeysetMeta{
		PaginationType: "keyset",
		Limit:          page.Limit,
		HasNext:        hasNext,
	}

	if hasNext && len(payments) > 0 {
		last := payments[len(payments)-1]
		afterID := last.ID.String()
		afterCreatedAt := last.CreatedAt.UTC().Format(time.RFC3339Nano)
		meta.NextAfterID = &afterID
		meta.NextAfterCreatedAt = &afterCreatedAt
	}

	return ListPaymentsOutput{
		Payments: payments,
		Page:     meta,
	}, nil
}

func toPayment(row repo.InstallmentPaymentHistoryRow) (Payment, error) {
	const op = "customeraccountuc.toPayment"

	switch row.State {
	case model.SucceededPaymentAttemptState,
		model.FailedPaymentAttemptState,
		model.CanceledPaymentAttemptState:

	default:
		return Payment{}, cerr.InternalError(fmt.Errorf(
			"%s: unexpected payment attempt state in history query: %s", op, row.State,
		))
	}

	switch row.Purpose {

	case model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		model.InstallmentRepaymentFinancialCorePaymentPurpose:

	default:
		return Payment{}, cerr.InternalError(fmt.Errorf(
			"%s: unexpected payment attempt purpose in history query: %s", op, row.Purpose,
		))
	}

	switch row.RecordType {
	case model.PaymentAttemptHistoryRecordType:
		if row.CollectionID != nil || row.ReceiptID != nil {
			return Payment{}, cerr.InternalError(fmt.Errorf("%s: invalid attempt history identity", op))
		}
	case model.CollectionSettlementHistoryRecordType:
		if row.CollectionID == nil || row.ReceiptID == nil || row.State != model.SucceededPaymentAttemptState ||
			row.Purpose != model.InstallmentRepaymentFinancialCorePaymentPurpose || row.CompletedAt == nil {
			return Payment{}, cerr.InternalError(fmt.Errorf("%s: invalid collection receipt history", op))
		}
	default:
		return Payment{}, cerr.InternalError(fmt.Errorf("%s: unknown payment history record type", op))
	}

	return Payment{
		RecordType:    row.RecordType,
		CollectionID:  row.CollectionID,
		ReceiptID:     row.ReceiptID,
		ID:            row.ID,
		ContractID:    row.ContractID,
		InstallmentID: row.InstallmentID,
		AmountMinor:   row.AmountMinor,
		Currency:      row.Currency,
		Status:        row.State,
		Purpose:       row.Purpose,
		CreatedAt:     row.CreatedAt,
		CompletedAt:   row.CompletedAt,
	}, nil
}

// ListPaymentsInput identifies the authenticated external customer and keyset page.
//
// ExternalSubjectID is the Identity Service subject ID (x-auth-subject-id /
// customer_profiles.external_subject_id), not customer_profiles.id and not
// ExternalCustomerID.
type ListPaymentsInput struct {
	// ExternalSubjectID is the Identity Service subject mapped to customer_profiles.external_subject_id.
	ExternalSubjectID model.ExternalSubjectID
	// Page carries pagination request or response metadata.
	Page pagination.KeysetRequest
}

// ListPaymentsOutput carries the payment page and keyset pagination metadata.
type ListPaymentsOutput struct {
	// Payments lists the payment records.
	Payments []Payment
	// Page carries pagination request or response metadata.
	Page pagination.KeysetMeta
}

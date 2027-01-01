package customeraccountuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	paymentlimitsv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/paymentlimits/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/repaymentselection"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ListUnpaidInstallments returns the authenticated customer's unpaid installments
// (keyset-paginated) together with a customer-wide repayment summary.
//
// Unpaid means status scheduled, due, or overdue on a contract-attached row.
// An empty list is a successful result, including when no customer profile exists
// for the external subject ID.
//
// The repayment summary (counts, due installments, next_payable) is computed
// across all of the customer's unpaid obligations and is never page-scoped.
func (uc *UseCase) ListUnpaidInstallments(
	ctx context.Context,
	input ListUnpaidInstallmentsInput,
) (ListUnpaidInstallmentsOutput, error) {
	if input.ExternalSubjectID.IsZero() {
		return ListUnpaidInstallmentsOutput{}, externalSubjectIDRequiredError()
	}

	page := input.Page
	page.Order = pagination.OrderAsc
	page.Normalize()
	if err := page.Validate(); err != nil {
		return ListUnpaidInstallmentsOutput{}, invalidPaginationError(err)
	}

	fetchLimit := page.Limit + 1
	fetchPage := page
	fetchPage.Limit = fetchLimit

	now := uc.clock.Now().UTC()

	var (
		installments []UnpaidInstallment
		summary      RepaymentSummary
	)

	err := uc.pool.Conn(
		ctx,
		func(ctx context.Context, conn repo.Conn) error {
			return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
				customerProfileQ := uc.customerProfile.Tx(tx)
				profile, err := customerProfileQ.GetByExternalSubjectID(ctx, input.ExternalSubjectID)
				if err != nil {
					if cerr.IsCode(err, cerr.CodeResourceNotFound) {
						installments = nil
						summary = emptyRepaymentSummary()
						return nil
					}

					return err
				}

				installmentQ := uc.installment.Tx(tx)
				paymentAttemptQ := uc.paymentAttempt.Tx(tx)
				installmentChargeQ := uc.installmentCharge.Tx(tx)

				rows, listErr := installmentQ.ListUnpaidByCustomerID(
					ctx,
					profile.ID,
					fetchPage,
				)
				if listErr != nil {
					return listErr
				}

				pageCharges := map[model.InstallmentID][]model.InstallmentCharge{}
				ids := make([]model.InstallmentID, 0, len(rows))
				if len(rows) > 0 {
					for _, r := range rows {
						ids = append(ids, r.ID)
					}
					all, e := installmentChargeQ.ListByInstallmentIDs(ctx, ids)
					if e != nil {
						return e
					}
					for _, c := range all {
						pageCharges[c.InstallmentID] = append(pageCharges[c.InstallmentID], c)
					}
				}
				installments = make([]UnpaidInstallment, 0, len(rows))
				for _, row := range rows {
					item, mapErr := toUnpaidInstallment(row, pageCharges[row.ID])
					if mapErr != nil {
						return mapErr
					}

					installments = append(installments, item)
				}

				built, pendingByID, summaryErr := buildRepaymentSummary(
					ctx,
					installmentQ,
					paymentAttemptQ,
					installmentChargeQ,
					profile.ID,
					now,
					uc.clock.BusinessLocation(),
					ids,
				)
				if summaryErr != nil {
					return summaryErr
				}

				for i := range installments {
					installments[i].HasPendingPayment = pendingByID[installments[i].ID]
				}
				summary = built
				return nil
			})
		},
	)
	if err != nil {
		return ListUnpaidInstallmentsOutput{}, err
	}

	hasNext := len(installments) > page.Limit
	if hasNext {
		installments = installments[:page.Limit]
	}

	meta := pagination.KeysetMeta{
		PaginationType: "keyset",
		Limit:          page.Limit,
		HasNext:        hasNext,
	}

	if hasNext && len(installments) > 0 {
		last := installments[len(installments)-1]
		afterID := last.ID.String()
		afterDueAt := last.DueAt.UTC().Format(time.RFC3339Nano)
		meta.NextAfterID = &afterID
		meta.NextAfterDueAt = &afterDueAt
	}

	return ListUnpaidInstallmentsOutput{
		Installments: installments,
		Repayment:    summary,
		Page:         meta,
	}, nil
}

func emptyRepaymentSummary() RepaymentSummary {
	return RepaymentSummary{
		DueInstallments:         []RepaymentDueInstallment{},
		DueCount:                0,
		UnpaidCount:             0,
		NextPayable:             nil,
		NextPayableInstallments: []RepaymentNextPayable{},
		HasPendingPayment:       false,
	}
}

func buildRepaymentSummary(
	ctx context.Context,
	installmentQ repo.InstallmentQueryer,
	paymentAttemptQ repo.PaymentAttemptQueryer,
	installmentChargeQ repo.InstallmentChargeQueryer,
	customerID model.CustomerID,
	now time.Time,
	businessLocation *time.Location,
	pageIDs []model.InstallmentID,
) (RepaymentSummary, map[model.InstallmentID]bool, error) {
	unpaidCount, countErr := installmentQ.CountUnpaidByCustomerID(ctx, customerID)
	if countErr != nil {
		return RepaymentSummary{}, nil, countErr
	}

	dueRows, dueErr := installmentQ.ListDueUnpaidByCustomerID(ctx, customerID, now)
	if dueErr != nil {
		return RepaymentSummary{}, nil, dueErr
	}

	outstanding, err := installmentQ.ListCollectionsObligationsByCustomerID(ctx, customerID)
	if err != nil {
		return RepaymentSummary{}, nil, err
	}
	debt := make([]model.Installment, 0, len(outstanding))
	for _, obligation := range outstanding {
		debt = append(debt, obligation.Installment)
	}
	earliest, err := repaymentselection.EarliestOutstandingDueDate(debt, businessLocation)
	if err != nil {
		return RepaymentSummary{}, nil, err
	}
	nextRows := make([]repo.CollectionsObligation, 0)
	for _, obligation := range outstanding {
		if obligation.Installment.Status.IsActive() &&
			repaymentselection.BusinessDueDate(obligation.Installment.DueAt, businessLocation).Equal(earliest) {
			nextRows = append(nextRows, obligation)
		}
	}

	candidateIDs := make([]model.InstallmentID, 0, len(nextRows)+len(dueRows))
	for _, row := range nextRows {
		candidateIDs = append(candidateIDs, row.Installment.ID)
	}

	for _, row := range dueRows {
		candidateIDs = append(candidateIDs, row.ID)
	}

	pendingIDs, pendingErr := paymentAttemptQ.ListInstallmentIDsWithUnresolvedRepayment(
		ctx,
		customerID,
		uniqueInstallmentIDs(append(append([]model.InstallmentID(nil), candidateIDs...), pageIDs...)),
	)
	if pendingErr != nil {
		return RepaymentSummary{}, nil, pendingErr
	}

	pendingByID := make(map[model.InstallmentID]bool, len(pendingIDs))
	for _, id := range pendingIDs {
		pendingByID[id] = true
	}

	for _, obligation := range nextRows {
		if obligation.HasUnresolvedPayment {
			pendingByID[obligation.Installment.ID] = true
		}
	}
	candidateCharges := map[model.InstallmentID][]model.InstallmentCharge{}
	if ids := uniqueInstallmentIDs(candidateIDs); len(ids) > 0 {
		all, e := installmentChargeQ.ListByInstallmentIDs(ctx, ids)
		if e != nil {
			return RepaymentSummary{}, nil, e
		}
		for _, c := range all {
			candidateCharges[c.InstallmentID] = append(candidateCharges[c.InstallmentID], c)
		}
	}

	dueViews := make([]RepaymentDueInstallment, 0, len(dueRows))
	for _, row := range dueRows {
		if row.ContractID == nil {
			continue
		}

		dueViews = append(dueViews, RepaymentDueInstallment{
			CustomerPayableAmountMinor: customerPayableView(row, candidateCharges[row.ID]),
			ID:                         row.ID,
			ContractID:                 *row.ContractID,
			InstallmentOrder:           row.InstallmentOrder,
			TotalAmountMinor:           row.TotalAmountMinor,
			Currency:                   row.Currency,
			DueAt:                      row.DueAt,
			Status:                     row.Status,
			HasPendingPayment:          pendingByID[row.ID],
		})
	}

	summary := RepaymentSummary{
		DueInstallments:         dueViews,
		DueCount:                len(dueViews),
		UnpaidCount:             unpaidCount,
		NextPayable:             nil,
		NextPayableInstallments: []RepaymentNextPayable{},
		HasPendingPayment:       false,
	}

	for _, obligation := range nextRows {
		selected := obligation.Installment
		if selected.ContractID == nil {
			continue
		}
		charges := candidateCharges[selected.ID]
		payableAmount, payableOK, payableErr := model.CustomerPayableAmount(selected, charges)
		if payableErr != nil || model.ValidateCustomerPaymentComponents(selected, charges) != nil {
			payableAmount = 0
			payableOK = false
		}
		var amountMinor uint64
		if payableOK && payableAmount > 0 {
			amountMinor = payableAmount
		} else {
			payableOK = false
		}
		pending := pendingByID[selected.ID]
		next := RepaymentNextPayable{
			InstallmentID:          selected.ID,
			ContractID:             *selected.ContractID,
			InstallmentOrder:       selected.InstallmentOrder,
			PayableAmountMinor:     amountMinor,
			Currency:               selected.Currency,
			DueAt:                  selected.DueAt,
			Status:                 selected.Status,
			HasPendingPayment:      pending,
			PayableAmountKnown:     payableOK,
			OutstandingAmountMinor: payableAmount,
		}
		switch {
		case obligation.HasUnresolvedCancellation:
			next.PaymentBlockReason = "cancellation_pending"
		case pending:
			next.PaymentBlockReason = "payment_pending"
		case !payableOK:
			switch model.ClassifyCustomerCash(selected, charges).Kind {
			case model.ZeroCashObligation:
				next.PaymentBlockReason = "noncash_settlement_required"
			case model.NegativeCashObligation:
				next.PaymentBlockReason = "negative_net_adjustment_required"
			default:
				next.PaymentBlockReason = "financial_adjustment_required"
			}
		case paymentlimitsv1.ValidateAmount(selected.Currency, amountMinor) != nil:
			next.PaymentBlockReason = "payment_limit_exceeded"
		}
		summary.HasPendingPayment = summary.HasPendingPayment || pending
		summary.NextPayableInstallments = append(summary.NextPayableInstallments, next)
		// Keep the singular field as a display representative only. Prefer
		// an unblocked item of the same day over an unresolved representative.
		if summary.NextPayable == nil || (summary.NextPayable.PaymentBlockReason != "" && next.PaymentBlockReason == "") {
			summary.NextPayable = &next
		}
	}
	return summary, pendingByID, nil
}

func uniqueInstallmentIDs(ids []model.InstallmentID) []model.InstallmentID {
	if len(ids) == 0 {
		return nil
	}

	seen := make(map[model.InstallmentID]struct{}, len(ids))
	out := make([]model.InstallmentID, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}

		seen[id] = struct{}{}
		out = append(out, id)
	}

	return out
}

func toUnpaidInstallment(
	row model.Installment,
	charges []model.InstallmentCharge,
) (UnpaidInstallment, error) {
	const op = "customeraccountuc.toUnpaidInstallment"

	if row.ContractID == nil || row.ContractID.IsZero() {
		return UnpaidInstallment{}, cerr.InternalError(fmt.Errorf(
			"%s: unpaid installment %s is missing contract_id", op, row.ID,
		))
	}

	if !row.Status.IsActive() {
		return UnpaidInstallment{}, cerr.InternalError(fmt.Errorf(
			"%s: unexpected unpaid installment status in list query: %s", op, row.Status,
		))
	}

	var lateFees uint64
	for _, charge := range charges {
		if charge.ChargeType != model.LateFeeInstallmentChargeType {
			continue
		}

		if charge.ChargeStatus == model.CanceledInstallmentChargeStatus {
			continue
		}

		if charge.PayerType != model.CustomerInstallmentChargePayerType {
			continue
		}

		lateFees += charge.AmountMinor
	}

	return UnpaidInstallment{
		CustomerPayableAmountMinor: customerPayableView(row, charges),
		ID:                         row.ID,
		ContractID:                 *row.ContractID,
		MerchantProfileID:          row.MerchantProfileID,
		MerchantOutletID:           row.MerchantOutletID,
		InstallmentOrder:           row.InstallmentOrder,
		PrincipalAmountMinor:       row.PrincipalAmountMinor,
		TotalAmountMinor:           row.TotalAmountMinor,
		LateFeeAmountMinor:         lateFees,
		Currency:                   row.Currency,
		DueAt:                      row.DueAt,
		GracePeriodDays:            row.GracePeriodDays,
		Status:                     row.Status,
		PaidAt:                     row.PaidAt,
	}, nil
}

func customerPayableView(i model.Installment, charges []model.InstallmentCharge) *uint64 {
	assessment := model.ClassifyCustomerCash(i, charges)
	if assessment.Kind != model.PositiveCashObligation && assessment.Kind != model.ZeroCashObligation {
		return nil
	}
	return &assessment.AmountMinor
}

// ListUnpaidInstallmentsInput identifies the authenticated external customer and keyset page.
//
// ExternalSubjectID is the Identity Service subject ID (x-auth-subject-id /
// customer_profiles.external_subject_id), not customer_profiles.id and not
// ExternalCustomerID.
type ListUnpaidInstallmentsInput struct {
	// ExternalSubjectID is the Identity Service subject mapped to customer_profiles.external_subject_id.
	ExternalSubjectID model.ExternalSubjectID
	// Page carries pagination request or response metadata.
	Page pagination.KeysetRequest
}

// ListUnpaidInstallmentsOutput carries the unpaid installment page, customer-wide
// repayment summary, and keyset pagination metadata.
type ListUnpaidInstallmentsOutput struct {
	// Installments lists the installment views or records for the current page.
	Installments []UnpaidInstallment
	// Repayment is the customer-wide repayment position (not page-scoped).
	Repayment RepaymentSummary
	// Page carries pagination request or response metadata.
	Page pagination.KeysetMeta
}

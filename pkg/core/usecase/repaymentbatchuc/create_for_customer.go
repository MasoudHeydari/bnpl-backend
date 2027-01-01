package repaymentbatchuc

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	paymentlimitsv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/paymentlimits/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/repaymentselection"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Obligation is the BNPL-owned contractual snapshot used for building a
// collection. The FC V10 principal-only rule may use the existing recognized
// MerchantEntitlementID; no customer request contains allocation rules.
type Obligation struct {
	Installment   model.Installment
	Contract      model.Contract
	CreditAccount model.CreditAccount
	Merchant      model.MerchantProfile
	Charges       []model.InstallmentCharge
	PayableMinor  uint64
}

// FinancialInstructions contain authorized economic references for an
// existing BNPL obligation. FC V10 permits principal-only instructions based
// on recognized entitlement evidence and the BNPL allocation rule. Other
// funding relationships require their own authority, never HTTP input.
type FinancialInstructions struct {
	FundingShares []collectionpayment.FundingShare
	Components    []collectionpayment.Component
}

// FinancialInstructionsResolver supplies only authorized financial terms;
// BNPL owns customer, contract, installment, merchant and product identity.
type FinancialInstructionsResolver interface {
	Resolve(ctx context.Context, obligations []Obligation) ([]FinancialInstructions, error)
}

func (uc *UseCase) newID() (uuid.UUID, error) {
	id, err := uuid.Parse(uc.idGenerator.Generate())
	if err != nil || id == uuid.Nil {
		return uuid.Nil, cerr.InternalError(fmt.Errorf("repayment ID generator returned invalid UUID"))
	}

	return id, nil
}

func sameInstallmentSelection(plan collectionpayment.Plan, requested []model.InstallmentID) bool {
	if len(plan.Items) != len(requested) {
		return false
	}

	a := make([]string, 0, len(plan.Items))
	b := make([]string, 0, len(requested))
	for _, item := range plan.Items {
		a = append(a, item.InstallmentID.String())
	}
	for _, id := range requested {
		b = append(b, id.String())
	}
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// CreateForCustomer creates exactly the customer's selected installments as
// ONE immutable Financial batch. The HTTP boundary supplies only IDs and an
// idempotency key; all amounts and entitlement references come from BNPL/FC.
//
// Every DB read finishes before the Financial resolver or Create RPC is called.
// The repository revalidates selected installments under SQL row locks when
// writing the immutable snapshot and claims. A concurrent legacy payment cannot
// bypass those claims.
func (uc *UseCase) CreateForCustomer(
	ctx context.Context,
	subject model.ExternalSubjectID,
	selected []model.InstallmentID,
	key, provider string, urls extcollection.ReturnURLs,
) (repo.RepaymentBatchRow, error) {
	return uc.createForCustomer(ctx, subject, selected, key, provider, urls, nil)
}

type singlePaymentSelection struct {
	contractID model.ContractID
	channel    model.PaymentChannel
}

func sameCollectionRequest(plan collectionpayment.Plan, selected []model.InstallmentID, single *singlePaymentSelection) bool {
	if !sameInstallmentSelection(plan, selected) {
		return false
	}
	if single == nil {
		return plan.SinglePaymentChannel == nil
	}

	return plan.SinglePaymentChannel != nil && *plan.SinglePaymentChannel == single.channel &&
		len(plan.Items) == 1 && plan.Items[0].ContractID == single.contractID
}

func (uc *UseCase) createForCustomer(
	ctx context.Context,
	subject model.ExternalSubjectID,
	selected []model.InstallmentID,
	key, provider string, urls extcollection.ReturnURLs,
	single *singlePaymentSelection,
) (repo.RepaymentBatchRow, error) {
	const op = "repaymentbatchuc.UseCase.createForCustomer"
	if subject.IsZero() || key == "" || len(key) > 256 || len(selected) == 0 {
		return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid selection or idempotency key", op))
	}
	unique := make(map[model.InstallmentID]struct{}, len(selected))
	for _, id := range selected {
		if id.IsZero() {
			return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("%s: empty installment id", op))
		}

		if _, exists := unique[id]; exists {
			return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("%s: duplicate installment id", op))
		}

		unique[id] = struct{}{}
	}

	selected = slices.Clone(selected)
	slices.SortFunc(selected, func(a, b model.InstallmentID) int {
		return slices.Compare(a[:], b[:])
	})

	var (
		profile     model.CustomerProfile
		existing    repo.RepaymentBatchRow
		replayed    bool
		obligations []Obligation
	)
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		customerQ := uc.customer.Conn(conn)
		batchesQ := uc.batches.Conn(conn)
		installmentsQ := uc.installments.Conn(conn)
		contractsQ := uc.contracts.Conn(conn)
		accountsQ := uc.accounts.Conn(conn)
		merchantsQ := uc.merchants.Conn(conn)
		chargesQ := uc.charges.Conn(conn)

		var loadErr error
		profile, loadErr = customerQ.GetByExternalSubjectID(ctx, subject)
		if loadErr != nil {
			return loadErr
		}

		if !profile.IsActive() {
			return cerr.Conflict(fmt.Errorf("%s: customer profile is not active", op))
		}

		existing, loadErr = batchesQ.GetByCustomerAndIdempotencyKey(ctx, profile.ID, key)
		if loadErr == nil {
			plan, decodeErr := planFromRow(existing)
			if decodeErr != nil {
				return decodeErr
			}

			if !sameCollectionRequest(plan, selected, single) {
				return cerr.Conflict(fmt.Errorf("%s: idempotency key already used for another installment selection", op))
			}

			replayed = true
			return nil
		}

		if !cerr.IsCode(loadErr, cerr.CodeResourceNotFound) {
			return loadErr
		}

		if err := paymentlimitsv1.ValidateItemCount(len(selected)); err != nil {
			return err
		}

		// Include all outstanding debt, including unresolved cancellation and
		// payment, regardless of product, merchant, or the customer's current page.
		outstanding, err := installmentsQ.ListCollectionsObligationsByCustomerID(ctx, profile.ID)
		if err != nil {
			return err
		}
		debt := make([]model.Installment, 0, len(outstanding))
		for _, obligation := range outstanding {
			debt = append(debt, obligation.Installment)
		}
		if err := repaymentselection.RequireChronologicalInstallments(unique, debt, uc.clock.BusinessLocation()); err != nil {
			return err
		}

		installmentsByID := make(map[model.InstallmentID]model.Installment, len(selected))
		for _, obligation := range outstanding {
			if _, ok := unique[obligation.Installment.ID]; ok {
				installmentsByID[obligation.Installment.ID] = obligation.Installment
			}
		}
		contractIDs := make([]model.ContractID, 0, len(selected))
		seenContracts := make(map[model.ContractID]struct{})
		for _, id := range selected {
			installment, exists := installmentsByID[id]
			if !exists || !installment.Status.IsActive() || installment.ContractID == nil || installment.CustomerID != profile.ID {
				return cerr.Conflict(fmt.Errorf("%s: selected installment is not payable by customer", op))
			}
			if single != nil && *installment.ContractID != single.contractID {
				return cerr.Conflict(fmt.Errorf("%s: installment does not belong to the requested contract", op))
			}
			if _, ok := seenContracts[*installment.ContractID]; !ok {
				seenContracts[*installment.ContractID] = struct{}{}
				contractIDs = append(contractIDs, *installment.ContractID)
			}
		}
		contractRows, err := contractsQ.GetByIDs(ctx, contractIDs)
		if err != nil {
			return err
		}
		contractsByID := make(map[model.ContractID]model.Contract, len(contractRows))
		accountIDs := make([]model.CreditAccountID, 0, len(contractRows))
		merchantIDs := make([]model.MerchantProfileID, 0, len(contractRows))
		seenAccounts := make(map[model.CreditAccountID]struct{})
		seenMerchants := make(map[model.MerchantProfileID]struct{})
		for _, contract := range contractRows {
			if contract.CustomerID != profile.ID || contract.Status != model.ActiveContractStatus {
				return cerr.Conflict(fmt.Errorf("%s: contract is not a payable customer obligation", op))
			}
			contractsByID[contract.ID] = contract
			if _, exists := seenAccounts[contract.CreditAccountID]; !exists {
				seenAccounts[contract.CreditAccountID] = struct{}{}
				accountIDs = append(accountIDs, contract.CreditAccountID)
			}
			if _, exists := seenMerchants[contract.MerchantProfileID]; !exists {
				seenMerchants[contract.MerchantProfileID] = struct{}{}
				merchantIDs = append(merchantIDs, contract.MerchantProfileID)
			}
		}
		accounts, err := accountsQ.GetByIDs(ctx, accountIDs)
		if err != nil {
			return err
		}
		accountsByID := make(map[model.CreditAccountID]model.CreditAccount, len(accounts))
		for _, account := range accounts {
			accountsByID[account.ID] = account
		}
		merchants, err := merchantsQ.GetByIDs(ctx, merchantIDs)
		if err != nil {
			return err
		}
		merchantsByID := make(map[model.MerchantProfileID]model.MerchantProfile, len(merchants))
		for _, merchant := range merchants {
			merchantsByID[merchant.ID] = merchant
		}
		obligations = make([]Obligation, 0, len(selected))
		for _, id := range selected {
			installment := installmentsByID[id]
			contract, exists := contractsByID[*installment.ContractID]
			if !exists || contract.Currency != installment.Currency {
				return cerr.Conflict(fmt.Errorf("%s: contract is not a payable customer obligation", op))
			}
			account, exists := accountsByID[contract.CreditAccountID]
			if !exists || !model.CreditBelongsToCustomer(account, profile, installment.Currency) {
				return cerr.Conflict(fmt.Errorf("%s: credit account/contract identity mismatch", op))
			}
			merchant, exists := merchantsByID[contract.MerchantProfileID]
			if !exists {
				return cerr.Conflict(fmt.Errorf("%s: merchant profile missing for selected obligation", op))
			}
			if contract.FinancialMerchantEntitlementID == nil || contract.FinancialMerchantEntitlementID.IsZero() {
				return cerr.ServiceUnavailable(fmt.Errorf("%s: existing entitlement is not bound by FC", op))
			}
			obligations = append(obligations, Obligation{
				Installment: installment, Contract: contract, CreditAccount: account, Merchant: merchant,
			})
		}

		// Read authorized installments' charges in one query, only after all
		// selected installment and contract ownership checks have succeeded.
		// The claim transaction still locks and revalidates each economic row.
		chargeRows, err := chargesQ.ListByInstallmentIDs(ctx, selected)
		if err != nil {
			return err
		}
		chargesByInstallment := make(map[model.InstallmentID][]model.InstallmentCharge, len(selected))
		for _, charge := range chargeRows {
			chargesByInstallment[charge.InstallmentID] = append(chargesByInstallment[charge.InstallmentID], charge)
		}
		for i := range obligations {
			obligation := &obligations[i]
			obligation.Charges = chargesByInstallment[obligation.Installment.ID]
			payable, ok, err := model.CustomerPayableAmount(obligation.Installment, obligation.Charges)
			if err != nil {
				return err
			}
			if !ok || payable == 0 {
				return cerr.Conflict(fmt.Errorf("%s: installment has no payable amount", op))
			}
			obligation.PayableMinor = payable
		}
		return nil
	})
	if err != nil {
		return repo.RepaymentBatchRow{}, err
	}

	if replayed {
		// A retry never produces new item IDs or a second FC source. Reconcile
		// handles a previously lost Create response using the persisted ID.
		if existing.FinancialCollectionPaymentID == nil && createNeedsExplicitRetry(existing.LastReasonCode) {
			return repo.RepaymentBatchRow{}, createReviewError()
		}

		return existing, nil
	}

	if uc.instructions == nil {
		return repo.RepaymentBatchRow{}, cerr.ServiceUnavailable(fmt.Errorf("%s: FC financial provisioning resolver is not configured", op))
	}

	// External authorization/resolution is deliberately outside the DB tx.
	instructions, err := uc.instructions.Resolve(ctx, obligations)
	if err != nil {
		return repo.RepaymentBatchRow{}, fmt.Errorf("%s: resolve authorized financial instructions: %w", op, err)
	}

	if len(instructions) != len(obligations) {
		return repo.RepaymentBatchRow{}, cerr.InternalError(fmt.Errorf("%s: incorrect number of FC instructions", op))
	}

	batchID, err := uc.newID()
	if err != nil {
		return repo.RepaymentBatchRow{}, err
	}

	plan := collectionpayment.Plan{
		ID: batchID, CustomerID: profile.ID,
		ExternalCustomerID: profile.ExternalCustomerID,
		Currency:           obligations[0].Installment.Currency,
		Description:        "BNPL installment repayment",
	}
	if single != nil {
		channel := single.channel
		plan.SinglePaymentChannel = &channel
	}

	for i, obligation := range obligations {
		inst := obligation.Installment
		if inst.Currency != plan.Currency {
			return repo.RepaymentBatchRow{}, cerr.Conflict(fmt.Errorf("%s: mixed currencies cannot share a collection", op))
		}

		resolved := instructions[i]
		item := collectionpayment.Item{
			ID: collectionpayment.ItemIDForInstallment(inst.ID), InstallmentID: inst.ID,
			ContractID:            obligation.Contract.ID,
			CreditAccountID:       obligation.CreditAccount.ID,
			CreditKind:            model.EffectiveCreditKind(obligation.CreditAccount.CreditKind),
			MerchantID:            obligation.Merchant.ExternalMerchantID,
			MerchantEntitlementID: *obligation.Contract.FinancialMerchantEntitlementID,
			FundingShares:         resolved.FundingShares,
			Components:            resolved.Components,
		}
		// Product rules own the payable amount. FC-provisioned instructions
		// cannot add or remove cash from the accepted BNPL installment.
		var net uint64
		var principal uint64
		for j := range item.Components {
			comp := &item.Components[j]
			if comp.Kind == collectionpayment.PrincipalComponent {
				if principal > inst.PrincipalAmountMinor ||
					comp.GrossMinor > inst.PrincipalAmountMinor-principal {
					return repo.RepaymentBatchRow{}, cerr.Conflict(fmt.Errorf("%s: FC instructions exceed recognized principal", op))
				}
				principal += comp.GrossMinor
			}

			if comp.NetMinor > ^uint64(0)-net {
				return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("%s: collection item amount overflow", op))
			}

			net += comp.NetMinor
		}
		if principal != inst.PrincipalAmountMinor || net != obligation.PayableMinor {
			return repo.RepaymentBatchRow{}, cerr.Conflict(fmt.Errorf("%s: FC instructions do not match installment payable amount", op))
		}

		if obligation.PayableMinor > ^uint64(0)-plan.TotalMinor {
			return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("%s: aggregate amount overflow", op))
		}

		plan.TotalMinor += obligation.PayableMinor
		plan.Items = append(plan.Items, item)
	}
	if err := plan.ValidateNewPaymentLimits(); err != nil {
		return repo.RepaymentBatchRow{}, err
	}

	if err := plan.Validate(); err != nil {
		return repo.RepaymentBatchRow{}, cerr.InvalidArgument(fmt.Errorf("%s: invalid authorized plan: %w", op, err))
	}

	// Claims are committed before the network call. If FC is unavailable
	// afterwards, return the durable batch ID for safe future reconciliation.
	_, createErr := uc.CreateDurably(ctx, extcollection.CreateInput{Plan: plan, IdempotencyKey: key, ProviderCode: provider, URLs: urls})
	row, loadErr := uc.load(ctx, batchID)
	if loadErr == nil {
		if row.FinancialCollectionPaymentID == nil && (createNeedsExplicitRetry(row.LastReasonCode) ||
			(createErr != nil && collectionCommandFailureClass(createErr).RequiresOperationalIntervention())) {
			return repo.RepaymentBatchRow{}, createReviewError()
		}

		return row, nil
	}

	if createErr != nil {
		// Two concurrent requests may both miss the preflight idempotency
		// lookup. The unique (customer,idempotency_key) index selects one
		// winner. A loser resolves that persisted winner and verifies that
		// the caller selected the same installments. It must never mint an
		// alternate FC source or allocate the installment twice.
		var winner repo.RepaymentBatchRow
		recoveryErr := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			batchesQ := uc.batches.Conn(conn)
			var err error
			winner, err = batchesQ.GetByCustomerAndIdempotencyKey(ctx, profile.ID, key)
			return err
		})
		if recoveryErr == nil {
			winnerPlan, err := planFromRow(winner)
			if err != nil {
				return repo.RepaymentBatchRow{}, err
			}

			if !sameCollectionRequest(winnerPlan, selected, single) {
				return repo.RepaymentBatchRow{}, cerr.Conflict(fmt.Errorf("%s: idempotency key reused for another installment selection", op))
			}

			if winner.FinancialCollectionPaymentID == nil && createNeedsExplicitRetry(winner.LastReasonCode) {
				return repo.RepaymentBatchRow{}, createReviewError()
			}

			return winner, nil
		}

		return repo.RepaymentBatchRow{}, createErr
	}

	return repo.RepaymentBatchRow{}, loadErr
}

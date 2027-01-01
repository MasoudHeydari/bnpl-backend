package repaymentbatchuc

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/identifier"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// DefaultPostedApplier is the BNPL-side projection of an authoritative FC
// posting. It never creates/updates an FC journal or contacts a remote system.
// The caller supplies one transaction that also advances the batch to posted.
//
// Settlement evidence is written before installment MarkPaid so the existing
// payment-snapshot triggers accept batch settlement without synthetic
// PaymentAttempts. Legacy single-installment PaymentAttempt evidence remains
// valid for the installment-repayment path.
type DefaultPostedApplier struct {
	customer     repo.CustomerProfile
	contracts    repo.Contract
	installments repo.Installment
	charges      repo.InstallmentCharge
	accounts     repo.CreditAccount
	attempts     repo.PaymentAttempt
	batches      repo.RepaymentBatch
	ids          identifier.Generator
	clock        clock.Clock
}

var _ PostedApplier = (*DefaultPostedApplier)(nil)

// NewDefaultPostedApplier constructs the local FC posting applier.
func NewDefaultPostedApplier(
	customer repo.CustomerProfile,
	contracts repo.Contract,
	installments repo.Installment,
	charges repo.InstallmentCharge,
	accounts repo.CreditAccount,
	attempts repo.PaymentAttempt,
	batches repo.RepaymentBatch,
	ids identifier.Generator,
	clk clock.Clock,
) (*DefaultPostedApplier, error) {
	if customer == nil || contracts == nil || installments == nil || charges == nil ||
		accounts == nil || attempts == nil || batches == nil || ids == nil || clk == nil {
		return nil, fmt.Errorf("repaymentbatchuc.NewDefaultPostedApplier: missing dependency")
	}

	return &DefaultPostedApplier{
		customer: customer, contracts: contracts, installments: installments,
		charges: charges, accounts: accounts, attempts: attempts,
		batches: batches, ids: ids, clock: clk,
	}, nil
}

// ApplyPosted records immutable settlement evidence then settles
// installments, charges, exposure, and eligible contracts in one TX.
func (a *DefaultPostedApplier) ApplyPosted(
	ctx context.Context, tx repo.Tx, plan collectionpayment.Plan, result extcollection.Result,
) error {
	const op = "repaymentbatchuc.DefaultPostedApplier.ApplyPosted"
	if err := extcollection.VerifyPostedAllocations(plan, result); err != nil {
		return err
	}

	if result.PostedAt == nil || result.PostedAt.IsZero() {
		return cerr.Conflict(fmt.Errorf("%s: missing FC posting timestamp", op))
	}

	// Lock customer first, then all contracts, installments, charges and credit
	// accounts in deterministic order. This serializes settlement with other
	// customer-scoped payment and origination workflows.
	customerQ := a.customer.Tx(tx)
	profile, err := customerQ.LockByID(ctx, plan.CustomerID)
	if err != nil {
		return err
	}

	if profile.ExternalCustomerID != plan.ExternalCustomerID {
		return cerr.Conflict(fmt.Errorf("%s: FC obligor does not match customer", op))
	}

	cq := a.contracts.Tx(tx)
	iq := a.installments.Tx(tx)
	chq := a.charges.Tx(tx)
	aq := a.accounts.Tx(tx)
	pq := a.attempts.Tx(tx)
	batchesQ := a.batches.Tx(tx)

	contractIDs := make([]model.ContractID, 0)
	seenContracts := make(map[model.ContractID]struct{})
	accountIDs := make([]model.CreditAccountID, 0)
	seenAccounts := make(map[model.CreditAccountID]struct{})
	installmentIDs := make([]model.InstallmentID, 0, len(plan.Items))
	for _, item := range plan.Items {
		if _, ok := seenContracts[item.ContractID]; !ok {
			seenContracts[item.ContractID] = struct{}{}
			contractIDs = append(contractIDs, item.ContractID)
		}

		if _, ok := seenAccounts[item.CreditAccountID]; !ok {
			seenAccounts[item.CreditAccountID] = struct{}{}
			accountIDs = append(accountIDs, item.CreditAccountID)
		}

		installmentIDs = append(installmentIDs, item.InstallmentID)
	}

	sort.Slice(contractIDs, func(i, j int) bool { return contractIDs[i].String() < contractIDs[j].String() })
	sort.Slice(installmentIDs, func(i, j int) bool { return installmentIDs[i].String() < installmentIDs[j].String() })
	sort.Slice(accountIDs, func(i, j int) bool { return accountIDs[i].String() < accountIDs[j].String() })

	lockedContracts := make(map[model.ContractID]model.Contract, len(contractIDs))
	contracts, err := cq.LockByIDs(ctx, contractIDs)
	if err != nil {
		return err
	}
	if len(contracts) != len(contractIDs) {
		return cerr.Conflict(fmt.Errorf("%s: selected contracts not found", op))
	}
	for _, c := range contracts {

		if c.Status != model.ActiveContractStatus || c.CustomerID != plan.CustomerID ||
			c.Currency != plan.Currency {
			return cerr.Conflict(fmt.Errorf("%s: contract is not an active obligation", op))
		}

		lockedContracts[c.ID] = c
	}

	lockedInstallments := make(map[model.InstallmentID]model.Installment, len(installmentIDs))
	installments, err := iq.LockByIDs(ctx, installmentIDs)
	if err != nil {
		return err
	}
	if len(installments) != len(installmentIDs) {
		return cerr.Conflict(fmt.Errorf("%s: selected installments not found", op))
	}
	for _, inst := range installments {

		// A committed replay is handled at the batch transaction boundary.
		// Already-paid debt here means a different local operation won.
		if inst.Status == model.PaidInstallmentStatus {
			return cerr.Conflict(fmt.Errorf("%s: installment already settled by another operation", op))
		}

		if !inst.Status.IsActive() || inst.CustomerID != plan.CustomerID ||
			inst.Currency != plan.Currency {
			return cerr.Conflict(fmt.Errorf("%s: installment is not payable", op))
		}

		lockedInstallments[inst.ID] = inst
	}

	lockedCharges, err := chq.LockByInstallmentIDs(ctx, installmentIDs)
	if err != nil {
		return err
	}

	chargesByInstallment := make(map[model.InstallmentID][]model.InstallmentCharge, len(installmentIDs))
	for _, charge := range lockedCharges {
		chargesByInstallment[charge.InstallmentID] = append(chargesByInstallment[charge.InstallmentID], charge)
	}

	lockedAccounts := make(map[model.CreditAccountID]model.CreditAccount, len(accountIDs))
	accounts, err := aq.LockByIDs(ctx, accountIDs)
	if err != nil {
		return err
	}
	if len(accounts) != len(accountIDs) {
		return cerr.Conflict(fmt.Errorf("%s: selected accounts not found", op))
	}
	for _, account := range accounts {

		if !model.CreditBelongsToCustomer(account, profile, plan.Currency) {
			return cerr.Conflict(fmt.Errorf("%s: credit account does not belong to customer", op))
		}

		lockedAccounts[account.ID] = account
	}

	// posted_at is an accounting timestamp, not a synthetic provider_paid_at.
	// It is used only as local application time when FC does not supply a
	// verified provider payment timestamp.
	effectivePaidAt := result.PostedAt.UTC()
	if result.ProviderPaidAt != nil && !result.ProviderPaidAt.IsZero() {
		effectivePaidAt = result.ProviderPaidAt.UTC()
	}

	now := a.clock.Now().UTC()
	sort.Slice(plan.Items, func(i, j int) bool {
		return plan.Items[i].InstallmentID.String() < plan.Items[j].InstallmentID.String()
	})

	postingReferences := make(map[uuid.UUID]string, len(result.PostedAllocations))
	for _, posting := range result.PostedAllocations {
		postingReferences[posting.AllocationID] = strings.TrimSpace(posting.PostingReference)
	}
	allocations := make([]repo.RepaymentBatchSettlementAllocation, 0, len(plan.Items))
	payableByInstallment := make(map[model.InstallmentID]uint64, len(plan.Items))
	for _, item := range plan.Items {
		contract := lockedContracts[item.ContractID]
		installment := lockedInstallments[item.InstallmentID]
		account := lockedAccounts[item.CreditAccountID]
		if installment.Status == model.PaidInstallmentStatus {
			continue
		}

		if installment.ContractID == nil || *installment.ContractID != contract.ID ||
			contract.CreditAccountID != account.ID || account.CreditKind != item.CreditKind {
			return cerr.Conflict(fmt.Errorf("%s: installment/contract/product relationship changed", op))
		}

		charges := chargesByInstallment[item.InstallmentID]
		currentPayable, ok, err := model.CustomerPayableAmount(installment, charges)
		if err != nil {
			return err
		}

		var snapshotted uint64
		var postingRefs []string
		for _, component := range item.Components {
			if snapshotted > ^uint64(0)-component.NetMinor {
				return cerr.Conflict(fmt.Errorf("%s: item amount overflow", op))
			}

			snapshotted += component.NetMinor
			for _, allocation := range component.Allocations {
				if ref := postingReferences[allocation.ID]; ref != "" {
					postingRefs = append(postingRefs, ref)
				}
			}
		}

		if !ok || snapshotted != currentPayable {
			return cerr.Conflict(fmt.Errorf("%s: collection snapshot differs from current payable obligation", op))
		}

		if contract.RemainingPrincipalAmountMinor < installment.PrincipalAmountMinor ||
			account.ExposureAmountMinor < installment.PrincipalAmountMinor {
			return cerr.Conflict(fmt.Errorf("%s: principal/exposure inconsistent with FC posting", op))
		}

		payableByInstallment[item.InstallmentID] = snapshotted
		sort.Strings(postingRefs)
		postingReference := strings.Join(postingRefs, "|")
		if postingReference == "" {
			return cerr.Conflict(fmt.Errorf("%s: missing FC posting reference", op))
		}

		allocID, idErr := uuid.Parse(a.ids.Generate())
		if idErr != nil {
			return cerr.InternalError(fmt.Errorf("%s: generate settlement allocation id: %w", op, idErr))
		}

		allocations = append(allocations, repo.RepaymentBatchSettlementAllocation{
			ID:               allocID,
			InstallmentID:    item.InstallmentID,
			AmountMinor:      snapshotted,
			Currency:         plan.Currency,
			PostingReference: postingReference,
		})
	}

	if len(allocations) > 0 {
		evidence, err := collectionSettlementEvidence(result)
		if err != nil {
			return err
		}
		settlementID, idErr := uuid.Parse(a.ids.Generate())
		if idErr != nil {
			return cerr.InternalError(fmt.Errorf("%s: generate settlement id: %w", op, idErr))
		}

		if err := batchesQ.RecordSettlement(
			ctx,
			settlementID,
			plan.ID,
			result.CollectionPaymentID,
			result.SnapshotRevision,
			plan.Currency,
			plan.TotalMinor,
			*result.PostedAt,
			now,
			evidence,
			allocations,
		); err != nil {
			return err
		}
	}

	var chargeIDs []model.InstallmentChargeID
	for _, charge := range lockedCharges {
		if model.IsCustomerPayableCharge(charge) {
			chargeIDs = append(chargeIDs, charge.ID)
		}
	}
	if len(chargeIDs) > 0 {
		affected, err := chq.MarkSnapshottedChargeIDsPaid(ctx, chargeIDs, effectivePaidAt, now)
		if err != nil {
			return err
		}
		if affected != int64(len(chargeIDs)) {
			return cerr.Conflict(fmt.Errorf("%s: charge settlement changed concurrently", op))
		}
	}

	postings := make([]repo.CollectionInstallmentPosting, 0, len(plan.Items))
	for _, item := range plan.Items {
		installment := lockedInstallments[item.InstallmentID]
		postings = append(postings, repo.CollectionInstallmentPosting{
			InstallmentID: installment.ID, ContractID: item.ContractID, CreditAccountID: item.CreditAccountID,
			PaidAmountMinor: payableByInstallment[item.InstallmentID], PrincipalAmountMinor: installment.PrincipalAmountMinor, Currency: plan.Currency,
		})
	}
	if err := iq.MarkCollectionPaid(ctx, postings, effectivePaidAt, now); err != nil {
		return err
	}
	if err := aq.ApplyCollectionPrincipal(ctx, postings, effectivePaidAt, now); err != nil {
		return err
	}
	updatedContracts, err := cq.ReduceCollectionPrincipal(ctx, postings, now)
	if err != nil {
		return err
	}
	for _, contract := range updatedContracts {
		lockedContracts[contract.ID] = contract
	}

	// Keep the original completion conditions in Core, read the complete
	// candidate set once, then transition only the verified eligible subset.
	var completionCandidates []model.ContractID
	for _, id := range contractIDs {
		if lockedContracts[id].RemainingPrincipalAmountMinor == 0 {
			completionCandidates = append(completionCandidates, id)
		}
	}
	all, err := iq.ListByContractIDs(ctx, completionCandidates)
	if err != nil {
		return err
	}
	counts := make(map[model.ContractID]int, len(completionCandidates))
	blocked := make(map[model.ContractID]bool, len(completionCandidates))
	for _, installment := range all {
		if installment.ContractID == nil {
			return cerr.Conflict(fmt.Errorf("%s: contract installment identity missing", op))
		}
		id := *installment.ContractID
		counts[id]++
		if installment.Status != model.PaidInstallmentStatus {
			blocked[id] = true
		}
	}
	var eligible []model.ContractID
	for _, id := range completionCandidates {
		if counts[id] != lockedContracts[id].InstallmentCount {
			return cerr.Conflict(fmt.Errorf("%s: contract installment count mismatch", op))
		}
		if !blocked[id] {
			eligible = append(eligible, id)
		}
	}
	charges, err := chq.ListContractsWithUnpaidCustomerDebitCharges(ctx, eligible)
	if err != nil {
		return err
	}
	for _, id := range charges {
		blocked[id] = true
	}
	withoutCharges := make([]model.ContractID, 0, len(eligible))
	for _, id := range eligible {
		if !blocked[id] {
			withoutCharges = append(withoutCharges, id)
		}
	}
	attempts, err := pq.ListContractsWithBlockingAttempts(ctx, withoutCharges)
	if err != nil {
		return err
	}
	for _, id := range attempts {
		blocked[id] = true
	}
	complete := make([]model.ContractID, 0, len(withoutCharges))
	for _, id := range withoutCharges {
		if !blocked[id] {
			complete = append(complete, id)
		}
	}
	if err := cq.MarkCollectionContractsCompleted(ctx, complete, now, now); err != nil {
		return err
	}

	return nil
}

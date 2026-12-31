//go:build development && integration

package invariants

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/repaymentbatchrp"
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

// Exercises the actual BNPL usecase, journal, repository and posted applier
// against isolated PostgreSQL and the FC in-process simulator. No live funds.
func TestCollectionSepLifecycleHistoricalReceiptAppliesOnce(t *testing.T) {
	for _, loss := range []string{"none", "admission", "replacement", "penalty-waiver", "batch", "monthly", "prepare", "start", "prepare-denied", "reconciliation-backoff", "expired-action-replay", "overlap-single-batch", "overlap-batch-batch", "release-start-race", "allocation-mismatch", "stale-entitlement", "stale-customer", "stale-currency", "stale-charge", "post-prepare-charge", "post-prepare-customer", "post-prepare-principal", "post-prepare-installment-status", "post-prepare-invariants", "start-denied", "start-unavailable-no-intent", "receipt-conflict", "post-replacement-reversal", "aggregate-stale", "receipt-race-exact", "receipt-race-conflict", "legacy-block-canceled", "legacy-block-failed", "legacy-abandoned-cancel"} {
		t.Run(loss, func(t *testing.T) { exerciseCollectionSepLifecycle(t, loss) })
	}
}

type lostCollectionCommand struct {
	extcollection.Client
	prepareError      error
	prepareCalls      atomic.Int32
	sourceCalls       atomic.Int32
	getCalls          atomic.Int32
	lateAction        *extcollection.Result
	losePrepare       bool
	loseStart         bool
	loseAdmission     bool
	loseReplacement   bool
	corruptPosting    string
	startError        error
	startCalls        int
	failGet           bool
	aggregateOverride int64
}

func (c *lostCollectionCommand) GetByID(ctx context.Context, id string) (extcollection.Result, error) {
	c.getCalls.Add(1)
	if c.lateAction != nil && c.lateAction.CollectionPaymentID == id {
		return *c.lateAction, nil
	}

	if c.failGet {
		return extcollection.Result{}, context.DeadlineExceeded
	}
	result, err := c.Client.GetByID(ctx, id)
	if c.aggregateOverride > 0 {
		result.AggregateRevision = c.aggregateOverride
	}
	if err != nil || len(result.PostedAllocations) == 0 {
		return result, err
	}
	switch c.corruptPosting {
	case "missing":
		result.PostedAllocations = nil
	case "amount":
		result.PostedAllocations[0].AmountMinor++
	case "foreign":
		result.PostedAllocations[0].AllocationID = uuid.New()
	case "reference":
		result.PostedAllocations[0].PostingReference = ""
	case "receipt", "history":
		if result.ReceiptFirstAccounting != nil {
			copy := *result.ReceiptFirstAccounting
			if c.corruptPosting == "receipt" {
				copy.ReceiptID = uuid.NewString()
			} else {
				copy.HistoricalIntentStatus = extcollection.HistoricalIntentProcessing
				copy.HistoricalAttemptStatus = extcollection.HistoricalAttemptStarted
			}
			result.ReceiptFirstAccounting = &copy
		}
	}
	return result, nil
}

func (c *lostCollectionCommand) GetBySource(ctx context.Context, id uuid.UUID) (extcollection.Result, error) {
	c.sourceCalls.Add(1)
	return c.Client.GetBySource(ctx, id)
}

func (c *lostCollectionCommand) Prepare(ctx context.Context, plan collectionpayment.Plan, key string) (extcollection.Result, error) {
	c.prepareCalls.Add(1)
	if c.prepareError != nil {
		return extcollection.Result{}, c.prepareError
	}

	result, err := c.Client.Prepare(ctx, plan, key)
	if err == nil && c.losePrepare {
		c.losePrepare = false
		return extcollection.Result{}, context.DeadlineExceeded
	}
	return result, err
}

func (c *lostCollectionCommand) Start(ctx context.Context, id, key, provider string, urls extcollection.ReturnURLs, revision int64) (extcollection.Result, error) {
	c.startCalls++
	if c.startError != nil {
		return extcollection.Result{}, c.startError
	}
	result, err := c.Client.Start(ctx, id, key, provider, urls, revision)
	if err == nil && c.loseStart {
		c.loseStart = false
		return extcollection.Result{}, context.DeadlineExceeded
	}
	return result, err
}

func (c *lostCollectionCommand) AdmitCollectionSepRetry(ctx context.Context, input extcollection.AdmitSepRetryInput) (extcollection.SepRetryAdmission, error) {
	result, err := c.Client.AdmitCollectionSepRetry(ctx, input)
	if err == nil && c.loseAdmission {
		c.loseAdmission = false
		return extcollection.SepRetryAdmission{}, context.DeadlineExceeded
	}
	return result, err
}
func (c *lostCollectionCommand) StartCollectionSepReplacement(ctx context.Context, input extcollection.StartSepReplacementInput) (extcollection.ReplacementReceipt, error) {
	result, err := c.Client.StartCollectionSepReplacement(ctx, input)
	if err == nil && c.loseReplacement {
		c.loseReplacement = false
		return extcollection.ReplacementReceipt{}, context.DeadlineExceeded
	}
	return result, err
}

// Hold both independently loaded status observations at the network boundary
// until both workers have entered Reconcile, then release them concurrently.
type concurrentCollectionObservation struct {
	extcollection.Client
	ready   chan<- struct{}
	proceed <-chan struct{}
}

func (c concurrentCollectionObservation) GetByID(ctx context.Context, id string) (extcollection.Result, error) {
	result, err := c.Client.GetByID(ctx, id)
	if err != nil {
		return result, err
	}
	select {
	case c.ready <- struct{}{}:
	case <-ctx.Done():
		return extcollection.Result{}, ctx.Err()
	}
	select {
	case <-c.proceed:
		return result, nil
	case <-ctx.Done():
		return extcollection.Result{}, ctx.Err()
	}
}

// releaseStartBarrier pauses both distinct financial RPCs at the external
// boundary. FC, not request goroutine ordering, arbitrates the winner.
type releaseStartBarrier struct {
	extcollection.Client
	ready   chan<- struct{}
	proceed <-chan struct{}
}

func (c releaseStartBarrier) wait(ctx context.Context) error {
	select {
	case c.ready <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-c.proceed:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c releaseStartBarrier) Start(ctx context.Context, id, key, provider string, urls extcollection.ReturnURLs, revision int64) (extcollection.Result, error) {
	if err := c.wait(ctx); err != nil {
		return extcollection.Result{}, err
	}
	return c.Client.Start(ctx, id, key, provider, urls, revision)
}

func (c releaseStartBarrier) ReleaseUnstarted(ctx context.Context, in extcollection.ReleaseInput) (extcollection.ReleaseReceipt, error) {
	if err := c.wait(ctx); err != nil {
		return extcollection.ReleaseReceipt{}, err
	}
	return c.Client.ReleaseUnstarted(ctx, in)
}

func exerciseCollectionSepLifecycle(t *testing.T, loss string) {
	count, principal := 1, 100
	if loss == "batch" || strings.HasPrefix(loss, "overlap-") {
		count, principal = 2, 200
	}
	kind := model.PayInInstallmentsCreditKind
	if loss == "monthly" {
		kind = model.PayNextMonthCreditKind
	}
	f := newFixtureWithInstallmentShape(t, true, count, 1, principal, kind)
	ctx := f.ctx
	now := time.Now().UTC().Truncate(time.Microsecond)
	fixed := clock.NewFixed(now, time.UTC)
	clk := &fixed
	var externalCustomer, subject, merchant, account uuid.UUID
	require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT p.external_customer_id,p.external_subject_id,m.external_merchant_id,c.credit_account_id
FROM contracts c JOIN customer_profiles p ON p.id=c.customer_id JOIN merchant_profiles m ON m.id=c.merchant_profile_id WHERE c.id=$1`, f.contract).Scan(&externalCustomer, &subject, &merchant, &account))
	f.exec(t, "UPDATE credit_accounts SET limit_amount_minor=$2,exposure_amount_minor=$2 WHERE id=$1", account, principal)
	// The existing invariant fixture quote uses a 300 bps commission. Carry
	// the same authorized fixture economics into simulated FC recognition.
	commission := (principal*300 + 5000) / 10000
	f.exec(t, insertPayoutQuoteSQL, f.contract, commission)
	fc, err := financialcorefake.New(financialcorefake.Config{}, clk)
	require.NoError(t, err)
	entitlement, err := fc.RecordMerchantEntitlement(ctx, extcheckout.RecordMerchantEntitlementInput{
		SourceType: "bnpl_contract", SourceID: f.contract.String(), ExternalMerchantID: merchant.String(),
		ExternalCustomerID: externalCustomer.String(), Currency: "IRR", ReceivableAmountMinor: int64(principal), MerchantPayableAmountMinor: int64(principal),
		MerchantTransactionFeeAmountMinor: int64(commission),
	})
	require.NoError(t, err)
	// The isolated contract must carry the actual recorded fixture entitlement,
	// as it does following genuine checkout activation.
	f.exec(t, "UPDATE contracts SET financial_merchant_entitlement_id=$2 WHERE id=$1", f.contract, entitlement.MerchantEntitlementID)
	recognition, err := fc.RecognizedReceivableReference(entitlement.MerchantEntitlementID.String())
	require.NoError(t, err)
	share := uuid.New()
	plan := collectionpayment.Plan{
		ID: uuid.New(), CustomerID: model.CustomerID(f.customer), ExternalCustomerID: model.ExternalCustomerID(externalCustomer),
		Currency: model.IRRCurrency, TotalMinor: 100, Description: "collection fixture",
		Items: []collectionpayment.Item{{
			ID: uuid.New(), InstallmentID: model.InstallmentID(f.installment), ContractID: model.ContractID(f.contract),
			CreditAccountID: model.CreditAccountID(account), CreditKind: kind,
			MerchantID: model.ExternalMerchantID(merchant), MerchantEntitlementID: entitlement.MerchantEntitlementID,
			FundingShares: []collectionpayment.FundingShare{{ID: share, Model: collectionpayment.FundingPlatform,
				Funder: collectionpayment.Party{Type: "platform"}, FinancialRelationshipID: "funding-fixture"}},
			Components: []collectionpayment.Component{{
				ID: uuid.New(), Kind: collectionpayment.PrincipalComponent, FinancialClaimID: entitlement.MerchantEntitlementID.String(),
				Assessment: collectionpayment.Assessment{SourceType: "fixture", SourceID: "assessment", SourceVersion: 1,
					PolicyReference: "collection-policy", PolicyVersion: "1", AssessedAt: now},
				GrossMinor: 100, NetMinor: 100,
				Allocations: []collectionpayment.Allocation{{ID: uuid.New(), Purpose: collectionpayment.ReceivableRecoveryPurpose,
					BeneficiaryType: "platform", AmountMinor: 100, RuleReference: "collection-rule", RuleVersion: "1",
					EntitlementReference: entitlement.MerchantEntitlementID.String(), RecognitionReference: recognition, FundingShareID: &share}},
			}},
		}},
	}
	if loss == "batch" || strings.HasPrefix(loss, "overlap-") {
		secondInstallment := uuid.New()
		f.exec(t, `INSERT INTO installments(id,decision_id,contract_id,customer_id,merchant_profile_id,installment_order,currency,principal_amount_minor,total_amount_minor,due_at,grace_period_days,collections_policy_id,collections_policy_version,collections_default_after_days,status)
SELECT $1,decision_id,contract_id,customer_id,merchant_profile_id,2,currency,principal_amount_minor,total_amount_minor,due_at,grace_period_days,collections_policy_id,collections_policy_version,collections_default_after_days,'scheduled'
FROM installments WHERE id=$2`, secondInstallment, f.installment)
		second := plan.Items[0]
		second.ID = uuid.New()
		second.InstallmentID = model.InstallmentID(secondInstallment)
		secondShare := uuid.New()
		second.FundingShares = append([]collectionpayment.FundingShare(nil), second.FundingShares...)
		second.FundingShares[0].ID = secondShare
		second.Components = append([]collectionpayment.Component(nil), second.Components...)
		second.Components[0].ID = uuid.New()
		second.Components[0].Assessment.SourceID = secondInstallment.String()
		second.Components[0].Allocations = append([]collectionpayment.Allocation(nil), second.Components[0].Allocations...)
		second.Components[0].Allocations[0].ID = uuid.New()
		second.Components[0].Allocations[0].FundingShareID = &secondShare
		plan.Items = append(plan.Items, second)
		plan.TotalMinor = 200
	}

	if loss == "penalty-waiver" {
		penaltyID, waiverID := uuid.New(), uuid.New()
		for _, charge := range []struct {
			id     uuid.UUID
			kind   string
			amount int
		}{
			{penaltyID, "late_fee", 20}, {waiverID, "waiver", 5},
		} {
			f.exec(t, `INSERT INTO installment_charges(id,installment_id,charge_type,charge_status,amount_minor,currency,payer_type,recipient_type,policy_id,policy_version,assessed_at,metadata)
VALUES($1,$2,$3,'applied',$4,'IRR','customer','platform','collection-policy','1',$5,'{}')`, charge.id, f.installment, charge.kind, charge.amount, now)
		}
		plan.Items[0].Components = append(plan.Items[0].Components, collectionpayment.Component{
			ID: uuid.New(), Kind: collectionpayment.LateFeeComponent, GrossMinor: 20, NetMinor: 15,
			Assessment: collectionpayment.Assessment{SourceType: "installment_charge", SourceID: penaltyID.String(), SourceVersion: 1, PolicyReference: "collection-policy", PolicyVersion: "1", AssessedAt: now},
			Adjustments: []collectionpayment.Adjustment{{ID: waiverID, Kind: "waiver", AmountMinor: 5,
				Assessment: collectionpayment.Assessment{SourceType: "installment_charge", SourceID: waiverID.String(), SourceVersion: 1, PolicyReference: "collection-policy", PolicyVersion: "1", AssessedAt: now}}},
			Allocations: []collectionpayment.Allocation{{ID: uuid.New(), Purpose: collectionpayment.PlatformRevenuePurpose,
				BeneficiaryType: "platform", AmountMinor: 15, RuleReference: "collection-rule", RuleVersion: "1"}},
		})
		plan.TotalMinor = 115
	}

	batches := repaymentbatchrp.New()
	ids := uuidgen.New()
	applier, err := repaymentbatchuc.NewDefaultPostedApplier(customerprofilerp.New(), contractrp.New(), installmentrp.New(),
		installmentchargerp.New(), creditaccountrp.New(), paymentattemptrp.New(), batches, ids, clk)
	require.NoError(t, err)
	reassessments := 0
	client := &lostCollectionCommand{Client: fc, losePrepare: loss == "prepare", loseStart: loss == "start", loseAdmission: loss == "admission", loseReplacement: loss == "replacement"}
	uc, err := repaymentbatchuc.New(f.pool, batches, client, financialcommandexecutionrp.New(), customerprofilerp.New(),
		installmentrp.New(), contractrp.New(), creditaccountrp.New(), merchantprofilerp.New(), installmentchargerp.New(),
		ids, applier, clk, func(context.Context, model.CustomerID) error { reassessments++; return nil })
	require.NoError(t, err)
	restart := func() *repaymentbatchuc.UseCase {
		t.Helper()
		restarted, restartErr := repaymentbatchuc.New(f.pool, repaymentbatchrp.New(), client, financialcommandexecutionrp.New(),
			customerprofilerp.New(), installmentrp.New(), contractrp.New(), creditaccountrp.New(), merchantprofilerp.New(), installmentchargerp.New(),
			ids, applier, clk, func(context.Context, model.CustomerID) error { reassessments++; return nil })
		require.NoError(t, restartErr)
		return restarted
	}
	if strings.HasPrefix(loss, "legacy-") {
		attempt := f.attempt(t)
		switch loss {
		case "legacy-block-canceled":
			f.exec(t, "UPDATE payment_attempts SET state='canceled',canceled_at=now(),failure_code=NULL,financial_outcome_resolved=false WHERE id=$1", attempt)
		case "legacy-block-failed":
			f.exec(t, "UPDATE payment_attempts SET state='failed',failed_at=now(),failure_code='provider_unknown',financial_outcome_resolved=false WHERE id=$1", attempt)
		case "legacy-abandoned-cancel":
			f.exec(t, "UPDATE payment_attempts SET state='canceled',canceled_at=now(),failure_code='session_creation_retry_exhausted',financial_outcome_resolved=false WHERE id=$1", attempt)
		}
		var pending []model.InstallmentID
		require.NoError(t, f.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
			var err error
			pending, err = paymentattemptrp.New().Conn(conn).ListInstallmentIDsWithUnresolvedRepayment(ctx, plan.CustomerID, []model.InstallmentID{model.InstallmentID(f.installment)})
			return err
		}))
		if loss == "legacy-abandoned-cancel" {
			require.Empty(t, pending)
			_, err := uc.PrepareDurably(ctx, plan, "legacy-claim")
			require.NoError(t, err, "the existing conclusive never-dispatched exception remains valid")
		} else {
			assert.Equal(t, []model.InstallmentID{model.InstallmentID(f.installment)}, pending)
			_, err := uc.PrepareDurably(ctx, plan, "legacy-claim")
			assert.Error(t, err, "unresolved legacy attempt must block new Collection")
			var active int
			require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", plan.ID).Scan(&active))
			assert.Zero(t, active)
		}
		return
	}
	if strings.HasPrefix(loss, "stale-") {
		// A stale (internally self-consistent) accepted-plan candidate must be
		// rejected under the database lock, before reserving or contacting FC.
		item := &plan.Items[0]
		switch loss {
		case "stale-entitlement":
			item.MerchantEntitlementID = model.ExternalMerchantEntitlementID(uuid.New())
		case "stale-customer":
			plan.ExternalCustomerID = model.ExternalCustomerID(uuid.New())
		case "stale-currency":
			plan.Currency = model.USDCurrency
		case "stale-charge":
			// A real customer-payable charge appeared after the principal
			// snapshot was prepared. It must not be silently omitted.
			f.exec(t, `INSERT INTO installment_charges(id,installment_id,charge_type,charge_status,amount_minor,currency,payer_type,recipient_type,policy_id,policy_version,assessed_at,metadata)
VALUES($1,$2,'late_fee','applied',20,'IRR','customer','platform','collection-policy','1',$3,'{}')`, uuid.New(), f.installment, now)
		}
		item.FundingShares = nil
		component := &item.Components[0]
		component.FinancialClaimID = item.MerchantEntitlementID.String()
		allocation := &component.Allocations[0]
		allocation.FundingShareID = nil
		allocation.BeneficiaryType, allocation.BeneficiaryID = "platform", ""
		allocation.EntitlementReference = item.MerchantEntitlementID.String()
		allocation.RecognitionReference = item.MerchantEntitlementID.String()
		require.NoError(t, plan.Validate())
		_, err := uc.PrepareDurably(ctx, plan, loss)
		require.Error(t, err)
		var batches, claims int
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batches WHERE id=$1", plan.ID).Scan(&batches))
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1", plan.ID).Scan(&claims))
		require.Zero(t, batches, "stale financial facts must fail before durable batch creation")
		require.Zero(t, claims, "stale financial facts must not reserve an installment")
		_, getErr := fc.GetBySource(ctx, plan.ID)
		require.Error(t, getErr, "no collection may be created at FC")
		return
	}
	if strings.HasPrefix(loss, "overlap-") {
		verifyOverlappingCollectionPlans(t, f, uc, fc, plan, model.ExternalSubjectID(subject), loss == "overlap-single-batch")
		return
	}
	if loss == "prepare-denied" {
		resolver, err := repaymentbatchuc.NewPrincipalFinancialInstructionsResolver(ids)
		require.NoError(t, err)
		uc.WithFinancialInstructionsResolver(resolver)
		client.prepareError = extcheckout.NewFailure(extcheckout.FailureClassPermanentInvalidInput, cerr.InvalidArgument(assert.AnError))
		_, createErr := uc.CreateForCustomer(ctx, model.ExternalSubjectID(subject), []model.InstallmentID{model.InstallmentID(f.installment)}, "denied-prepare")
		assert.Error(t, createErr, "a deterministic invalid Prepare must not become an API success")
		var id uuid.UUID
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT id FROM repayment_batches WHERE idempotency_key='denied-prepare'").Scan(&id))
		var due time.Time
		var generation, failureCount int64
		var reason string
		var retryReason *string
		readSchedule := func() {
			t.Helper()
			require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT next_reconciliation_at,reconciliation_generation,last_reason_code,reconciliation_consecutive_failures,reconciliation_retry_reason FROM repayment_batches WHERE id=$1", id).Scan(
				&due,
				&generation,
				&reason,
				&failureCount,
				&retryReason,
			))
		}
		readSchedule()
		require.Zero(t, generation)
		require.Zero(t, failureCount)
		require.Nil(t, retryReason)
		require.Equal(t, "prepare_permanent_invalid_input", reason)
		require.True(t, due.Equal(now.Add(5*time.Minute)))
		sourceCalls := client.sourceCalls.Load()

		assertUnresolved := func() {
			t.Helper()
			var claims, exposure, settlements int
			var financialID *string
			require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", id).Scan(&claims))
			require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT exposure_amount_minor FROM credit_accounts WHERE id=$1", account).Scan(&exposure))
			require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_settlements WHERE batch_id=$1", id).Scan(&settlements))
			require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT financial_collection_payment_id FROM repayment_batches WHERE id=$1", id).Scan(&financialID))
			require.Equal(t, 1, claims)
			require.Equal(t, principal, exposure)
			require.Zero(t, settlements)
			require.Nil(t, financialID)
			require.EqualValues(t, 1, client.prepareCalls.Load())
			require.Equal(t, "prepare_permanent_invalid_input", reason)
		}
		assertUnresolved()
		for attempt := int64(1); attempt <= 2; attempt++ {
			// Observe the exact database timestamp, including its microsecond
			// precision; the claim selector uses <= rather than <.
			previousDue := due
			fixed.Time = previousDue.Add(-time.Microsecond)
			require.NoError(t, uc.ReconcileDue(ctx, 2))
			readSchedule()
			require.True(t, due.Equal(previousDue))
			require.Equal(t, attempt-1, generation)
			require.Equal(t, attempt-1, failureCount)
			require.Equal(t, sourceCalls+int32(attempt)-1, client.sourceCalls.Load())

			uc = restart()
			fixed.Time = previousDue
			err := uc.ReconcileDue(ctx, 2)
			require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "expected source lookup to report NOT_FOUND: %v", err)
			readSchedule()
			require.Equal(t, attempt, generation)
			require.Equal(t, attempt, failureCount)
			require.NotNil(t, retryReason)
			require.Equal(t, "operational_review", *retryReason)
			require.Equal(t, sourceCalls+int32(attempt), client.sourceCalls.Load())
			require.True(t, due.Equal(previousDue.Add(5*time.Minute)))
			assertUnresolved()
		}
		return
	}
	var preparedEvidence extcollection.Result
	if loss == "prepare" {
		_, err := uc.PrepareDurably(ctx, plan, "prepare-operation")
		require.Error(t, err)
		preparedEvidence, err = fc.GetBySource(ctx, plan.ID)
		require.NoError(t, err)
		require.NotEmpty(t, preparedEvidence.CollectionPaymentID)
		uc = restart()
		recovered, err := uc.Reconcile(ctx, plan.ID)
		require.NoError(t, err)
		require.Equal(t, preparedEvidence.CollectionPaymentID, recovered.CollectionPaymentID)
	}
	prepared, err := uc.PrepareDurably(ctx, plan, "prepare-operation")
	require.NoError(t, err)
	replay, err := uc.PrepareDurably(ctx, plan, "prepare-operation")
	require.NoError(t, err)
	require.Equal(t, prepared.CollectionPaymentID, replay.CollectionPaymentID)
	if loss == "prepare" {
		require.Equal(t, preparedEvidence.CollectionPaymentID, prepared.CollectionPaymentID)
		require.Equal(t, preparedEvidence.SnapshotRevision, prepared.SnapshotRevision)
	}
	urls := extcollection.ReturnURLs{Success: "https://local.test/success", Failure: "https://local.test/failure", Cancel: "https://local.test/cancel"}
	owner := model.ExternalSubjectID(subject)
	if strings.HasPrefix(loss, "post-prepare-") && loss != "post-prepare-invariants" {
		switch loss {
		case "post-prepare-charge":
			f.exec(t, `INSERT INTO installment_charges(id,installment_id,charge_type,charge_status,amount_minor,currency,payer_type,recipient_type,policy_id,policy_version,assessed_at,metadata)
VALUES($1,$2,'late_fee','applied',20,'IRR','customer','platform','collection-policy','1',$3,'{}')`, uuid.New(), f.installment, now)
		case "post-prepare-customer":
			f.exec(t, `UPDATE customer_profiles SET status='deactivated' WHERE id=$1`, f.customer)
		case "post-prepare-principal":
			f.exec(t, `UPDATE installments SET principal_amount_minor=principal_amount_minor+1,total_amount_minor=total_amount_minor+1 WHERE id=$1`, f.installment)
		case "post-prepare-installment-status":
			f.exec(t, `UPDATE installments SET status='canceled' WHERE id=$1`, f.installment)
		default:
			t.Fatal("unrecognized post-Prepare mutation")
		}
		result, startErr := uc.StartForCustomer(ctx, owner, plan.ID, "first-start", "sep", urls)
		assert.Error(t, startErr, "changed financial or eligibility facts must not authorize first Start")
		assert.Empty(t, result.PaymentLink)
		assert.Zero(t, client.startCalls, "no financial Start dispatch on stale facts")
		var key *string
		var active int
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT start_idempotency_key FROM repayment_batches WHERE id=$1", plan.ID).Scan(&key))
		require.Nil(t, key, "must not persist dispatch authority for stale debt")
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", plan.ID).Scan(&active))
		require.Equal(t, 1, active, "no local release without FC proof")
		return
	}
	if loss == "post-prepare-invariants" {
		// Existing schema guards forbid changing these authoritative facts;
		// no trigger or privilege is disabled to simulate an impossible state.
		for _, statement := range []struct {
			sql  string
			args []any
		}{
			{`UPDATE customer_profiles SET external_customer_id=$2 WHERE id=$1`, []any{f.customer, uuid.New()}},
			{`UPDATE contracts SET currency='EUR' WHERE id=$1`, []any{f.contract}},
			{`UPDATE contracts SET financial_merchant_entitlement_id=$2 WHERE id=$1`, []any{f.contract, uuid.New()}},
			{`UPDATE repayment_batches SET snapshot_revision=snapshot_revision+1 WHERE id=$1`, []any{plan.ID}},
		} {
			_, mutationErr := f.pool.Pool.Exec(ctx, statement.sql, statement.args...)
			require.Error(t, mutationErr, statement.sql)
		}
		// Nonfinancial presentation changes remain permitted. The accepted
		// amount, identity and eligibility have not changed.
		f.exec(t, `UPDATE merchant_profiles SET display_name='updated presentation' WHERE external_merchant_id=$1`, merchant)
		result, err := uc.StartForCustomer(ctx, owner, plan.ID, "first-start", "sep", urls)
		require.NoError(t, err)
		require.NotEmpty(t, result.PaymentLink)
		require.Equal(t, 1, client.startCalls)
		return
	}
	if loss == "reconciliation-backoff" {
		original, err := uc.StartForCustomer(
			ctx,
			owner,
			plan.ID,
			"backoff-start",
			"sep",
			urls,
		)
		require.NoError(t, err)
		require.NotEmpty(t, original.PaymentLink)
		client.failGet = true
		var due time.Time
		var generation, failureCount int64
		var reason *string
		readSchedule := func() {
			t.Helper()
			require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT next_reconciliation_at,reconciliation_generation,reconciliation_retry_reason,reconciliation_consecutive_failures FROM repayment_batches WHERE id=$1", plan.ID).Scan(&due, &generation, &reason, &failureCount))
		}
		readSchedule()
		require.Zero(t, generation)
		require.Zero(t, failureCount)
		before := client.getCalls.Load()
		for attempt, delay := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute} {
			fixed.Time = due
			err := uc.ReconcileDue(ctx, 2)
			require.ErrorIs(t, err, context.DeadlineExceeded)
			readSchedule()
			require.EqualValues(t, attempt+1, generation)
			require.EqualValues(t, attempt+1, failureCount)
			require.EqualValues(t, before+int32(attempt)+1, client.getCalls.Load())
			assert.True(
				t,
				due.Equal(fixed.Time.Add(delay)),
				"attempt %d should schedule %s; actual %s",
				attempt+1,
				delay,
				due.Sub(fixed.Time),
			)
			if assert.NotNil(t, reason) {
				assert.Equal(t, "reconciliation_failed", *reason)
			}
			var active, exposure int
			require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", plan.ID).Scan(&active))
			require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT exposure_amount_minor FROM credit_accounts WHERE id=$1", account).Scan(&exposure))
			require.Equal(t, 1, active)
			require.Equal(t, principal, exposure)
		}
		// Successful polling clears the consecutive failure streak. The lease
		// generation remains monotonic; the next failure starts at base delay.
		client.failGet = false
		fixed.Time = due
		require.NoError(t, uc.ReconcileDue(ctx, 2))
		readSchedule()
		require.EqualValues(t, 4, generation)
		require.Zero(t, failureCount)
		require.Nil(t, reason)
		client.failGet = true
		fixed.Time = due
		require.ErrorIs(t, uc.ReconcileDue(ctx, 2), context.DeadlineExceeded)
		readSchedule()
		require.EqualValues(t, 5, generation)
		require.EqualValues(t, 1, failureCount)
		require.NotNil(t, reason)
		require.Equal(t, "reconciliation_failed", *reason)
		require.True(t, due.Equal(fixed.Time.Add(30*time.Second)))
		return
	}
	if loss == "expired-action-replay" {
		result, err := uc.StartForCustomer(ctx, owner, plan.ID, "first-start", "sep", urls)
		require.NoError(t, err)
		require.NotEmpty(t, result.PaymentLink, "a genuine current action must remain visible")
		// Simulate an already fetched FC observation returning late. Its exact
		// accepted snapshot, financial identity and aggregate revision are real.
		client.lateAction = &result
		fixed.Time = fixed.Time.Add(11 * time.Minute)
		view, err := uc.GetForCustomer(ctx, owner, plan.ID)
		require.NoError(t, err)
		require.Empty(t, view.RedirectURL, "GET already suppresses the expired action")
		replayed, err := uc.StartForCustomer(ctx, owner, plan.ID, "first-start", "sep", urls)
		require.NoError(t, err)
		assert.Empty(t, replayed.PaymentLink, "exact Start replay must apply the same expiry gate as GET")
		require.Equal(t, 1, client.startCalls, "the previous authorized Start must not be sent again")
		return
	}
	if loss == "release-start-race" {
		ready, proceed := make(chan struct{}, 2), make(chan struct{})
		shared := releaseStartBarrier{Client: fc, ready: ready, proceed: proceed}
		racingUC, err := repaymentbatchuc.New(f.pool, batches, shared, financialcommandexecutionrp.New(), customerprofilerp.New(),
			installmentrp.New(), contractrp.New(), creditaccountrp.New(), merchantprofilerp.New(), installmentchargerp.New(),
			ids, applier, clk, func(context.Context, model.CustomerID) error { return nil })
		require.NoError(t, err)
		raceCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		startDone, releaseDone := make(chan error, 1), make(chan error, 1)
		go func() {
			_, err := racingUC.StartForCustomer(raceCtx, owner, plan.ID, "race-start", "sep", urls)
			startDone <- err
		}()
		go func() { _, err := racingUC.ReleaseForCustomer(raceCtx, owner, plan.ID); releaseDone <- err }()
		for i := 0; i < 2; i++ {
			select {
			case <-ready:
			case <-raceCtx.Done():
				t.Fatal("both financial operations must reach the barrier")
			}
		}
		close(proceed)
		startErr, releaseErr := <-startDone, <-releaseDone
		require.True(t, startErr == nil || releaseErr == nil, "at least one FC operation succeeds: start=%v release=%v", startErr, releaseErr)
		remote, err := fc.GetByID(ctx, prepared.CollectionPaymentID)
		require.NoError(t, err)
		_, err = uc.Reconcile(ctx, plan.ID)
		require.NoError(t, err)
		var claims, settlements, exposure int
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, plan.ID).Scan(&claims))
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batch_settlements WHERE batch_id=$1`, plan.ID).Scan(&settlements))
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT exposure_amount_minor FROM credit_accounts WHERE id=$1`, account).Scan(&exposure))
		if remote.Status == extcollection.Released {
			require.Error(t, startErr)
			require.Empty(t, remote.PaymentIntentID)
			require.Zero(t, claims)
		} else {
			require.Error(t, releaseErr)
			require.NotEmpty(t, remote.PaymentIntentID)
			require.Equal(t, 1, claims)
		}
		require.Equal(t, 0, settlements)
		require.Equal(t, principal, exposure)
		return
	}
	if loss == "start-denied" || loss == "start-unavailable-no-intent" {
		class := extcheckout.FailureClassPermanentFailedPrecondition
		if loss == "start-unavailable-no-intent" {
			class = extcheckout.FailureClassAmbiguous
		}
		client.startError = extcheckout.NewFailure(class, context.DeadlineExceeded)
		_, err := uc.StartForCustomer(ctx, owner, plan.ID, "start-operation", "sep", urls)
		require.Error(t, err)
		var reason, status string
		var claims, settlements, exposure int
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT status,COALESCE(last_reason_code,'') FROM repayment_batches WHERE id=$1`, plan.ID).Scan(&status, &reason))
		require.Equal(t, "reconciling", status)
		require.Equal(t, "start_"+string(class), reason)
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, plan.ID).Scan(&claims))
		require.Equal(t, 1, claims)
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batch_settlements WHERE batch_id=$1`, plan.ID).Scan(&settlements))
		require.Zero(t, settlements)
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT exposure_amount_minor FROM credit_accounts WHERE id=$1`, account).Scan(&exposure))
		require.Equal(t, principal, exposure)
		observed, observedErr := fc.GetByID(ctx, prepared.CollectionPaymentID)
		require.NoError(t, observedErr)
		require.Empty(t, observed.PaymentIntentID)
		if loss == "start-denied" {
			_, err = uc.Reconcile(ctx, plan.ID)
			require.NoError(t, err)
			require.Equal(t, 1, client.startCalls, "permanent dependency rejection must not automatically send another Start")
			// Explicit same-key retry after correcting runtime readiness is allowed;
			// a different identity is not.
			client.startError = nil
			_, err = uc.StartForCustomer(ctx, owner, plan.ID, "other-key", "sep", urls)
			require.Error(t, err)
			result, err := uc.StartForCustomer(ctx, owner, plan.ID, "start-operation", "sep", urls)
			require.NoError(t, err)
			require.NotEmpty(t, result.PaymentIntentID)
			require.Equal(t, 2, client.startCalls)
			_, err = uc.ReleaseForCustomer(ctx, owner, plan.ID)
			require.Error(t, err)
		} else {
			// A timeout alone cannot release; a separate authoritative Get and
			// successful atomic Release of a never-bound snapshot can.
			client.startError = nil
			client.failGet = true
			_, err := uc.ReleaseForCustomer(ctx, owner, plan.ID)
			require.Error(t, err)
			require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, plan.ID).Scan(&claims))
			require.Equal(t, 1, claims, "timeout does not establish absence of an FC intent")
			client.failGet = false
			released, err := uc.ReleaseForCustomer(ctx, owner, plan.ID)
			require.NoError(t, err)
			require.Equal(t, model.ReleasedRepaymentBatchStatus, released.Status)
			require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, plan.ID).Scan(&claims))
			require.Zero(t, claims)
		}
		return
	}
	var startedEvidence extcollection.Result
	if loss == "start" {
		_, err := uc.StartForCustomer(ctx, owner, plan.ID, "start-operation", "sep", urls)
		require.Error(t, err)
		startedEvidence, err = fc.GetBySource(ctx, plan.ID)
		require.NoError(t, err)
		require.NotEmpty(t, startedEvidence.PaymentIntentID)
		uc = restart()
		recovered, err := uc.Reconcile(ctx, plan.ID)
		require.NoError(t, err)
		require.Equal(t, startedEvidence.PaymentIntentID, recovered.PaymentIntentID)
		require.Equal(t, startedEvidence.PaymentAttemptID, recovered.PaymentAttemptID)
	}
	original, err := uc.StartForCustomer(ctx, owner, plan.ID, "start-operation", "sep", urls)
	require.NoError(t, err)
	if loss == "start" {
		require.Equal(t, startedEvidence.PaymentIntentID, original.PaymentIntentID)
		require.Equal(t, startedEvidence.PaymentAttemptID, original.PaymentAttemptID)
	}
	// An already started snapshot cannot be released, even with the same owner.
	_, err = uc.ReleaseForCustomer(ctx, owner, plan.ID)
	require.Error(t, err)
	require.NoError(t, fc.SetCollectionSEPVerifyEvidence(original.CollectionPaymentID, original.PaymentIntentID,
		original.PaymentAttemptID, financialcorefake.SEPVerifyEvidence{NeverDispatched: true}))
	selection := repaymentbatchuc.SepRetrySelection{SelectionID: repaymentbatchuc.CollectionRetrySelectionID(original),
		Mode: model.SepRetryNeverDispatched, DisclosureVersion: model.SepRetryNeverDispatched.DisclosureVersion(), Confirmed: true}
	_, err = uc.RetryForCustomer(ctx, model.ExternalSubjectID(uuid.New()), plan.ID, "retry", selection, urls)
	require.Error(t, err)
	replacement, err := uc.RetryForCustomer(ctx, owner, plan.ID, "retry", selection, urls)
	if loss == "admission" || loss == "replacement" {
		require.Error(t, err)
		// Simulate process restart and the same durable repository. Only a
		// worker replay of a previously dispatched command is permitted.
		fixed.Time = fixed.Time.Add(31 * time.Second)
		restarted, restartErr := repaymentbatchuc.New(f.pool, batches, client, financialcommandexecutionrp.New(), customerprofilerp.New(),
			installmentrp.New(), contractrp.New(), creditaccountrp.New(), merchantprofilerp.New(), installmentchargerp.New(),
			ids, applier, clk, func(context.Context, model.CustomerID) error { reassessments++; return nil })
		require.NoError(t, restartErr)
		require.NoError(t, restarted.ReconcileDue(ctx, 10))
		recovered, getErr := fc.GetByID(ctx, original.CollectionPaymentID)
		require.NoError(t, getErr)
		if loss == "admission" {
			require.Equal(t, original.PaymentAttemptID, recovered.PaymentAttemptID, "worker must not start an undispatched replacement")
		} else {
			require.NotEqual(t, original.PaymentAttemptID, recovered.PaymentAttemptID)
		}
		uc = restarted
		replacement, err = uc.RetryForCustomer(ctx, owner, plan.ID, "retry", selection, urls)
	}
	require.NoError(t, err)
	require.NotEmpty(t, replacement.PaymentIntentID)
	require.NotEqual(t, original.PaymentIntentID, replacement.PaymentIntentID)
	_, err = uc.RetryForCustomer(ctx, owner, plan.ID, "competing", selection, urls)
	require.Error(t, err)
	_, err = uc.ReleaseForCustomer(ctx, owner, plan.ID)
	require.Error(t, err)
	var exposure uint64
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT exposure_amount_minor FROM credit_accounts WHERE id=$1", account).Scan(&exposure))
	require.EqualValues(t, principal, exposure, "replacement alone is not accounting")
	if loss == "aggregate-stale" {
		fresh, err := uc.Reconcile(ctx, plan.ID)
		require.NoError(t, err)
		require.Greater(t, fresh.AggregateRevision, int64(1))
		var recorded int64
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT last_aggregate_revision FROM repayment_batches WHERE id=$1", plan.ID).Scan(&recorded))
		require.Equal(t, fresh.AggregateRevision, recorded)
		_, err = f.pool.Pool.Exec(ctx, "UPDATE repayment_batches SET last_aggregate_revision=1 WHERE id=$1", plan.ID)
		require.Error(t, err, "database also rejects aggregate regression")
		client.aggregateOverride = 1
		_, err = uc.Reconcile(ctx, plan.ID)
		require.Error(t, err, "stale FC observation must not be accepted after a newer aggregate revision")
		view, err := uc.GetForCustomer(ctx, owner, plan.ID)
		require.NoError(t, err)
		require.Empty(t, view.RedirectURL)
		require.Equal(t, uuid.Nil, view.SelectionID)
		var activeClaims, exposureBeforePosting int
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", plan.ID).Scan(&activeClaims))
		require.Equal(t, len(plan.Items), activeClaims)
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT exposure_amount_minor FROM credit_accounts WHERE id=$1", account).Scan(&exposureBeforePosting))
		require.Equal(t, principal, exposureBeforePosting)
		client.aggregateOverride = 0
	}
	require.NoError(t, fc.RecordCollectionSEPAccounting(original.CollectionPaymentID, original.PaymentIntentID, original.PaymentAttemptID))
	if strings.HasPrefix(loss, "receipt-race-") {
		barrierCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		ready, proceed := make(chan struct{}, 2), make(chan struct{})
		var reassessed atomic.Int32
		errs := make(chan error, 2)
		for i := 0; i < 2; i++ {
			observation := &lostCollectionCommand{Client: fc}
			if i == 1 && loss == "receipt-race-conflict" {
				observation.corruptPosting = "receipt"
			}
			worker, err := repaymentbatchuc.New(f.pool, batches,
				concurrentCollectionObservation{Client: observation, ready: ready, proceed: proceed},
				financialcommandexecutionrp.New(), customerprofilerp.New(), installmentrp.New(), contractrp.New(), creditaccountrp.New(),
				merchantprofilerp.New(), installmentchargerp.New(), ids, applier, clk,
				func(context.Context, model.CustomerID) error { reassessed.Add(1); return nil })
			require.NoError(t, err)
			go func() {
				_, err := worker.Reconcile(barrierCtx, plan.ID)
				errs <- err
			}()
		}
		for i := 0; i < 2; i++ {
			select {
			case <-ready:
			case <-barrierCtx.Done():
				t.Fatal("both independent workers must reach the status observation barrier")
			}
		}
		close(proceed)
		failures := 0
		for i := 0; i < 2; i++ {
			select {
			case err := <-errs:
				if err != nil {
					failures++
				}
			case <-barrierCtx.Done():
				t.Fatal("concurrent reconciliation did not finish")
			}
		}
		var storedStatus, reason string
		var settlements, activeClaims, paid int
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT status,COALESCE(last_reason_code,'') FROM repayment_batches WHERE id=$1", plan.ID).Scan(&storedStatus, &reason))
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_settlements WHERE batch_id=$1", plan.ID).Scan(&settlements))
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", plan.ID).Scan(&activeClaims))
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM installments WHERE id=$1 AND status='paid'", f.installment).Scan(&paid))
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT exposure_amount_minor FROM credit_accounts WHERE id=$1", account).Scan(&exposure))
		require.Equal(t, "posted", storedStatus)
		require.Equal(t, 1, settlements)
		require.Equal(t, 1, paid)
		require.Zero(t, exposure)
		require.Zero(t, activeClaims)
		require.EqualValues(t, 1, reassessed.Load())
		if loss == "receipt-race-conflict" {
			require.Equal(t, 1, failures)
			require.Equal(t, "financial_evidence_conflict", reason)
		} else {
			require.Zero(t, failures)
			require.Empty(t, reason)
		}
		return
	}
	if loss == "allocation-mismatch" {
		for _, mutation := range []string{"missing", "amount", "foreign", "reference"} {
			client.corruptPosting = mutation
			_, err = uc.Reconcile(ctx, plan.ID)
			require.ErrorContains(t, err, "FC posting mismatch")
			var stillHeld, applyCount, claimCount int
			require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT exposure_amount_minor FROM credit_accounts WHERE id=$1`, account).Scan(&stillHeld))
			require.Equal(t, principal, stillHeld)
			require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batch_settlements WHERE batch_id=$1`, plan.ID).Scan(&applyCount))
			require.Zero(t, applyCount)
			require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL`, plan.ID).Scan(&claimCount))
			require.Equal(t, len(plan.Items), claimCount)
		}
		client.corruptPosting = ""
	}
	posted, err := uc.Reconcile(ctx, plan.ID)
	require.NoError(t, err)
	require.NotNil(t, posted.ReceiptFirstAccounting)
	require.Equal(t, original.PaymentAttemptID, posted.ReceiptFirstAccounting.AppliedPaymentAttemptID)
	require.Equal(t, replacement.PaymentAttemptID, posted.PaymentAttemptID)
	_, err = uc.Reconcile(ctx, plan.ID)
	require.NoError(t, err)
	require.Equal(t, 1, reassessments)
	var receiptID, status, storedEvidence string
	require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT b.status,s.primary_receipt_id,s.posting_evidence::text FROM repayment_batches b
JOIN repayment_batch_settlements s ON s.batch_id=b.id WHERE b.id=$1`, plan.ID).Scan(&status, &receiptID, &storedEvidence))
	require.Equal(t, "posted", status)
	require.Equal(t, posted.ReceiptFirstAccounting.ReceiptID, receiptID)
	require.Contains(t, storedEvidence, original.PaymentAttemptID)
	require.NotContains(t, storedEvidence, replacement.PaymentAttemptID)
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT exposure_amount_minor FROM credit_accounts WHERE id=$1", account).Scan(&exposure))
	require.Zero(t, exposure)
	var claims int
	require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", plan.ID).Scan(&claims))
	require.Zero(t, claims)
	if loss == "post-replacement-reversal" {
		// The actual original receipt won after replacement. A reversal may
		// reference that applied predecessor, not the currently selected handle.
		reversed := posted
		reversed.AggregateRevision++
		reversed.Status = extcollection.BankReversed
		reversed.ProviderOutcome = extcollection.ProviderReversed
		reversed.PostingOutcome = extcollection.ReversalPending
		reversalID := uuid.NewString()
		reversed.BankReversals = []extcollection.BankReversalEvidence{{
			ReversalID: reversalID, PaymentAttemptID: original.PaymentAttemptID,
			ProviderEvidenceReference: "isolated-predecessor-reversal", AmountMinor: uint64(principal),
			Currency: plan.Currency, ObservedAt: fixed.Time, PostingOutcome: extcollection.ReversalPending,
		}}
		client.lateAction = &reversed
		for i := 0; i < 2; i++ {
			_, err = uc.Reconcile(ctx, plan.ID)
			require.NoError(t, err)
		}
		var history, applied int
		var detail, originalEvidence, reason string
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batch_reversal_observations WHERE batch_id=$1`, plan.ID).Scan(&history))
		require.Equal(t, 2, history)
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT evidence::text FROM repayment_batch_reversal_observations WHERE batch_id=$1 AND reversal_id=$2`, plan.ID, reversalID).Scan(&detail))
		require.Contains(t, detail, original.PaymentAttemptID)
		require.NotContains(t, detail, replacement.PaymentAttemptID)
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT status,last_reason_code FROM repayment_batches WHERE id=$1`, plan.ID).Scan(&status, &reason))
		require.Equal(t, "posted", status)
		require.Equal(t, "collection_reversal_pending_review", reason)
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT posting_evidence::text FROM repayment_batch_settlements WHERE batch_id=$1`, plan.ID).Scan(&originalEvidence))
		require.Equal(t, storedEvidence, originalEvidence)
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batch_settlements WHERE batch_id=$1`, plan.ID).Scan(&applied))
		require.Equal(t, 1, applied)
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT exposure_amount_minor FROM credit_accounts WHERE id=$1`, account).Scan(&exposure))
		require.Zero(t, exposure)
		require.Equal(t, 1, reassessments)
	}
	if loss == "receipt-conflict" {
		client.corruptPosting = "history"
		_, err = uc.Reconcile(ctx, plan.ID)
		require.NoError(t, err, "historical attempt state is not the economic receipt identity")
		require.Equal(t, 1, reassessments)
		client.corruptPosting = "receipt"
		_, err = uc.Reconcile(ctx, plan.ID)
		require.Error(t, err, "contradictory definitive FC receipt must not be treated as an exact replay")
		var conflict, originalReceipt string
		var applied int
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT status, COALESCE(last_reason_code,'') FROM repayment_batches WHERE id=$1`, plan.ID).Scan(&status, &conflict))
		require.Equal(t, "posted", status, "known economic effect is retained, not reversed")
		require.Equal(t, "financial_evidence_conflict", conflict)
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT primary_receipt_id FROM repayment_batch_settlements WHERE batch_id=$1`, plan.ID).Scan(&originalReceipt))
		require.Equal(t, receiptID, originalReceipt)
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM repayment_batch_settlements WHERE batch_id=$1`, plan.ID).Scan(&applied))
		require.Equal(t, 1, applied)
		require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT exposure_amount_minor FROM credit_accounts WHERE id=$1`, account).Scan(&exposure))
		require.Zero(t, exposure)
		require.Equal(t, 1, reassessments)
	}
	if loss == "batch" {
		var paid int
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM installments WHERE contract_id=$1 AND status='paid'", f.contract).Scan(&paid))
		require.Equal(t, 2, paid)
	}
	if loss == "penalty-waiver" {
		var paid uint64
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT paid_amount_minor FROM installments WHERE id=$1", f.installment).Scan(&paid))
		require.EqualValues(t, 115, paid)
		var outstanding int
		require.NoError(t, f.pool.Pool.QueryRow(ctx, "SELECT count(*) FROM installment_charges WHERE installment_id=$1 AND charge_status IN ('offered','applied')", f.installment).Scan(&outstanding))
		require.Zero(t, outstanding)
	}
}

// Concurrent roots contend for the same actual installment. Only the winner
// persists claims and reaches FC; a committed release allows the losing root
// to prepare later without changing the debt or creating a payment intent.
func verifyOverlappingCollectionPlans(t *testing.T, f *fixture, uc *repaymentbatchuc.UseCase, fc *financialcorefake.Client, plan collectionpayment.Plan, owner model.ExternalSubjectID, single bool) {
	t.Helper()
	other := plan
	other.ID = uuid.New()
	if single {
		other.Items = other.Items[:1]
		other.TotalMinor = 100
	}
	type outcome struct {
		plan  collectionpayment.Plan
		key   string
		value extcollection.Result
		err   error
	}
	start := make(chan struct{})
	done := make(chan outcome, 2)
	for _, candidate := range []outcome{{plan: plan, key: "first-root"}, {plan: other, key: "second-root"}} {
		go func(candidate outcome) {
			<-start
			candidate.value, candidate.err = uc.PrepareDurably(f.ctx, candidate.plan, candidate.key)
			done <- candidate
		}(candidate)
	}
	close(start)
	a, b := <-done, <-done
	if a.err != nil {
		a, b = b, a
	}
	require.NoError(t, a.err)
	require.Error(t, b.err)
	require.NotEmpty(t, a.value.CollectionPaymentID)
	_, err := fc.GetBySource(f.ctx, b.plan.ID)
	require.Error(t, err, "losing root must not reach FC")
	var durableRoots, activeClaims int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT count(*) FROM repayment_batches WHERE id IN($1,$2)`, plan.ID, other.ID).Scan(&durableRoots))
	require.Equal(t, 1, durableRoots)
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT count(*) FROM repayment_batch_installment_claims WHERE released_at IS NULL AND batch_id IN($1,$2)`, plan.ID, other.ID).Scan(&activeClaims))
	require.Equal(t, len(a.plan.Items), activeClaims)
	released, err := uc.ReleaseForCustomer(f.ctx, owner, a.plan.ID)
	require.NoError(t, err)
	require.Equal(t, model.ReleasedRepaymentBatchStatus, released.Status)
	replayed, err := uc.ReleaseForCustomer(f.ctx, owner, a.plan.ID)
	require.NoError(t, err)
	require.Equal(t, released.Status, replayed.Status)
	prepared, err := uc.PrepareDurably(f.ctx, b.plan, b.key)
	require.NoError(t, err)
	require.NotEmpty(t, prepared.CollectionPaymentID)
	require.NotEqual(t, a.value.CollectionPaymentID, prepared.CollectionPaymentID)
	require.Empty(t, prepared.PaymentIntentID)
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT count(*) FROM repayment_batch_installment_claims WHERE released_at IS NULL AND batch_id IN($1,$2)`, plan.ID, other.ID).Scan(&activeClaims))
	require.Equal(t, len(b.plan.Items), activeClaims)
	_, err = uc.ReleaseForCustomer(f.ctx, owner, b.plan.ID)
	require.NoError(t, err)

	// Reverse the committed order: the cancellation state wins before a new
	// repayment claim. The fixture only seeds the already committed state.
	f.exec(t, `UPDATE contracts SET status='canceling',cancellation_idempotency_key='cancel-before-claim',
cancellation_reason='customer_requested',cancellation_request_fingerprint=$2,cancellation_requested_at=now(),
cancellation_financial_core_idempotency_key='cancel-before-claim',cancellation_tenant_id=$3,cancellation_context_id=$4 WHERE id=$1`, f.contract, "sha256:"+strings.Repeat("b", 64), uuid.New(), uuid.New())
	candidate := plan
	candidate.ID = uuid.New()
	_, err = uc.PrepareDurably(f.ctx, candidate, "cancel-before-claim")
	require.Error(t, err)
	_, err = fc.GetBySource(f.ctx, candidate.ID)
	require.Error(t, err, "a committed cancellation must prevent new FC preparation")
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT count(*) FROM repayment_batches WHERE id=$1`, candidate.ID).Scan(&durableRoots))
	require.Zero(t, durableRoots)
}

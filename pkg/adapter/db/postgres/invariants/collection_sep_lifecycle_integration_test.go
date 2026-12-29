//go:build development && integration

package invariants

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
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
	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	extcheckout "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/repaymentbatchuc"
)

// Exercises the actual BNPL usecase, journal, repository and posted applier
// against isolated PostgreSQL and the FC in-process simulator. No live funds.
func TestCollectionSepLifecycleHistoricalReceiptAppliesOnce(t *testing.T) {
	for _, loss := range []string{"none", "admission", "replacement", "penalty-waiver", "batch", "monthly"} {
		t.Run(loss, func(t *testing.T) { exerciseCollectionSepLifecycle(t, loss) })
	}
}

type lostCollectionCommand struct {
	extcollection.Client
	loseAdmission   bool
	loseReplacement bool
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

func exerciseCollectionSepLifecycle(t *testing.T, loss string) {
	count, principal := 1, 100
	if loss == "batch" {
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
	fc, err := financialcorefake.New(financialcorefake.Config{}, clk)
	require.NoError(t, err)
	entitlement, err := fc.RecordMerchantEntitlement(ctx, extcheckout.RecordMerchantEntitlementInput{
		SourceType: "bnpl_contract", SourceID: f.contract.String(), ExternalMerchantID: merchant.String(),
		ExternalCustomerID: externalCustomer.String(), Currency: "IRR", ReceivableAmountMinor: int64(principal), MerchantPayableAmountMinor: int64(principal),
	})
	require.NoError(t, err)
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
	if loss == "batch" {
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
	client := &lostCollectionCommand{Client: fc, loseAdmission: loss == "admission", loseReplacement: loss == "replacement"}
	uc, err := repaymentbatchuc.New(f.pool, batches, client, financialcommandexecutionrp.New(), customerprofilerp.New(),
		installmentrp.New(), contractrp.New(), creditaccountrp.New(), merchantprofilerp.New(), installmentchargerp.New(),
		ids, applier, clk, func(context.Context, model.CustomerID) error { reassessments++; return nil })
	require.NoError(t, err)
	prepared, err := uc.PrepareDurably(ctx, plan, "prepare-operation")
	require.NoError(t, err)
	replay, err := uc.PrepareDurably(ctx, plan, "prepare-operation")
	require.NoError(t, err)
	require.Equal(t, prepared.CollectionPaymentID, replay.CollectionPaymentID)
	urls := extcollection.ReturnURLs{Success: "https://local.test/success", Failure: "https://local.test/failure", Cancel: "https://local.test/cancel"}
	owner := model.ExternalSubjectID(subject)
	original, err := uc.StartForCustomer(ctx, owner, plan.ID, "start-operation", "sep", urls)
	require.NoError(t, err)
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
	require.NoError(t, fc.RecordCollectionSEPAccounting(original.CollectionPaymentID, original.PaymentIntentID, original.PaymentAttemptID))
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

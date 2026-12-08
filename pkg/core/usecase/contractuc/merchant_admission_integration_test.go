//go:build development && integration

package contractuc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantfinancingeligibilityrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantoutletrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpurchasechanneleligibilityrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/outboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	checkoutv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
	checkoutv2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v2"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type activeAdmissionReference struct{}

func (activeAdmissionReference) GetMerchant(_ context.Context, mid model.ExternalMerchantID) (extmerchant.MerchantRef, error) {
	return extmerchant.MerchantRef{MerchantID: mid, CommercialStatus: extmerchant.OperationalStatusActive, AggregateVersion: 1}, nil
}

func (activeAdmissionReference) GetOutlet(_ context.Context, mid model.ExternalMerchantID, oid model.ExternalOutletID) (extmerchant.OutletRef, error) {
	return extmerchant.OutletRef{
		MerchantID: mid, OutletID: oid, AggregateVersion: 1, Status: extmerchant.OperationalStatusActive,
		Versions:  extmerchant.ReferenceVersions{MerchantAggregateVersion: 1, OutletAggregateVersion: 1},
		Presences: []model.OutletPresence{model.OutletPresenceVirtual},
	}, nil
}

func (activeAdmissionReference) ListMerchantOutlets(context.Context, model.ExternalMerchantID, uint32, string) (extmerchant.ListOutletsResult, error) {
	return extmerchant.ListOutletsResult{}, errors.New("unexpected list")
}

type unusedFinalAdmissionTerms struct{}

func (unusedFinalAdmissionTerms) RequireMerchantAgreementTerms(context.Context, repo.Tx, model.Agreement, model.PurchaseChannel, model.Currency, model.FinancingPlanVersion) error {
	return errors.New("suspended merchant must not reach the terms gate")
}

func TestPostgreSQLPrepareCheckoutContractUsesFinalMerchantFence(t *testing.T) {
	for _, tc := range []struct {
		name string
		ref  policy.Ref
	}{
		{name: "initial_payment", ref: checkoutv1.New().Ref()},
		{name: "merchant_funding", ref: checkoutv2.New().Ref()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newActivationFixture(t, true)
			now := time.Now().UTC()
			var merchantID, externalMerchant, subjectID, agreementID, templateID uuid.UUID
			var templateVersion int
			err := f.pool.QueryRow(f.ctx, `SELECT m.id,m.external_merchant_id,p.external_subject_id,c.agreement_id,c.agreement_template_id,c.agreement_template_version
                FROM contracts c JOIN merchant_profiles m ON m.id=c.merchant_profile_id
                JOIN customer_profiles p ON p.id=c.customer_id WHERE c.id=$1`, f.contract).
				Scan(
					&merchantID,
					&externalMerchant,
					&subjectID,
					&agreementID,
					&templateID,
					&templateVersion,
				)
			require.NoError(t, err)
			outletID, externalOutlet, decisionID, installmentID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
			checkoutKey := uuid.NewString()
			f.exec(
				t,
				`INSERT INTO merchant_outlets(id,merchant_profile_id,external_merchant_id,external_outlet_id,status,presences,jurisdiction)
	             VALUES($1,$2,$3,$4,'active','["VIRTUAL"]','IR')`,
				outletID,
				merchantID,
				externalMerchant,
				externalOutlet,
			)
			f.exec(
				t,
				`INSERT INTO decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,
                actor_type,decided_at,expires_at,idempotency_key,idempotency_fingerprint)
	            VALUES($1,'contract_approval','checkout_key',$2,'approved',ARRAY['CHECKOUT_APPROVED'],$3,$4,'IR','system',$5,$6,$7,$8)`,
				decisionID,
				model.CheckoutKeyTargetID(checkoutKey),
				tc.ref.ID,
				tc.ref.Version,
				now,
				now.Add(time.Hour),
				checkoutKey,
				"sha256:"+strings.Repeat("1", 64),
			)
			f.exec(
				t,
				`INSERT INTO checkout_decision_allocations(decision_id,checkout_key,customer_id,merchant_profile_id,merchant_outlet_id,
                purchase_channel,purchase_source_id,requested_amount_minor,approved_financed_amount_minor,upfront_amount_minor,
                available_credit_minor,currency,installment_count,credit_kind,financing_plan_id,financing_plan_version_id,
                financing_plan_code,initial_payment_required,agreement_id,agreement_template_id,agreement_template_version,
                business_rule_id,business_rule_version,expires_at)
                VALUES($1,$2,$3,$4,$5,'online',$6,100,100,0,1000,'IRR',3,'pay_in_installments',
	                'b2222222-2222-4222-8222-222222222201','b2222222-2222-4222-8222-222222222202','pay_in_3',false,
	                $7,$8,$9,'checkout_full_financing_only','v1',$10)`,
				decisionID,
				checkoutKey,
				f.customer,
				merchantID,
				outletID,
				externalOutlet,
				agreementID,
				templateID,
				templateVersion,
				now.Add(time.Hour),
			)
			f.exec(
				t,
				`INSERT INTO installments(id,decision_id,customer_id,merchant_profile_id,installment_order,currency,principal_amount_minor,
          total_amount_minor,due_at,grace_period_days,collections_policy_id,collections_policy_version,collections_default_after_days,status)
	    VALUES($1,$2,$3,$4,1,'IRR',100,100,$5,2,'collections_default','v3',90,'offered')`,
				installmentID,
				decisionID,
				f.customer,
				merchantID,
				now.Add(time.Hour),
			)
			clk := adapterclock.NewFixed(now, time.UTC)
			profiles := merchantprofilerp.New()
			guard, err := merchantadmission.New(
				profiles,
				merchantoutletrp.New(),
				financingplanrp.New(),
				merchantfinancingeligibilityrp.New(),
				merchantpurchasechanneleligibilityrp.New(),
				agreementrp.New(),
				merchantreferenceversionrp.New(),
				activeAdmissionReference{},
				clk,
				unusedFinalAdmissionTerms{},
			)
			require.NoError(t, err)
			uc := &UseCase{
				pool: f.pool, customerProfile: customerprofilerp.New(), merchantProfile: profiles,
				decision: decisionrp.New(), checkoutDecisionAllocation: checkoutdecisionallocationrp.New(),
				contract: contractrp.New(), creditAccount: creditaccountrp.New(), installment: installmentrp.New(),
				installmentCharge: installmentchargerp.New(), paymentAttempt: paymentattemptrp.New(), outbox: outboxrp.New(),
				checkoutPolicies: mustTestCheckoutRegistry(t), clock: clk, observer: newTestObserver(t),
				jurisdictions: mustTestOriginationJurisdictions(t), newCreditUsageGuard: AllowAllNewCreditUsage{},
			}
			require.NoError(t, uc.WithMerchantAdmission(guard))
			wireManagedPolicies(t, uc, clk)

			writer, err := f.pool.Begin(f.ctx)
			require.NoError(t, err)
			defer func() {
				if err := writer.Rollback(context.WithoutCancel(f.ctx)); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
					t.Errorf("rollback admission writer: %v", err)
				}
			}()
			_, err = writer.Exec(f.ctx, "UPDATE merchant_profiles SET status='suspended' WHERE id=$1", merchantID)
			require.NoError(t, err)
			var pid int
			require.NoError(t, writer.QueryRow(f.ctx, "SELECT pg_backend_pid()").Scan(&pid))
			done := make(chan error, 1)
			go func() {
				_, err := uc.PrepareCheckoutContract(f.ctx, CreateContractInput{
					DecisionID: model.DecisionID(decisionID), ExternalSubjectID: model.ExternalSubjectID(subjectID),
				})
				done <- err
			}()
			require.Eventually(
				t,
				func() bool {
					var waiting bool
					err := f.pool.QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
		             WHERE $1 = ANY(pg_blocking_pids(pid)) AND query LIKE '%merchant_profiles%FOR UPDATE%')`, pid).Scan(&waiting)
					return err == nil && waiting
				},
				time.Second,
				10*time.Millisecond,
				"the actual PrepareCheckoutContract must acquire the merchant fence",
			)
			require.NoError(t, writer.Commit(f.ctx))
			require.ErrorIs(t, <-done, merchantadmission.ErrDenied)
			var contracts int
			require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT count(*) FROM contracts WHERE decision_id=$1", decisionID).Scan(&contracts))
			require.Zero(t, contracts)
		})
	}
}

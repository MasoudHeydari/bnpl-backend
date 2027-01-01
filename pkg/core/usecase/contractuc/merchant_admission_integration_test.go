//go:build development && integration

package contractuc

import (
	"context"
	"crypto/rand"
	"errors"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantfinancingeligibilityrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantoutletrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpurchasechanneleligibilityrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/outboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	checkoutv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v1"
	checkoutv2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/v2"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
	"github.com/parstis/bnpl-backend/test/support/contractfixture"
)

type activeAdmissionReference struct{}

func (activeAdmissionReference) GetMerchant(_ context.Context, mid model.ExternalMerchantID) (extmerchant.MerchantRef, error) {
	return extmerchant.MerchantRef{MerchantID: mid, ContractingSubjectID: agreementfixture.ContractingSubjectID, CommercialStatus: extmerchant.OperationalStatusActive, AggregateVersion: 1}, nil
}

func (activeAdmissionReference) GetOutlet(_ context.Context, mid model.ExternalMerchantID, oid model.ExternalOutletID) (extmerchant.OutletRef, error) {
	return extmerchant.OutletRef{
		MerchantID: mid, OutletID: oid, AggregateVersion: 1, Status: extmerchant.OperationalStatusActive,
		Versions:  extmerchant.ReferenceVersions{MerchantAggregateVersion: 1, OutletAggregateVersion: 1},
		Presences: []model.OutletPresence{model.OutletPresenceVirtual, model.OutletPresencePhysical},
	}, nil
}

func (activeAdmissionReference) ListMerchantOutlets(context.Context, model.ExternalMerchantID, uint32, string) (extmerchant.ListOutletsResult, error) {
	return extmerchant.ListOutletsResult{}, errors.New("unexpected list")
}

type unusedFinalAdmissionTerms struct{}

func (unusedFinalAdmissionTerms) RequireMerchantAgreementTerms(context.Context, repo.Tx, model.Agreement, model.PurchaseChannel, model.Currency, model.FinancingPlanVersion) error {
	return errors.New("denied merchant must not reach the terms gate")
}

func TestPostgreSQLPrepareCheckoutContractUsesFinalMerchantFence(t *testing.T) {
	channels := []model.PurchaseChannel{
		model.OnlinePurchaseChannel,
		model.POSPurchaseChannel,
		model.PaymentLinkPurchaseChannel,
	}
	for _, tc := range []struct {
		name string
		ref  policy.Ref
	}{
		{name: "initial_payment", ref: checkoutv1.New().Ref()},
		{name: "merchant_funding", ref: checkoutv2.New().Ref()},
	} {
		for _, channel := range channels {
			t.Run(tc.name+"/"+string(channel), func(t *testing.T) {
				assertPrepareCheckoutContractMerchantFence(t, tc.ref, channel, false)
			})
		}
	}
}

func TestPostgreSQLPrepareCheckoutContractRejectsHistoricalAgreementAttribution(t *testing.T) {
	for _, channel := range []model.PurchaseChannel{
		model.OnlinePurchaseChannel,
		model.POSPurchaseChannel,
		model.PaymentLinkPurchaseChannel,
	} {
		t.Run(string(channel), func(t *testing.T) {
			assertPrepareCheckoutContractMerchantFence(t, checkoutv1.New().Ref(), channel, true)
		})
	}
}

func assertPrepareCheckoutContractMerchantFence(
	t *testing.T,
	ref policy.Ref,
	channel model.PurchaseChannel,
	historicalAgreement bool,
) {
	t.Helper()

	seedAgreementSQL := agreementfixture.InsertMerchantAgreementSQL
	if historicalAgreement {
		seedAgreementSQL = agreementfixture.InsertHistoricalMerchantAgreementSQL
	}

	f := newActivationFixtureWithAgreement(t, true, nil, seedAgreementSQL)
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
	             VALUES($1,$2,$3,$4,'active','["VIRTUAL","PHYSICAL"]','IR')`,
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
		ref.ID,
		ref.Version,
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
                VALUES($1,$2,$3,$4,$5,$11,$6,100,100,0,1000,'IRR',3,'pay_in_installments',
	                '9541afe7-57ba-4ef0-96f7-3839f05c8441','07cbd6bd-3c49-4b1f-bb3e-d421860e900e','pay_in_3',false,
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
		channel,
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
	var linkSessionID model.CheckoutSessionID
	var linkAttemptID model.ConfirmationAttemptID
	customerSubjects := mock.NewCustomerSubjectResolver(t)
	if channel == model.PaymentLinkPurchaseChannel {
		_, sessionID := seedPaymentLinkAdmissionSource(
			t,
			f,
			merchantID,
			externalMerchant,
			outletID,
			externalOutlet,
			decisionID,
			now,
		)
		linkSessionID = sessionID
		var externalCustomerID model.ExternalCustomerID
		var nationalCode string
		require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT p.external_customer_id,o.national_code
			FROM customer_profiles p JOIN credit_owners o ON o.id=p.credit_owner_id
			WHERE p.id=$1`, f.customer).Scan(&externalCustomerID, &nationalCode))
		customerSubjects.EXPECT().ResolveBySubject(testifymock.Anything, extcustomer.ResolveBySubjectInput{
			SubjectID: model.ExternalSubjectID(subjectID),
		}).Return(extcustomer.ResolveBySubjectOutput{
			ExternalCustomerID: externalCustomerID,
			Status:             extcustomer.ActiveStatus,
			NationalCode:       &nationalCode,
		}, nil).Once()
		require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT confirmation_attempt_id FROM checkout_sessions WHERE id=$1", linkSessionID).Scan(&linkAttemptID))
	}

	linkGuard, err := merchantadmission.NewPaymentLinkGuard(
		merchantpaymentlinkrp.New(),
		merchantoutletrp.New(),
		merchantreferenceversionrp.New(),
		activeAdmissionReference{},
		clk,
	)
	require.NoError(t, err)

	contractsRepo := contractrp.New()
	accounts := creditaccountrp.New()
	cancellationClient := mock.NewContractCancellationClient(t)
	sagas, executor, definition := mustTestCancellationSagaDeps(
		t,
		f.pool,
		contractsRepo,
		accounts,
		cancellationClient,
		clk,
	)
	uc, err := New(
		f.pool,
		customerprofilerp.New(),
		customerSubjects,
		profiles,
		accounts,
		decisionrp.New(),
		contractsRepo,
		checkoutdecisionallocationrp.New(),
		mustTestCheckoutRegistry(t),
		installmentrp.New(),
		installmentchargerp.New(),
		paymentattemptrp.New(),
		mock.NewCheckoutPaymentClient(t),
		cancellationClient,
		outboxrp.New(),
		checkoutsessionrp.New(),
		clk,
		"audit-events",
		"notification.commands.v1",
		mock.NewIdentifierGenerator(t),
		"https://bnpl.example/payments/return",
		"",
		5*time.Minute,
		100,
		testCancellationSagaSettings(),
		sagas,
		executor,
		definition,
		mustTestOriginationJurisdictions(t),
		lognoop.New(),
		metricsnoop.New(),
		false,
		contractfixture.PersonalCreditUsage{},
		newTestObserver(t),
		testManagedPolicies(t, clk),
		guard,
		linkGuard,
		contractfixture.Settlement{},
		contractfixture.NoHostedCheckout{},
		financialcommandexecutionrp.New(),
	)
	require.NoError(t, err)

	input := CreateContractInput{
		DecisionID:            model.DecisionID(decisionID),
		ExternalSubjectID:     model.ExternalSubjectID(subjectID),
		CheckoutSessionID:     linkSessionID,
		ConfirmationAttemptID: linkAttemptID,
	}
	if historicalAgreement {
		f.exec(t, `INSERT INTO merchant_financing_eligibilities(
		    merchant_profile_id,financing_plan_id,financing_plan_version_id,status,decided_at)
		  VALUES($1,'9541afe7-57ba-4ef0-96f7-3839f05c8441','07cbd6bd-3c49-4b1f-bb3e-d421860e900e','approved',now())`, merchantID)

		f.exec(t, `INSERT INTO merchant_purchase_channel_eligibilities(
		    merchant_profile_id,channel,status,decided_at)
		  VALUES($1,$2,'approved',now())`, merchantID, channel)

		_, err := uc.PrepareCheckoutContract(f.ctx, input)
		require.ErrorIs(t, err, merchantadmission.ErrDenied)
		require.ErrorContains(t, err, "governing agreement attribution could not be verified")

		var created, existing int
		require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT count(*) FROM contracts WHERE decision_id=$1", decisionID).Scan(&created))
		require.Zero(t, created)
		require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT count(*) FROM contracts WHERE id=$1 AND status='active'", f.contract).Scan(&existing))
		require.Equal(t, 1, existing)
		return
	}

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
		_, err := uc.PrepareCheckoutContract(f.ctx, input)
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
}

func seedPaymentLinkAdmissionSource(
	t *testing.T,
	f *activationFixture,
	merchantID uuid.UUID,
	externalMerchant uuid.UUID,
	outletID uuid.UUID,
	externalOutlet uuid.UUID,
	decisionID uuid.UUID,
	now time.Time,
) (extmerchant.AdmissionEvidence, model.CheckoutSessionID) {
	t.Helper()

	linkID := uuid.New()
	token, err := merchantpaymentlink.GeneratePublicToken(rand.Reader)
	require.NoError(t, err)
	f.exec(t, `INSERT INTO merchant_payment_links(
			id,root_link_id,merchant_profile_id,merchant_outlet_id,external_merchant_id,
			external_outlet_id,public_token,version,status,valid_from)
		VALUES($1,$1,$2,$3,$4,$5,$6,1,'active',$7)`, linkID, merchantID, outletID, externalMerchant, externalOutlet, token, now)
	sessionID := model.CheckoutSessionID(uuid.New())
	f.exec(t, `INSERT INTO checkout_sessions(
			id,merchant_profile_id,merchant_outlet_id,customer_id,purchase_channel,merchant_payment_link_id,
			idempotency_key,merchant_order_id,public_token,origin,return_destination,return_url,
			requested_amount_minor,currency,status,expires_at,decision_id,confirmation_attempt_id,selected_credit_kind)
		VALUES($1,$2,$3,$4,'payment_link',$5,$6,$6,$7,'internal','hosted-checkout','https://example.com/checkout/test',
		       100,'IRR','confirming',$8,$9,$10,'pay_in_installments')`,
		sessionID, merchantID, outletID, f.customer, linkID, uuid.NewString(),
		"cs_"+strings.ReplaceAll(uuid.NewString()+uuid.NewString(), "-", ""), now.Add(time.Hour), decisionID, uuid.New(),
	)

	return extmerchant.AdmissionEvidence{
		MerchantID:           model.ExternalMerchantID(externalMerchant),
		OutletID:             model.ExternalOutletID(externalOutlet),
		ContractingSubjectID: agreementfixture.ContractingSubjectID,
		Versions:             extmerchant.ReferenceVersions{MerchantAggregateVersion: 1, OutletAggregateVersion: 1},
	}, sessionID
}

// The checkout admission transaction uses the same root that lifecycle
// mutations lock. The test verifies PostgreSQL actually orders those writes.
func TestPostgreSQLPaymentLinkSourceWaitsForCommittedRevocation(t *testing.T) {
	f := newActivationFixture(t, true)
	now := time.Now().UTC()
	var merchantID, externalMerchant, decisionID uuid.UUID
	err := f.pool.QueryRow(f.ctx, `SELECT m.id,m.external_merchant_id,c.decision_id
		FROM contracts c JOIN merchant_profiles m ON m.id=c.merchant_profile_id WHERE c.id=$1`, f.contract).
		Scan(&merchantID, &externalMerchant, &decisionID)
	require.NoError(t, err)

	outletID, externalOutlet := uuid.New(), uuid.New()
	f.exec(t, `INSERT INTO merchant_outlets(id,merchant_profile_id,external_merchant_id,external_outlet_id,status,presences,jurisdiction)
		VALUES($1,$2,$3,$4,'active','["VIRTUAL"]','IR')`, outletID, merchantID, externalMerchant, externalOutlet)

	ref, sessionID := seedPaymentLinkAdmissionSource(
		t,
		f,
		merchantID,
		externalMerchant,
		outletID,
		externalOutlet,
		decisionID,
		now,
	)
	var linkID model.MerchantPaymentLinkID
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT merchant_payment_link_id FROM checkout_sessions WHERE id=$1", sessionID).Scan(&linkID))

	links := merchantpaymentlinkrp.New()
	outlets := merchantoutletrp.New()
	profiles := merchantprofilerp.New()
	guard, err := merchantadmission.NewPaymentLinkGuard(
		links,
		outlets,
		merchantreferenceversionrp.New(),
		activeAdmissionReference{},
		adapterclock.NewFixed(now, time.UTC),
	)
	require.NoError(t, err)

	check := func() error {
		return f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				profilesQ := profiles.Tx(tx)
				profile, err := profilesQ.LockByID(ctx, model.MerchantProfileID(merchantID))
				if err != nil {
					return err
				}

				outletsQ := outlets.Tx(tx)
				outlet, err := outletsQ.LockByID(ctx, model.MerchantOutletID(outletID))
				if err != nil {
					return err
				}

				return guard.RequireCurrent(ctx, tx, linkID, profile, outlet, ref)
			})
		})
	}
	require.NoError(t, check())

	writer, err := f.pool.Begin(f.ctx)
	require.NoError(t, err)
	defer func() {
		if err := writer.Rollback(context.WithoutCancel(f.ctx)); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Errorf("rollback source lifecycle writer: %v", err)
		}
	}()

	_, err = writer.Exec(f.ctx, "UPDATE merchant_payment_links SET status='revoked',valid_until=$2 WHERE id=$1", linkID, now)
	require.NoError(t, err)
	var pid int
	require.NoError(t, writer.QueryRow(f.ctx, "SELECT pg_backend_pid()").Scan(&pid))

	done := make(chan error, 1)
	go func() { done <- check() }()
	require.Eventually(t, func() bool {
		var blocked bool

		err := f.pool.QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
			WHERE $1=ANY(pg_blocking_pids(pid)) AND query LIKE '%merchant_payment_links%FOR UPDATE%')`, pid).Scan(&blocked)
		return err == nil && blocked
	}, 3*time.Second, 10*time.Millisecond)
	require.NoError(t, writer.Commit(f.ctx))
	require.ErrorIs(t, <-done, merchantadmission.ErrDenied)

	require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		row, err := guard.Source(ctx, conn, linkID)
		if err != nil {
			return err
		}

		require.Equal(t, model.RevokedMerchantPaymentLinkStatus, row.Status)

		return nil
	}))
}

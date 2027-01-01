//go:build e2e && development

package e2e_test

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/messaging/consumers/collectionaccounted"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutprojection"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/checkoutsessionrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/creditallocationrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/calendar/jalali"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/customerfinancingfee"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/creditallocationuc"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
)

const dualCreditPurchaseMinor uint64 = 10_000_000

type dualCreditPlan struct {
	code          string
	kind          model.CreditKind
	plan, version uuid.UUID
}

var dualCreditUpfront = dualCreditPlan{"pay_in_4_upfront", model.PayInInstallmentsCreditKind, financingplanfixture.PayIn4UpfrontPlanID, financingplanfixture.PayIn4UpfrontVersionID}
var dualCreditDeferred = dualCreditPlan{"pay_in_3", model.PayInInstallmentsCreditKind, financingplanfixture.PayIn3PlanID, financingplanfixture.PayIn3VersionID}
var dualCreditMonthly = dualCreditPlan{"pay_next_month", model.PayNextMonthCreditKind, financingplanfixture.PayNextMonthPlanID, financingplanfixture.PayNextMonthVersionID}

func TestE2E_DualCreditCheckoutForOneNewMerchantThroughHTTP(t *testing.T) {
	db := newMerchantFreeDevelopmentDatabase(t)
	ctx := fakeProviderCheckoutContext(t)
	merchantID, err := model.ParseExternalMerchantID("11111111-1111-4111-8111-111111111111")
	require.NoError(t, err)
	outlet, err := model.ParseExternalOutletID("33333333-3333-4333-8333-333333333333")
	require.NoError(t, err)
	var existing int
	err = db.QueryRow(ctx, "SELECT count(*) FROM bnpl.merchant_profiles WHERE external_merchant_id = $1", merchantID).Scan(&existing)
	require.NoError(t, err)
	require.Zero(t, existing)

	broker := startEarlyPaymentBroker(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	var secret [32]byte
	_, err = rand.Read(secret[:])
	require.NoError(t, err)
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	app := newFakeProviderApp(t, true, func(cfg *config.Config) {
		configureDevelopmentControlBroker(cfg, listener.Addr().String(), token, broker)
		cfg.External.FinancialCore.CheckoutPaymentProviderCode = "sandbox_payment"
	})
	engine := newFakeProviderEngine(t, app)
	onboarded, operators, checker := onboardMerchantViaHTTP(
		t,
		app,
		engine,
		merchantID,
		outlet,
		[]uuid.UUID{dualCreditUpfront.plan, dualCreditDeferred.plan, dualCreditMonthly.plan},
	)
	c := onboardingHTTP{t: t, router: engine}
	merchantHeaders := onboardingWorkspaceHeaders(onboarded.manager, onboarded.merchant, onboarded.scope)
	c.eligibilities(onboarded.profile, merchantHeaders, checker)
	merchant := fakePartnerMerchantFixture{ctx: ctx, db: db, app: app, engine: engine, onboarded: onboarded}
	merchant.customer = c.prepareDualCreditCustomer(merchant, operators)
	approveFakePartnerCommercialTerms(t, merchant)
	approval := dualCreditTermsApproval(t, merchant)
	require.Equal(t, 1, dualCreditEligibilityCount(t, merchant), "approval cannot grant product eligibility")

	terminal := provisionFakePartnerTerminal(t, engine, onboarded)
	headers := map[string]string{header.TerminalID: terminal.TerminalID.String(), header.APIKey: terminal.APIKey}
	business := httptest.NewServer(engine)
	t.Cleanup(business.Close)
	control := startDevelopmentControlHTTP(t, merchant, listener)
	callDevelopmentControlBusiness(t, business, fakePartnerRequest{
		method: http.MethodPut, path: "/api/v1/partner/return-destinations/synthetic-return", headers: headers,
		body: `{"return_url":"http://127.0.0.1:3100/complete"}`, status: http.StatusOK,
	})
	matrix := dualCreditHTTP{c: c, merchant: merchant, business: business, control: control, headers: headers}
	before := matrix.accounts()
	require.Len(t, before, 2)
	require.NotEqual(t, before[dualCreditUpfront.kind].id, before[dualCreditMonthly.kind].id)
	require.Zero(t, before[dualCreditUpfront.kind].exposure)
	require.Zero(t, before[dualCreditMonthly.kind].exposure)

	// Tenure, caps and credit limits are checked by production policy, not test routing.
	capDenial := matrix.denied("over-commercial-cap", dualCreditUpfront.kind, 71_000_000)
	require.True(t, capDenial.hasDecision)
	require.Contains(t, capDenial.reasons, model.RequestedAmountExceedsMerchantLimitDecisionReason)
	payment := startDevelopmentControlPayment(
		t,
		merchant,
		business,
		control,
		headers,
		"dual-credit-upfront",
		fakeProviderCustomerMobile,
	)
	matrix.completeUpfront(broker, payment)
	afterUpfront := matrix.accounts()
	require.Equal(t, before[dualCreditMonthly.kind], afterUpfront[dualCreditMonthly.kind])
	require.Equal(t, before[dualCreditUpfront.kind].id, afterUpfront[dualCreditUpfront.kind].id)
	require.Equal(t, uint64(7_500_000), afterUpfront[dualCreditUpfront.kind].exposure)
	matrix.assertSchedule(payment.fixture.contractID, dualCreditUpfront, before[dualCreditUpfront.kind].id)

	c.switchDualCreditPolicy(operators, merchant, operators.checkoutAssignment, dualCreditDeferred)
	monthlyConfig := commercialCheckoutPolicyJSON(t, dualCreditMonthly.kind, []string{dualCreditMonthly.code})
	c.installPolicy(operators, configuredcheckout.FamilyCode, monthlyConfig,
		onboardingPolicyScope{scope: "merchant_profile", subject: onboarded.profile.String(), validFrom: app.Infrastructure.Clock.Now(), priority: 100})
	ineligible := matrix.denied("deferred-ineligible", dualCreditDeferred.kind, dualCreditPurchaseMinor)
	require.False(t, ineligible.hasDecision, "without an eligible plan no financed decision may be persisted")
	require.Equal(t, afterUpfront, matrix.accounts())
	c.allowDualCreditPlan(onboarded.profile, merchantHeaders, checker, dualCreditDeferred)
	c.allowDualCreditPlan(onboarded.profile, merchantHeaders, checker, dualCreditMonthly)
	// The installment account has room, but the independent monthly limit does not.
	capacityDenial := matrix.denied("monthly-must-not-borrow-installment-credit", dualCreditMonthly.kind, 35_000_000)
	require.True(t, capacityDenial.hasDecision)
	require.Contains(t, capacityDenial.reasons, model.NoAvailableCreditDecisionReason)
	require.Equal(t, afterUpfront, matrix.accounts())

	first := matrix.prepareDeferred("dual-credit-deferred", dualCreditDeferred)
	// Offers and OTP do not reserve credit. Concurrent identical confirmation
	// must not recognize exposure twice; the claim releases on recognition,
	// not on Merchant Verify.
	matrix.assertActiveClaim(first.hosted, false)
	confirmations := matrix.concurrent(first.call, first.call)
	if confirmations[0].status != http.StatusOK {
		confirmations[0], confirmations[1] = confirmations[1], confirmations[0]
	}

	require.Equal(t, http.StatusOK, confirmations[0].status, "%s", confirmations[0].body)
	require.Contains(t, []int{http.StatusOK, http.StatusConflict}, confirmations[1].status, "%s", confirmations[1].body)
	matrix.assertActiveClaim(first.hosted, false)
	recognized := matrix.accounts()
	require.Equal(t, uint64(17_500_000), recognized[dualCreditUpfront.kind].exposure)
	require.Equal(t, before[dualCreditMonthly.kind], recognized[dualCreditMonthly.kind])
	// The next offer may be prepared while the first purchase awaits Verify.
	second := matrix.prepareDeferred("dual-credit-monthly", dualCreditMonthly)
	deferPayment := matrix.completeDeferred(first, confirmations[0].body)
	matrix.assertActiveClaim(first.hosted, false)
	afterDeferred := matrix.accounts()
	require.Equal(t, before[dualCreditUpfront.kind].id, afterDeferred[dualCreditUpfront.kind].id)
	require.Equal(t, uint64(17_500_000), afterDeferred[dualCreditUpfront.kind].exposure)
	require.Equal(t, before[dualCreditMonthly.kind], afterDeferred[dualCreditMonthly.kind])
	matrix.assertSchedule(deferPayment, dualCreditDeferred, before[dualCreditUpfront.kind].id)

	// The other account stays independent of the recognized prior purchase.
	second.call.status = http.StatusOK
	monthlyResponse := callDevelopmentControlBusiness(t, business, second.call)
	monthlyPayment := matrix.completeDeferred(second, monthlyResponse)
	afterMonthly := matrix.accounts()
	require.Equal(t, afterDeferred[dualCreditUpfront.kind], afterMonthly[dualCreditUpfront.kind])
	require.Equal(t, before[dualCreditMonthly.kind].id, afterMonthly[dualCreditMonthly.kind].id)
	require.Equal(t, dualCreditPurchaseMinor, afterMonthly[dualCreditMonthly.kind].exposure)
	matrix.assertSchedule(monthlyPayment, dualCreditMonthly, before[dualCreditMonthly.kind].id)

	// Both checkout policies remain active. Revoke only deferred installment
	// eligibility, then prove a fresh monthly selection still succeeds.
	monthlyApproval := dualCreditPlanDecision(t, merchant, dualCreditMonthly)
	c.post("/admin/merchants/"+onboarded.profile.String()+"/financing-plans/"+dualCreditDeferred.plan.String()+"/eligibility/revoke",
		checker, map[string]any{"command_id": uuid.New(), "financing_plan_version_id": dualCreditDeferred.version}, http.StatusOK)
	revoked := matrix.denied("deferred-revoked", dualCreditDeferred.kind, dualCreditPurchaseMinor)
	require.False(t, revoked.hasDecision, "a revoked plan must not bind a financed decision")
	stillAllowed := matrix.start("monthly-still-allowed", dualCreditPurchaseMinor)
	allowed := matrix.selectPlan(stillAllowed, dualCreditMonthly.kind)
	require.EqualValues(t, "approved", allowed.Offer.Outcome)
	require.Equal(t, dualCreditMonthly.code, allowed.Offer.FinancingPlan.Code)
	require.Equal(t, monthlyApproval, dualCreditPlanDecision(t, merchant, dualCreditMonthly))
	require.Equal(t, afterMonthly, matrix.accounts())
	require.Equal(t, approval, dualCreditTermsApproval(t, merchant))
	require.Equal(t, 2, dualCreditEligibilityCount(t, merchant))

	var contracts, attempts int
	err = db.QueryRow(ctx, `
		SELECT count(DISTINCT c.id), count(p.id)
		FROM bnpl.contracts c LEFT JOIN bnpl.payment_attempts p ON p.contract_id = c.id
		WHERE c.merchant_profile_id = $1 AND c.customer_id = $2
	`, onboarded.profile, merchant.customer.id).Scan(&contracts, &attempts)
	require.NoError(t, err)
	require.Equal(t, 3, contracts)
	require.Equal(t, 1, attempts, "only the up-front plan creates a payment attempt")

	// The three genuine plans share one Collection: the three remaining
	// upfront installments, all three deferred installments and the monthly one.
	matrix.collectMixedThroughKafka(broker, []model.ContractID{payment.fixture.contractID, deferPayment, monthlyPayment})
}

func (m dualCreditHTTP) collectMixedThroughKafka(broker earlyPaymentBroker, contracts []model.ContractID) {
	t := m.c.t
	t.Helper()

	fx := m.merchant
	before := m.accounts()
	var principal uint64
	var selection []string
	rows, err := fx.db.Query(fx.ctx, `SELECT i.id,i.principal_amount_minor FROM bnpl.installments i JOIN bnpl.contracts c ON c.id=i.contract_id
WHERE c.customer_id=$1 AND c.id=ANY($2) AND i.status IN ('scheduled','due','overdue') ORDER BY i.due_at,i.id`, fx.customer.id, contracts)
	require.NoError(t, err)
	for rows.Next() {
		var id model.InstallmentID
		var amount uint64
		require.NoError(t, rows.Scan(&id, &amount))
		selection = append(selection, id.String())
		principal += amount
	}
	require.NoError(t, rows.Err())
	rows.Close()
	require.Len(t, selection, 7, "three genuine product schedules have seven outstanding installments")
	require.Equal(t, before[dualCreditMonthly.kind].exposure+before[dualCreditUpfront.kind].exposure, principal)
	request, err := json.Marshal(map[string][]string{"installment_ids": selection})
	require.NoError(t, err)
	actor := localFakeProviderActor(permission.PaymentsStartSelf, permission.PaymentsReadSelf)
	actor.SubjectID = fx.customer.subjectID
	auth := onboardingHeaders(actor)
	auth[header.IdempotencyKey] = uuid.NewString()
	response := callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: "/api/v1/repayments", headers: auth, body: string(request), status: http.StatusAccepted})
	var created struct {
		Data struct {
			Payment struct {
				ID uuid.UUID `json:"id"`
			} `json:"payment"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &created))
	require.NotEqual(t, uuid.Nil, created.Data.Payment.ID)
	fc, ok := fx.app.External.CollectionPaymentClient.(*financialcorefake.Client)
	require.True(t, ok)
	remote, err := fc.GetBySource(fx.ctx, created.Data.Payment.ID)
	require.NoError(t, err)
	// The original payment-results topic remains registered. Add the separate
	// Collection topic to the same disposable broker and actual registry.
	broker.inputTopic = "fc-collection-accounted-mixed-e2e"
	require.NoError(t, broker.admin.CreateTopic(broker.inputTopic, &sarama.TopicDetail{NumPartitions: 1, ReplicationFactor: 1}, false))
	fx.app.Config.Infrastructure.Messaging.Kafka.Topics.FinancialEvents = broker.inputTopic
	fx.app.Config.Infrastructure.Messaging.Kafka.Consumer.FinancialEventsTopic = broker.inputTopic
	registry, err := fx.app.RegisterConsumers()
	require.NoError(t, err)
	deliveries, stop := broker.subscribe(t, registry.Handle)
	defer stop()
	require.NoError(t, fc.SetCollectionOutcome(remote.CollectionPaymentID, extcollection.AccountingPending))
	payload, err := json.Marshal(map[string]any{"snapshot_id": remote.CollectionPaymentID, "snapshot_revision": remote.SnapshotRevision, "payment_intent_id": remote.PaymentIntentID, "payment_attempt_id": remote.PaymentAttemptID, "journal_entry_id": uuid.NewString(), "amount_minor": principal, "currency": "IRR"})
	require.NoError(t, err)
	message := messaging.Message{Value: payload, Headers: map[string][]byte{"x-event-id": []byte(uuid.NewString()), "x-event-type": []byte(collectionaccounted.EventType)}}
	require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, message))
	first := awaitEarlyPaymentDelivery(t, deliveries)
	require.Error(t, first.err)
	require.False(t, messaging.IsNonRetryable(first.err))
	require.Equal(t, before, m.accounts())
	require.NoError(t, fc.SetCollectionOutcome(remote.CollectionPaymentID, extcollection.Succeeded))
	for i := 0; i < 20; i++ {
		delivery := awaitEarlyPaymentDelivery(t, deliveries)
		if delivery.err == nil {
			break
		}
		if i == 19 {
			t.Fatalf("mixed Collection did not recover: %v", delivery.err)
		}
	}
	_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, created.Data.Payment.ID)
	require.NoError(t, err)
	require.NoError(t, broker.producer.Publish(fx.ctx, broker.inputTopic, message))
	require.NoError(t, awaitEarlyPaymentDelivery(t, deliveries).err)
	require.Eventually(t, func() bool { return broker.committedOffset(t) == 2 }, 15*time.Second, 100*time.Millisecond)
	after := m.accounts()
	for _, kind := range []model.CreditKind{dualCreditUpfront.kind, dualCreditMonthly.kind} {
		require.Equal(t, before[kind].id, after[kind].id)
		require.Zero(t, after[kind].exposure)
	}
	var paid, settlements, claims, journals, completed int
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.installments WHERE contract_id=ANY($1) AND status='paid'`, contracts).Scan(&paid))
	require.Equal(t, 8, paid, "includes the already-paid original upfront")
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1", created.Data.Payment.ID).Scan(&settlements))
	require.Equal(t, 1, settlements)
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE batch_id=$1 AND released_at IS NULL", created.Data.Payment.ID).Scan(&claims))
	require.Zero(t, claims)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.credit_transactions ct JOIN bnpl.installments i ON i.id=ct.reference_id WHERE i.contract_id=ANY($1) AND ct.reason_code='installment_paid'`, contracts).Scan(&journals))
	require.Equal(t, 7, journals)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT count(*) FROM bnpl.contracts WHERE id=ANY($1) AND status='completed' AND remaining_principal_amount_minor=0`, contracts).Scan(&completed))
	require.Equal(t, 3, completed)
	broker.assertNoQuarantine(t)
}

func (c onboardingHTTP) prepareDualCreditCustomer(merchant fakePartnerMerchantFixture, op onboardingOperators) fakeProviderCheckoutCustomer {
	c.t.Helper()

	t := c.t
	admin := onboardingHeaders(localFakeProviderActor(permission.CreditAllocationsManageAny))
	customer := localFakeProviderActor(permission.CreditLimitsCreateSelf)
	customer.SubjectID = model.SubjectID(uuid.MustParse("8b000001-0000-4000-8000-000000000001"))
	customerHeaders := onboardingHeaders(customer)
	put := func(path string, body any, headers map[string]string) *httptest.ResponseRecorder {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		return callFakePartnerCheckout(t, c.router, fakePartnerRequest{
			method: http.MethodPut, path: "/api/v1" + path, headers: headers, body: string(raw), status: http.StatusOK,
		})
	}
	disabled := false
	for _, kind := range []model.CreditKind{dualCreditUpfront.kind, dualCreditMonthly.kind} {
		put("/admin/credits/allocation/defaults", creditallocationuc.DefaultInput{CreditKind: kind, Currency: model.IRRCurrency, Enabled: &disabled}, admin)
	}

	initPath := "/api/v1/credit-requests?credit_kind="
	callFakePartnerCheckout(t, c.router, fakePartnerRequest{
		method: http.MethodPost, path: initPath + string(dualCreditUpfront.kind), headers: customerHeaders, status: http.StatusAccepted,
	})

	const nationalCode = "1000000014"
	var profile fakeProviderCheckoutCustomer
	var owner model.CreditOwnerID
	err := merchant.db.QueryRow(merchant.ctx, `
		SELECT p.id, p.external_customer_id, p.credit_owner_id
		FROM bnpl.customer_profiles p INNER JOIN bnpl.credit_owners o ON o.id = p.credit_owner_id
		WHERE p.external_subject_id = $1 AND o.national_code = $2
	`, customer.SubjectID.AsExternalSubjectID(), nationalCode).Scan(&profile.id, &profile.externalID, &owner)
	require.NoError(t, err)
	profile.subjectID = customer.SubjectID
	now := merchant.app.Infrastructure.Clock.Now()
	c.installPolicy(op, initialcreditlimit.FamilyCode,
		`{"default_amount_minor":90000000,"max_amount_minor":90000000,"valid_days":30}`,
		onboardingPolicyScope{scope: "credit_owner", subject: owner.String(), validFrom: now})
	c.installPolicy(op, customerfinancingfee.FamilyCode,
		`{"first_installment_rate_bps":0,"subsequent_installment_rate_bps":0,"currency":"IRR"}`,
		onboardingPolicyScope{scope: "merchant_profile", subject: merchant.onboarded.profile.String(), validFrom: now})
	collections, err := json.Marshal(collectionsv3.New(merchant.app.Infrastructure.Clock.BusinessLocation()).Configuration())
	require.NoError(t, err)
	c.installPolicy(op, collectionsv3.FamilyCode, string(collections), onboardingPolicyScope{scope: "global", subject: "*", validFrom: now})

	eligible := put("/admin/credits/eligibility-entries", creditallocationuc.EligibilityInput{
		NationalCode: nationalCode,
	}, withNewCommand(admin))
	var result creditallocationrs.PutEligibilitySuccessSchema
	c.decode(eligible, &result)
	require.Len(t, result.Data, 1)
	require.NotEqual(t, uuid.Nil, result.Data[0].ID)
	for _, kind := range []model.CreditKind{dualCreditUpfront.kind, dualCreditMonthly.kind} {
		limit := uint64(90_000_000)
		if kind == dualCreditMonthly.kind {
			limit = 25_000_000
		}

		put("/admin/credits/allocation/rules", creditallocationuc.RuleInput{
			Scope: model.IndividualCreditAllocationScope, EligibilityID: &result.Data[0].ID,
			Currency: model.IRRCurrency, CreditKind: kind, Strategy: model.FixedLimitCreditAllocationStrategy,
			FixedAmountMinor: limit,
		}, admin)
		callFakePartnerCheckout(t, c.router, fakePartnerRequest{
			method: http.MethodPost, path: initPath + string(kind), headers: customerHeaders, status: http.StatusCreated,
		})
	}

	return profile
}

func (c onboardingHTTP) allowDualCreditPlan(
	profile model.MerchantProfileID,
	merchant, checker map[string]string,
	plan dualCreditPlan,
) {
	c.t.Helper()

	// The official catalog keeps these two plans visible but not
	// self-service requestable. Staff may decide their exact version via HTTP.
	c.post("/merchant/financing-eligibilities", merchant, map[string]any{
		"command_id": uuid.New(), "financing_plan_code": plan.code, "financing_plan_version_id": plan.version,
	}, http.StatusConflict)
	c.post("/admin/merchants/"+profile.String()+"/financing-plans/"+plan.plan.String()+"/eligibility/approve",
		checker, map[string]any{"command_id": uuid.New(), "financing_plan_version_id": plan.version}, http.StatusOK)
}

func (c onboardingHTTP) switchDualCreditPolicy(
	op onboardingOperators,
	m fakePartnerMerchantFixture,
	assignment uuid.UUID,
	plan dualCreditPlan,
) uuid.UUID {
	c.t.Helper()

	now := m.app.Infrastructure.Clock.Now()
	body, err := json.Marshal(map[string]any{
		"command_id": uuid.New(), "valid_until": now, "reason": "Exercise the next independently authorized checkout schedule",
	})
	require.NoError(c.t, err)
	callFakePartnerCheckout(c.t, c.router, fakePartnerRequest{
		method: http.MethodPut, path: "/api/v1/admin/policies/assignments/" + assignment.String() + "/expiration",
		headers: op.checker, body: string(body), status: http.StatusOK,
	})
	return c.installPolicy(op, configuredcheckout.FamilyCode, commercialCheckoutPolicyJSON(c.t, plan.kind, []string{plan.code}),
		onboardingPolicyScope{scope: "merchant_profile", subject: m.onboarded.profile.String(), validFrom: now})
}

func dualCreditTermsApproval(t *testing.T, merchant fakePartnerMerchantFixture) model.DecisionID {
	t.Helper()

	var id model.DecisionID
	var approved int
	err := merchant.db.QueryRow(merchant.ctx, `
		SELECT commercial_terms_approval_id, (
			SELECT count(*) FROM bnpl.decisions WHERE target_id=$1 AND outcome='approved'
			AND to_jsonb(reason_codes) ? 'MERCHANT_COMMERCIAL_TERMS_APPROVED'
		) FROM bnpl.merchant_profiles WHERE id=$1
	`, merchant.onboarded.profile).Scan(&id, &approved)
	require.NoError(t, err)
	require.False(t, id.IsZero())
	require.Equal(t, 1, approved)
	return id
}

func dualCreditEligibilityCount(t *testing.T, merchant fakePartnerMerchantFixture) int {
	t.Helper()

	var count int
	err := merchant.db.QueryRow(merchant.ctx, "SELECT count(*) FROM bnpl.merchant_financing_eligibilities WHERE merchant_profile_id=$1 AND status='approved'",
		merchant.onboarded.profile).Scan(&count)
	require.NoError(t, err)
	return count
}

func dualCreditPlanDecision(t *testing.T, merchant fakePartnerMerchantFixture, plan dualCreditPlan) model.DecisionID {
	t.Helper()

	var decision model.DecisionID
	err := merchant.db.QueryRow(merchant.ctx, `
		SELECT last_decision_id FROM bnpl.merchant_financing_eligibilities
		WHERE merchant_profile_id=$1 AND financing_plan_id=$2 AND financing_plan_version_id=$3 AND status='approved'
	`, merchant.onboarded.profile, plan.plan, plan.version).Scan(&decision)
	require.NoError(t, err)
	require.False(t, decision.IsZero())
	return decision
}

type dualCreditHTTP struct {
	c        onboardingHTTP
	merchant fakePartnerMerchantFixture
	business *httptest.Server
	control  developmentControlHTTPFixture
	headers  map[string]string
}

type dualCreditBalance struct {
	id       model.CreditAccountID
	exposure uint64
}

func (m dualCreditHTTP) accounts() map[model.CreditKind]dualCreditBalance {
	t := m.c.t
	t.Helper()

	rows, err := m.merchant.db.Query(m.merchant.ctx, `
		SELECT credit_kind, id, exposure_amount_minor FROM bnpl.credit_accounts
		WHERE customer_id=$1 AND status='active'
	`, m.merchant.customer.id)
	require.NoError(t, err)
	defer rows.Close()
	out := make(map[model.CreditKind]dualCreditBalance)
	for rows.Next() {
		var kind model.CreditKind
		var balance dualCreditBalance
		require.NoError(t, rows.Scan(&kind, &balance.id, &balance.exposure))
		require.NotContains(t, out, kind)
		out[kind] = balance
	}

	require.NoError(t, rows.Err())
	return out
}

func (m dualCreditHTTP) createCall(order string, amount uint64) fakePartnerRequest {
	t := m.c.t
	t.Helper()

	body, err := json.Marshal(checkoutsessionrs.CreatePartnerRequestSchema{
		OutletID: m.merchant.onboarded.outlet, MerchantOrderID: order, IdempotencyKey: order,
		CustomerPhone: fakeProviderCustomerMobile, ReturnDestination: "synthetic-return",
		RequestedAmountMinor: amount, Currency: model.IRRCurrency,
	})
	require.NoError(t, err)
	return fakePartnerRequest{
		method: http.MethodPost, path: "/api/v1/partner/checkout-sessions", headers: m.headers,
		body: string(body), status: http.StatusCreated,
	}
}

func (m dualCreditHTTP) start(order string, amount uint64) fakePartnerHostedFixture {
	t := m.c.t
	t.Helper()

	call := m.createCall(order, amount)
	response := callDevelopmentControlBusiness(t, m.business, call)
	var created checkoutsessionrs.PartnerCreateSuccessSchema
	require.NoError(t, json.Unmarshal(response, &created))
	call.status = http.StatusOK
	replay := callDevelopmentControlBusiness(t, m.business, call)
	var again checkoutsessionrs.PartnerCreateSuccessSchema
	require.NoError(t, json.Unmarshal(replay, &again))
	require.Equal(t, created.Data.CheckoutSessionToken, again.Data.CheckoutSessionToken)
	require.Equal(t, model.OnlinePurchaseChannel, created.Data.PurchaseChannel)
	return fakePartnerHostedFixture{
		token: created.Data.CheckoutSessionToken, path: "/api/v1/checkout-sessions/" + created.Data.CheckoutSessionToken,
		generation: created.Data.EvaluationGeneration, orderID: order, headers: m.headers,
	}
}

func (m dualCreditHTTP) selectPlan(hosted fakePartnerHostedFixture, kind model.CreditKind) fakePartnerSelection {
	t := m.c.t
	t.Helper()

	result := callDevelopmentControlBusiness(t, m.business, fakePartnerRequest{
		method: http.MethodPut, path: hosted.path + "/selection", status: http.StatusOK,
		body: fmt.Sprintf(`{"credit_kind":%q,"expected_evaluation_generation":%d}`, kind, hosted.generation),
	})
	var selected struct {
		Data fakePartnerSelection `json:"data"`
	}
	require.NoError(t, json.Unmarshal(result, &selected))
	require.NotNil(t, selected.Data.Offer)
	return selected.Data
}

type dualCreditDenial struct {
	hasDecision bool
	reasons     []string
}

func (m dualCreditHTTP) denied(order string, kind model.CreditKind, amount uint64) dualCreditDenial {
	t := m.c.t
	t.Helper()

	hosted := m.start(order, amount)
	offer := m.selectPlan(hosted, kind).Offer
	require.EqualValues(t, "denied", offer.Outcome)
	var contract bool
	var denial dualCreditDenial
	err := m.merchant.db.QueryRow(m.merchant.ctx, `
		SELECT s.contract_id IS NOT NULL, s.decision_id IS NOT NULL, coalesce(d.reason_codes,'{}'::text[])
		FROM bnpl.checkout_sessions s LEFT JOIN bnpl.decisions d ON d.id=s.decision_id WHERE s.public_token=$1
	`, hosted.token).Scan(&contract, &denial.hasDecision, &denial.reasons)
	require.NoError(t, err)
	require.False(t, contract)
	// A product-scoped denial intentionally keeps the hosted checkout open.
	// Close it through the terminal before starting the next test order.
	response := callDevelopmentControlBusiness(t, m.business, fakePartnerRequest{
		method: http.MethodPost, path: "/api/v1/partner/checkout-sessions/" + hosted.token + "/cancel",
		headers: hosted.headers, status: http.StatusOK,
	})
	var canceled checkoutprojection.CancelSuccessSchema
	require.NoError(t, json.Unmarshal(response, &canceled))
	require.Equal(t, model.CanceledCheckoutSessionStatus, canceled.Data.Status)
	m.assertActiveClaim(hosted, false)

	return denial
}

func (m dualCreditHTTP) completeUpfront(broker earlyPaymentBroker, p developmentControlPaymentFixture) {
	t := m.c.t
	t.Helper()

	registry, err := m.merchant.app.RegisterConsumers()
	require.NoError(t, err)
	// Accepted by Development Control is not activation until the real consumer commits.
	m.control.paymentOutcome(t, p.controlPath, "success", http.StatusAccepted)
	require.Equal(t, p.before, readFakeCheckoutRecoveryState(t, p.fixture))
	deliveries, stop := broker.subscribe(t, registry.Handle)
	defer stop()
	first := awaitDevelopmentControlDelivery(t, deliveries)
	paid := readFakeCheckoutRecoveryState(t, p.fixture)
	require.Equal(t, model.ActiveContractStatus, paid.contractStatus)
	require.Equal(t, model.SucceededPaymentAttemptState, paid.attemptState)
	require.Equal(t, model.PaidInstallmentStatus, paid.installmentStatus)
	require.EqualValues(t, 2_500_000, paid.paidAmount)
	require.Equal(t, 1, paid.increaseCount)
	require.Equal(t, 1, paid.activationCount)
	require.Zero(t, paid.recoveryInboxCount)

	m.control.paymentOutcome(t, p.controlPath, "success", http.StatusAccepted)
	replay := awaitDevelopmentControlDelivery(t, deliveries)
	require.Equal(t, first.message.Value, replay.message.Value)
	require.Eventually(t, func() bool {
		return broker.committedOffset(t) == replay.message.Offset+1
	}, 15*time.Second, 100*time.Millisecond)
	m.control.assertStatus(t, p.controlPath, checkoutpayment.SucceededPaymentStatus)
	p.verify.status = http.StatusOK
	m.verify(p.verify, "devcontrol-dual-credit-upfront")
	require.Equal(t, paid, readFakeCheckoutRecoveryState(t, p.fixture))
	var authoritativeEvents int
	err = m.merchant.db.QueryRow(m.merchant.ctx, `
		SELECT count(*) FROM bnpl.integration_inbox
		WHERE external_reference=$1 AND source_service='financial-core' AND status='processed'
	`, p.fixture.paymentIntentID).Scan(&authoritativeEvents)
	require.NoError(t, err)
	require.Equal(t, 1, authoritativeEvents)
}

type dualCreditConfirmation struct {
	hosted fakePartnerHostedFixture
	call   fakePartnerRequest
}

func (m dualCreditHTTP) prepareDeferred(order string, plan dualCreditPlan) dualCreditConfirmation {
	t := m.c.t
	t.Helper()

	hosted := m.start(order, dualCreditPurchaseMinor)
	selected := m.selectPlan(hosted, plan.kind)
	require.EqualValues(t, "approved", selected.Offer.Outcome)
	require.Equal(t, plan.kind, selected.Offer.CreditKind)
	require.Equal(t, plan.code, selected.Offer.FinancingPlan.Code)
	require.False(t, selected.Offer.FinancingPlan.InitialPaymentRequired)
	require.Zero(t, *selected.Offer.PayableNowAmountMinor)
	callDevelopmentControlBusiness(t, m.business, fakePartnerRequest{
		method: http.MethodPost, path: hosted.path + "/otp-challenges", status: http.StatusOK,
		body: fmt.Sprintf(`{"expected_evaluation_generation":%d}`, selected.Generation),
	})
	body := m.control.request(t, developmentControlHTTPCall{
		method: http.MethodPost, path: "/control/otp", token: m.control.token, origin: m.control.baseURL,
		body: fmt.Sprintf(`{"recipient":%q,"template_id":%q}`, fakeProviderCustomerMobile, m.control.template), status: http.StatusOK,
	})
	var otp struct {
		Code string `json:"otp"`
	}
	require.NoError(t, json.Unmarshal(body, &otp))
	require.Len(t, otp.Code, 6)
	return dualCreditConfirmation{hosted: hosted, call: fakePartnerRequest{
		method: http.MethodPost, path: hosted.path + "/confirm",
		headers: map[string]string{"Idempotency-Key": "dual-credit-confirm-" + hosted.token},
		body:    fmt.Sprintf(`{"expected_evaluation_generation":%d,"otp_code":%q}`, selected.Generation, otp.Code),
	}}
}

type dualCreditHTTPResult struct {
	status int
	body   []byte
	err    error
}

func (m dualCreditHTTP) concurrent(calls ...fakePartnerRequest) []dualCreditHTTPResult {
	t := m.c.t
	t.Helper()

	start := make(chan struct{})
	results := make([]chan dualCreditHTTPResult, len(calls))
	for i, call := range calls {
		request, err := http.NewRequestWithContext(t.Context(), call.method, m.business.URL+call.path, strings.NewReader(call.body))
		require.NoError(t, err)
		request.Header.Set("Content-Type", "application/json")
		for key, value := range call.headers {
			request.Header.Set(key, value)
		}

		result := make(chan dualCreditHTTPResult, 1)
		results[i] = result
		go func() {
			<-start
			response, err := m.business.Client().Do(request)
			if err != nil {
				result <- dualCreditHTTPResult{err: err}
				return
			}

			defer func() { _ = response.Body.Close() }()
			body, err := io.ReadAll(io.LimitReader(response.Body, 65536))
			result <- dualCreditHTTPResult{status: response.StatusCode, body: body, err: err}
		}()
	}

	close(start)
	out := make([]dualCreditHTTPResult, len(results))
	for i, result := range results {
		out[i] = <-result
		require.NoError(t, out[i].err)
	}

	return out
}

func (m dualCreditHTTP) assertActiveClaim(hosted fakePartnerHostedFixture, active bool) {
	t := m.c.t
	t.Helper()

	var found bool
	err := m.merchant.db.QueryRow(m.merchant.ctx, `
		SELECT EXISTS (
			SELECT 1 FROM bnpl.credit_owner_checkout_claims c
			JOIN bnpl.checkout_sessions s ON c.checkout_session_id=s.id
			WHERE s.public_token=$1 AND c.released_at IS NULL
		)
	`, hosted.token).Scan(&found)
	require.NoError(t, err)
	require.Equal(t, active, found)
}

func (m dualCreditHTTP) completeDeferred(p dualCreditConfirmation, body []byte) model.ContractID {
	t := m.c.t
	t.Helper()

	hosted, order := p.hosted, p.hosted.orderID
	var result checkoutsessionrs.HostedExternalConfirmSuccessSchema
	require.NoError(t, json.Unmarshal(body, &result))
	confirmed := result.Data
	require.False(t, confirmed.PaymentRequired)
	require.False(t, confirmed.ReconfirmRequired)
	require.Empty(t, confirmed.RedirectURL)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, confirmed.Status)

	var contract model.ContractID
	var entitlement, receivable string
	var attempts int
	err := m.merchant.db.QueryRow(m.merchant.ctx, `
		SELECT c.id, c.financial_merchant_entitlement_id, c.financial_receivable_id,
			(SELECT count(*) FROM bnpl.payment_attempts p WHERE p.contract_id=c.id)
		FROM bnpl.checkout_sessions s JOIN bnpl.contracts c ON c.id=s.contract_id
		WHERE s.public_token=$1 AND s.merchant_verified_at IS NULL AND c.status='active'
	`, hosted.token).Scan(&contract, &entitlement, &receivable, &attempts)
	require.NoError(t, err)
	require.NotEmpty(t, entitlement)
	require.Equal(t, entitlement, receivable)
	fc, ok := m.merchant.app.External.CheckoutPaymentClient.(*financialcorefake.Client)
	require.True(t, ok)
	require.NoError(t, fc.ValidateSettlementEntitlement(
		m.merchant.onboarded.merchant.String(),
		entitlement,
		string(model.IRRCurrency),
		int64(dualCreditPurchaseMinor),
	))
	require.Zero(t, attempts)
	m.verify(fakePartnerRequest{
		method: http.MethodPost, path: "/api/v1/partner/checkout-sessions/" + hosted.token + "/verify",
		headers: hosted.headers, body: fmt.Sprintf(`{"merchant_order_id":%q}`, order), status: http.StatusOK,
	}, order)
	return contract
}

func (m dualCreditHTTP) verify(call fakePartnerRequest, order string) {
	t := m.c.t
	t.Helper()

	first := callDevelopmentControlBusiness(t, m.business, call)
	var result checkoutsessionrs.VerifyByMerchantSuccessSchema
	require.NoError(t, json.Unmarshal(first, &result))
	require.Equal(t, model.CompletedCheckoutSessionStatus, result.Data.Status)
	require.Equal(t, order, result.Data.MerchantOrderID)
	require.False(t, result.Data.VerifiedAt.IsZero())
	second := callDevelopmentControlBusiness(t, m.business, call)
	var replay checkoutsessionrs.VerifyByMerchantSuccessSchema
	require.NoError(t, json.Unmarshal(second, &replay))
	require.Equal(t, result.Data, replay.Data)
}

func (m dualCreditHTTP) assertSchedule(contract model.ContractID, plan dualCreditPlan, account model.CreditAccountID) {
	t := m.c.t
	t.Helper()

	var activated time.Time
	var exposure, otherAccountEntries int
	var exposureMinor uint64
	var gotVersion model.FinancingPlanVersionID
	var gotAccount model.CreditAccountID
	var gotKind model.CreditKind
	var gotCode string
	err := m.merchant.db.QueryRow(m.merchant.ctx, `
		SELECT activated_at, financing_plan_version_id, credit_account_id, credit_kind, financing_plan_code
		FROM bnpl.contracts WHERE id=$1 AND merchant_profile_id=$2 AND customer_id=$3 AND status='active'
	`, contract, m.merchant.onboarded.profile, m.merchant.customer.id).Scan(&activated, &gotVersion, &gotAccount, &gotKind, &gotCode)
	require.NoError(t, err)
	require.Equal(t, model.FinancingPlanVersionID(plan.version), gotVersion)
	require.Equal(t, account, gotAccount)
	require.Equal(t, plan.kind, gotKind)
	require.Equal(t, plan.code, gotCode)
	err = m.merchant.db.QueryRow(m.merchant.ctx, `
		SELECT count(*) FILTER (WHERE credit_account_id=$2),
			count(*) FILTER (WHERE credit_account_id<>$2),
			coalesce(sum(amount_minor) FILTER (WHERE credit_account_id=$2),0)
		FROM bnpl.credit_transactions WHERE reference_id=$1 AND reference_type='contract' AND type='exposure_increased'
	`, contract, account).Scan(&exposure, &otherAccountEntries, &exposureMinor)
	require.NoError(t, err)
	require.Equal(t, 1, exposure)
	require.Zero(t, otherAccountEntries)
	wantExposure := dualCreditPurchaseMinor
	if plan.code == dualCreditUpfront.code {
		wantExposure -= 2_500_000
	}

	require.Equal(t, wantExposure, exposureMinor)

	rows, err := m.merchant.db.Query(m.merchant.ctx, `
		SELECT installment_order, principal_amount_minor, upfront_amount_minor, paid_amount_minor, due_at, status
		FROM bnpl.installments WHERE contract_id=$1 ORDER BY installment_order
	`, contract)
	require.NoError(t, err)
	defer rows.Close()
	var wantPrincipal []uint64
	switch plan.code {
	case dualCreditUpfront.code:
		wantPrincipal = []uint64{2_500_000, 2_500_000, 2_500_000, 2_500_000}

	case dualCreditDeferred.code:
		wantPrincipal = []uint64{3_333_334, 3_333_333, 3_333_333}

	case dualCreditMonthly.code:
		wantPrincipal = []uint64{dualCreditPurchaseMinor}
	}

	i := 0
	for rows.Next() {
		var order int
		var principal, upfront, paid uint64
		var due time.Time
		var status model.InstallmentStatus
		require.NoError(t, rows.Scan(&order, &principal, &upfront, &paid, &due, &status))
		require.Less(t, i, len(wantPrincipal))
		require.Equal(t, i+1, order)
		require.Equal(t, wantPrincipal[i], principal)
		if plan.code == dualCreditUpfront.code && i == 0 {
			require.Zero(t, upfront)
			require.Equal(t, principal, paid)
			require.Equal(t, model.PaidInstallmentStatus, status)
			var decisionAt time.Time
			err = m.merchant.db.QueryRow(m.merchant.ctx, `
				SELECT d.decided_at FROM bnpl.checkout_sessions s JOIN bnpl.decisions d ON d.id=s.decision_id WHERE s.contract_id=$1
			`, contract).Scan(&decisionAt)
			require.NoError(t, err)
			require.True(t, decisionAt.Add(10*time.Minute).Equal(due), "the first payment deadline remains decision-anchored")
		} else {
			require.Zero(t, upfront)
			require.Zero(t, paid)
			require.Equal(t, model.ScheduledInstallmentStatus, status)
			want := jalali.AddMonthsClamped(activated, i+1)
			switch plan.code {
			case dualCreditUpfront.code:
				want = jalali.AddMonthsClamped(activated, i)

			case dualCreditMonthly.code:
				want, err = jalali.StartOfFollowingTehranMonth(activated)
				require.NoError(t, err)
			}

			require.True(t, want.Equal(due), "plan=%s installment=%d due=%s want=%s", plan.code, order, due, want)
		}

		i++
	}

	require.NoError(t, rows.Err())
	require.Equal(t, len(wantPrincipal), i)
}

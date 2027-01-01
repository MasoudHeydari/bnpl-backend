//go:build development && integration

package invariants

import (
	"context"
	"crypto/rand"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financialcommandexecutionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/inboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/managedpolicyrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantcommissionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantoutletrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementadjustmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementinstallmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/outboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/sagarp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/observer"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	fc "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	coremock "github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/mock/contractucmock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	checkoutcatalog "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/catalog"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	settlementpolicy "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
	"github.com/parstis/bnpl-backend/test/support/pointfixture"
)

var pointTerminalNationalSeq atomic.Uint64

type pointTerminalRecoveryFixture struct {
	f           *securityFixture
	withTx      func(repo.TxHandler) error
	recovery    *checkoutsessionuc.UseCase
	publication model.PublishedMerchantPointPaymentLink
	proof       model.PointActivationEvidence
	scope       model.MerchantPointPaymentLinkScope
	upfront     bool
	contractUC  *contractuc.UseCase
	entitlement *pointPaymentEntitlementClient
}

type pointTerminalPurchase struct {
	claim         model.PointCheckoutFinancialConfirmation
	installmentID model.InstallmentID
	attemptID     model.PaymentAttemptID
	intentID      string
	sessionID     string
	invoiceID     string
	amountMinor   int64
}

func TestPostgreSQLApplyPointUpfrontPaymentTerminalFailureCancelsPendingContract(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	purchase := fx.seedFailedPurchase(t, "apply-terminal")

	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		return fx.recovery.ApplyPointUpfrontPaymentTerminalFailure(ctx, tx, purchase.claim.ContractID, time.Now().UTC().Add(24*time.Hour))
	}))

	fx.requireCanceled(t, purchase)
}

func TestPostgreSQLReconciledPointFailureUsesTerminalPolicy(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	purchase := fx.seedFailedPurchase(t, "reconciled-terminal")
	uc, _ := fx.paymentResult(t, purchase, fc.FailedPaymentStatus)

	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		if err := uc.LockSettlementAttemptOnTx(ctx, tx, purchase.attemptID); err != nil {
			return err
		}
		return uc.SyncCheckoutAfterRetryablePaymentTerminal(ctx, tx, purchase.claim.ContractID, time.Now().UTC().Add(24*time.Hour))
	}))

	fx.requireCanceled(t, purchase)
}

func TestPostgreSQLRecoverConfirmedPointTerminalUpfrontFailuresCancelsPendingContract(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	purchase := fx.seedFailedPurchase(t, "recover-terminal")
	fx.useExpiredRecoveryClock(t, 25)

	recovered, err := fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, recovered)
	fx.requireCanceled(t, purchase)

	recovered, err = fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
	require.NoError(t, err)
	require.Zero(t, recovered)
}

func TestPostgreSQLRecoverConfirmedPointTerminalUpfrontFailuresConcurrent(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	purchase := fx.seedFailedPurchase(t, "recover-concurrent")
	fx.useExpiredRecoveryClock(t, 25)

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, recoverErr := fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
			errs <- recoverErr
		}()
	}
	wg.Wait()
	close(errs)
	for recoverErr := range errs {
		require.NoError(t, recoverErr)
	}

	fx.requireCanceled(t, purchase)
}

func TestPostgreSQLRecoverConfirmedPointTerminalUpfrontFailuresDoesNotStarve(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 1)
	poison := fx.seedFailedPurchase(t, "recover-poison")
	eligible := fx.seedFailedPurchase(t, "recover-eligible")
	fx.useExpiredRecoveryClock(t, 1)

	_, err := fx.f.admin.Exec(fx.f.ctx, `ALTER TABLE bnpl.checkout_sessions DISABLE TRIGGER ALL`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, enableErr := fx.f.admin.Exec(context.Background(), `ALTER TABLE bnpl.checkout_sessions ENABLE TRIGGER ALL`)
		require.NoError(t, enableErr)
	})
	_, err = fx.f.admin.Exec(
		fx.f.ctx,
		`UPDATE bnpl.checkout_sessions SET customer_id = $1 WHERE id = $2`,
		eligible.claim.Source.CustomerID,
		poison.claim.Source.SessionID,
	)
	require.NoError(t, err)
	_, err = fx.f.admin.Exec(fx.f.ctx, `ALTER TABLE bnpl.checkout_sessions ENABLE TRIGGER ALL`)
	require.NoError(t, err)
	_, err = fx.f.admin.Exec(
		fx.f.ctx,
		`UPDATE bnpl.contracts SET updated_at = clock_timestamp() - interval '1 hour' WHERE id = $1`,
		poison.claim.ContractID,
	)
	require.NoError(t, err)

	recovered, err := fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
	require.Error(t, err)
	require.Zero(t, recovered)
	fx.requirePending(t, poison)
	fx.requirePending(t, eligible)

	recovered, err = fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, recovered)
	fx.requireCanceled(t, eligible)
	fx.requirePending(t, poison)
}

func newPointTerminalRecoveryFixture(t *testing.T, batchSize int) *pointTerminalRecoveryFixture {
	t.Helper()

	return newPointTerminalRecoveryFixtureWithPlan(t, batchSize, false)
}

func newPointTerminalRecoveryFixtureWithPlan(t *testing.T, batchSize int, upfront bool, merchantFunding ...bool) *pointTerminalRecoveryFixture {
	t.Helper()

	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))

	owner := insertAcceptancePointProfile(t, f)
	masterID := insertPointActivationMaster(t, f, owner)
	if upfront {
		testPointAnnexIssuanceEvidenceForPlan(t, f, owner, masterID, 4, true)
	} else if len(merchantFunding) > 0 && merchantFunding[0] {
		testPointAnnexIssuanceEvidenceForPlan(t, f, owner, masterID, 3, false)
	} else {
		testPointAnnexIssuanceEvidence(t, f, owner, masterID)
	}

	var (
		pointID   model.MerchantAcceptancePointID
		signer    model.SubjectID
		proof     model.PointActivationEvidence
		planProof model.PointActivationPlanEvidence
	)
	err := f.runtime.Pool.QueryRow(f.ctx, `
		SELECT an.acceptance_point_id, mc.actor_subject_id,
			(an.terms_snapshot #>> '{merchant_terms,0,plan_version_id}')::uuid,
			m.id, m.template_id, m.template_version, m.document_sha256, mc.command_id,
			an.id, an.template_id, an.template_version, an.document_sha256, ac.command_id
		FROM agreements m
		JOIN merchant_onboarding_consents mc ON mc.agreement_id = m.id
		JOIN agreements an ON an.master_agreement_id = m.id AND an.status = 'active'
		JOIN merchant_onboarding_consents ac ON ac.agreement_id = an.id AND ac.actor_subject_id = mc.actor_subject_id
		WHERE m.id = $1 AND m.status = 'active'`, masterID,
	).Scan(
		&pointID,
		&signer,
		&planProof.PlanVersionID,
		&proof.Master.ID,
		&proof.Master.TemplateID,
		&proof.Master.TemplateVersion,
		&proof.Master.DocumentSHA256,
		&proof.MasterConsentCommandID,
		&planProof.Annex.ID,
		&planProof.Annex.TemplateID,
		&planProof.Annex.TemplateVersion,
		&planProof.Annex.DocumentSHA256,
		&planProof.AnnexConsentCommandID,
	)
	require.NoError(t, err)

	policiesAt := time.Now().UTC().Truncate(time.Microsecond)
	planProof.CommissionPolicy = insertActivationPointPolicy(t, f, pointID, "merchant_commission", policiesAt)
	planProof.SettlementPolicy = insertActivationPointPolicy(t, f, pointID, "merchant_settlement", policiesAt)
	planProof.ApprovalRevision = 1
	proof.Plans = []model.PointActivationPlanEvidence{fixtureActivationPlan(t, f, pointID, planProof, policiesAt)}
	proof.MerchantReferenceVersion = 3
	proof.SettlementDestination.ID = model.ExternalSettlementDestinationID(uuid.New())
	proof.SettlementDestination.Version = 2
	scope := model.MerchantPointPaymentLinkScope{
		AcceptancePointID:  pointID,
		MerchantProfileID:  owner.ID,
		ExternalMerchantID: owner.ExternalMerchantID,
	}
	points := merchantacceptancepointrp.New()
	links := merchantpaymentlinkrp.New()
	withTx := func(run repo.TxHandler) error {
		return f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, run)
		})
	}

	var revision int64
	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		q := points.Tx(tx)
		point, getErr := q.GetByID(ctx, owner.ID, pointID)
		if getErr != nil {
			return getErr
		}

		at := time.Now().UTC().Truncate(time.Microsecond)
		proof.Channel = point.SalesChannel
		proof.Channel.ObservedAt = at
		proof.MerchantObservedAt = at
		proof.SettlementDestination.ObservedAt = at
		ev, actErr := point.NewActivation(proof, signer, uuid.New(), at)
		if actErr != nil {
			return actErr
		}

		revision = ev.Revision
		governed, decisionErr := pointfixture.WithDecision(ctx, tx, ev)
		if decisionErr != nil {
			return decisionErr
		}
		return q.RecordTransition(ctx, governed)
	}))

	linkID := model.MerchantPaymentLinkID(uuid.New())
	var publication model.PublishedMerchantPointPaymentLink
	require.NoError(t, withTx(func(ctx context.Context, tx repo.Tx) error {
		var createErr error
		publication, createErr = links.CreatePublishedPointRoot(
			ctx,
			tx,
			scope,
			revision,

			linkID,
			uuid.NewString(),
			time.Now().UTC(),
		)
		return createErr
	}))

	recovery, err := checkoutsessionuc.NewPointTerminalRecoveryUseCase(
		f.runtime,
		checkoutsessionrp.New(),
		customerprofilerp.New(),
		contractrp.New(),
		paymentattemptrp.New(),
		installmentrp.New(),
		installmentchargerp.New(),
		adapterclock.NewSystem(time.UTC, time.UTC),
		batchSize,
	)
	require.NoError(t, err)

	entitlement := &pointPaymentEntitlementClient{}
	contractUC := newPointPaymentContractUseCase(t, f, entitlement)
	return &pointTerminalRecoveryFixture{
		f:           f,
		upfront:     upfront,
		contractUC:  contractUC,
		entitlement: entitlement,
		withTx:      withTx,
		recovery:    recovery,
		publication: publication,
		proof:       proof,
		scope:       scope,
	}
}

func (fx *pointTerminalRecoveryFixture) useExpiredRecoveryClock(t *testing.T, batchSize int) {
	t.Helper()

	var deadline time.Time
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT max(expires_at) FROM contracts WHERE point_checkout_session_id IS NOT NULL`).Scan(&deadline))
	recovery, err := checkoutsessionuc.NewPointTerminalRecoveryUseCase(
		fx.f.runtime,
		checkoutsessionrp.New(),
		customerprofilerp.New(),
		contractrp.New(),
		paymentattemptrp.New(),
		installmentrp.New(),
		installmentchargerp.New(),
		adapterclock.NewFixed(deadline.Add(time.Second), time.UTC),
		batchSize,
	)
	require.NoError(t, err)
	fx.recovery = recovery
}

func (fx *pointTerminalRecoveryFixture) requireRetryOpen(t *testing.T, purchase pointTerminalPurchase) {
	t.Helper()

	fx.requirePending(t, purchase)
	var status string
	var claims int
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT status FROM checkout_sessions WHERE id=$1`, purchase.claim.Source.SessionID).Scan(&status))
	require.Equal(t, "open", status)
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM credit_owner_checkout_claims WHERE checkout_session_id=$1 AND released_at IS NULL`, purchase.claim.Source.SessionID).Scan(&claims))
	require.Equal(t, 1, claims)
}

func (fx *pointTerminalRecoveryFixture) cancelResolvedPointPurchase(t *testing.T, purchase pointTerminalPurchase) {
	t.Helper()

	var token model.CheckoutSessionToken
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT public_token FROM checkout_sessions WHERE id=$1`, purchase.claim.Source.SessionID).Scan(&token))
	out, err := fx.recovery.CancelPublishedPointCheckoutSession(fx.f.ctx, checkoutsessionuc.PublishedPointCheckoutSessionInput{
		Token: token, Subject: purchase.claim.BuyerSubjectID,
	})
	require.NoError(t, err)
	require.Equal(t, model.CanceledCheckoutSessionStatus, out.Session.Status)
	fx.requireCanceled(t, purchase)
	var claims int
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM credit_owner_checkout_claims WHERE checkout_session_id=$1 AND released_at IS NULL`, purchase.claim.Source.SessionID).Scan(&claims))
	require.Zero(t, claims)
}

func TestPostgreSQLPointResolvedFailureReopensAndBuyerMayCancel(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	purchase := fx.seedFailedPurchase(t, "retry-open-cancel")
	recovered, err := fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, recovered)
	fx.requireRetryOpen(t, purchase)
	recovered, err = fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
	require.NoError(t, err)
	require.Zero(t, recovered, "an open retry must not be reprocessed before deadline")
	fx.cancelResolvedPointPurchase(t, purchase)
	fx.cancelResolvedPointPurchase(t, purchase)
}

func (fx *pointTerminalRecoveryFixture) seedFailedPurchase(t *testing.T, key string) pointTerminalPurchase {
	t.Helper()

	return fx.seedNewCustomerPurchase(t, key, true)
}

func (fx *pointTerminalRecoveryFixture) seedNewCustomerPurchase(t *testing.T, key string, failed bool, recognitionOnly ...bool) pointTerminalPurchase {
	t.Helper()

	customer := model.CustomerID(uuid.New())
	subject := model.ExternalSubjectID(uuid.New())
	nationalCode := fmt.Sprintf("8%09d", pointTerminalNationalSeq.Add(1))
	_, err := fx.f.admin.Exec(fx.f.ctx, `
		WITH owner AS (INSERT INTO bnpl.credit_owners(national_code) VALUES ($1) RETURNING id)
		INSERT INTO bnpl.customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
		SELECT $2,$3,$4,id,'IR','active' FROM owner`,
		nationalCode,
		customer,
		subject,
		uuid.New(),
	)
	require.NoError(t, err)

	return fx.seedPurchase(t, key, customer, subject, uuid.Nil, failed, recognitionOnly...)
}

func (fx *pointTerminalRecoveryFixture) seedPurchase(t *testing.T, key string, customer model.CustomerID, subject model.ExternalSubjectID, accountID uuid.UUID, failed bool, recognitionOnly ...bool) pointTerminalPurchase {
	t.Helper()
	noUpfront := len(recognitionOnly) > 0 && recognitionOnly[0]
	if noUpfront {
		require.False(t, fx.upfront)
		require.False(t, failed)
	}

	token, err := model.GenerateCheckoutSessionToken(rand.Reader)
	require.NoError(t, err)
	now := time.Now().UTC()
	preparation := repo.PointCheckoutPreparation{
		Scope:                       fx.scope,
		LinkID:                      fx.publication.Link.ID,
		PublishedActivationRevision: fx.publication.ActivationRevision,
		CustomerID:                  customer,
		CommandID:                   uuid.New(),
		AmountMinor:                 5_000_000,
		Currency:                    model.IRRCurrency,
		Token:                       token,
		ReturnURL:                   "https://checkout.test/checkout/" + string(token),
		Now:                         now,
		ExpiresAt:                   now.Add(2 * time.Minute),
	}

	in := model.PointCheckoutFinancialConfirmation{
		ActivationRevision: fx.publication.ActivationRevision,
		DecisionID:         model.DecisionID(uuid.New()),
		ContractID:         model.ContractID(uuid.New()),
		Destination:        fx.proof.SettlementDestination,
		CommandID:          uuid.New(),
		BuyerSubjectID:     subject,
	}
	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		q := checkoutsessionrp.New().Tx(tx).(repo.CheckoutSessionPointTxQueryer)
		source, prepareErr := q.PreparePointCheckout(ctx, preparation)
		if prepareErr != nil {
			return prepareErr
		}

		in.Source = source
		return nil
	}))
	if accountID == uuid.Nil {
		accountID = uuid.New()
		_, err := fx.f.runtime.Pool.Exec(fx.f.ctx,
			`INSERT INTO credit_accounts(id,customer_id,currency,credit_kind,status,effective_from,limit_amount_minor)
			VALUES($1,$2,'IRR','pay_in_installments','active',now(),10000000)`, accountID, customer)
		require.NoError(t, err)
	}

	seedPointFinancialCommitmentWithTerms(t, fx.f, in, fx.proof, fx.withTx, accountID, fx.upfront, noUpfront)
	if fx.upfront || noUpfront {
		_, err := fx.f.runtime.Pool.Exec(fx.f.ctx, `
			INSERT INTO merchant_commission_quotes (
				contract_id, merchant_profile_id, purchase_channel, financing_plan_code,
				gross_purchase_amount_minor, commission_rate_bps, commission_amount_minor, used_default_rate,
				currency, commission_policy_id, commission_policy_version, settlement_policy_id, settlement_policy_version,
				selection_evidence, relative_schedule
			) SELECT c.id,c.merchant_profile_id,c.purchase_channel,c.financing_plan_code,c.requested_amount_minor,
				0,0,false,c.currency,$2,'1',$3,'1',
				jsonb_build_array(
					jsonb_build_object('family','merchant_commission','selection_timestamp',now(),'denied',false,'selected',
						jsonb_build_array(jsonb_build_object('assignment_id',a.id,'policy_id',$2::text,'policy_configuration_version','1','scope','merchant_acceptance_point','subject_id',$4::text))),
					jsonb_build_object('family','merchant_settlement','selection_timestamp',now(),'denied',false,'selected',
						jsonb_build_array(jsonb_build_object('assignment_id',b.id,'policy_id',$3::text,'policy_configuration_version','1','scope','merchant_acceptance_point','subject_id',$4::text)))),
				'[{"month_offset":1,"day_of_month":10,"share_bps":10000}]'
			FROM contracts c JOIN policy_assignments a ON a.policy_id=$2 AND a.subject_id=$4
			JOIN policy_assignments b ON b.policy_id=$3 AND b.subject_id=$4 WHERE c.id=$1`,
			in.ContractID,
			fx.proof.Plans[0].CommissionPolicy.ID,
			fx.proof.Plans[0].SettlementPolicy.ID,
			fx.scope.AcceptancePointID.String(),
		)
		require.NoError(t, err)
	}

	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		claimed, claimErr := checkoutsessionrp.New().ClaimPointFinancialConfirmation(ctx, tx, in)
		if claimErr == nil && noUpfront {
			in = claimed
		}
		return claimErr
	}))

	installmentID := model.InstallmentID(uuid.New())
	attemptID := model.PaymentAttemptID(uuid.New())
	amountMinor := int64(100)
	installmentCount := 1
	if fx.upfront {
		amountMinor = 1_250_000
		installmentCount = 4
	} else if noUpfront {
		amountMinor = 1_666_666
		installmentCount = 3
		attemptID = model.PaymentAttemptID{}
	}
	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		_, insertErr := tx.Exec(ctx, `
			INSERT INTO installments (
				id, decision_id, contract_id, customer_id, merchant_profile_id, installment_order, currency,
				principal_amount_minor, total_amount_minor, due_at, status, collections_policy_id,
				collections_policy_version, collections_default_after_days
			) SELECT CASE WHEN n=1 THEN $1 ELSE gen_random_uuid() END,decision_id,id,customer_id,merchant_profile_id,n,'IRR',$3+CASE WHEN $5 AND n=1 THEN 2 ELSE 0 END,$3+CASE WHEN $5 AND n=1 THEN 2 ELSE 0 END,now()+make_interval(days=>30*(n-1)),'offered',
				'collections_default','v3',90 FROM contracts CROSS JOIN generate_series(1,$4::integer) n WHERE id=$2`,
			installmentID,
			in.ContractID,
			amountMinor,
			installmentCount,
			noUpfront,
		)
		if insertErr != nil || noUpfront {
			return insertErr
		}

		_, insertErr = tx.Exec(ctx, `
			INSERT INTO payment_attempts (
				id,contract_id,installment_id,amount_minor,currency,purpose,success_return_url,failure_return_url,
				cancel_return_url,state,channel,idempotency_key,request_fingerprint
			) VALUES($1,$2,$3,$5,'IRR','checkout_first_installment',
				'https://checkout.test','https://checkout.test','https://checkout.test','created','gateway',
				$4,'sha256:' || repeat('b',64))`,
			attemptID,
			in.ContractID,
			installmentID,
			key,
			amountMinor,
		)
		if insertErr != nil {
			return insertErr
		}

		_, insertErr = tx.Exec(ctx, `
			INSERT INTO payment_attempt_items(payment_attempt_id,item_type,source_id,amount_minor,effect)
			VALUES($1,'principal',$2,$3,'debit')`,
			attemptID,
			installmentID,
			amountMinor,
		)
		return insertErr
	}))

	if failed {
		_, err = fx.f.runtime.Pool.Exec(fx.f.ctx, `
		UPDATE payment_attempts
		SET state='failed', failed_at=clock_timestamp(), failure_code='provider_failed',
			financial_outcome_resolved=true, updated_at=clock_timestamp()
		WHERE id=$1`, attemptID)
		require.NoError(t, err)

	}
	purchase := pointTerminalPurchase{
		claim: in, installmentID: installmentID, attemptID: attemptID,
		intentID: uuid.NewString(), sessionID: uuid.NewString(), invoiceID: uuid.NewString(), amountMinor: amountMinor,
	}
	if fx.upfront {
		require.False(t, failed, "initial-result fixture must not have a pre-recorded outcome")
		require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
			attemptQ := paymentattemptrp.New().Tx(tx)
			paymentURL := "https://checkout.test/payment"
			expiresAt := now.Add(30 * time.Second)
			_, err := attemptQ.MarkSubmitted(ctx, attemptID, purchase.intentID, purchase.sessionID, &paymentURL, &expiresAt, now, now)
			if err != nil {
				return err
			}

			contractQ := contractrp.New().Tx(tx)
			_, err = contractQ.EnrichCheckoutPaymentSessionIfAbsent(ctx, in.ContractID, &purchase.invoiceID,
				&purchase.intentID, nil, &purchase.sessionID, &paymentURL, &expiresAt, nil, now)
			return err
		}))
	}

	return purchase
}

func (fx *pointTerminalRecoveryFixture) requireCanceled(t *testing.T, purchase pointTerminalPurchase) {
	t.Helper()

	var status string
	require.NoError(t, fx.f.runtime.Pool.QueryRow(
		fx.f.ctx,
		"SELECT status FROM contracts WHERE id=$1",
		purchase.claim.ContractID,
	).Scan(&status))
	require.Equal(t, string(model.CanceledContractStatus), status)
	require.NoError(t, fx.f.runtime.Pool.QueryRow(
		fx.f.ctx,
		"SELECT status FROM installments WHERE id=$1",
		purchase.installmentID,
	).Scan(&status))
	require.Equal(t, "expired", status)
}

func (fx *pointTerminalRecoveryFixture) requirePending(t *testing.T, purchase pointTerminalPurchase) {
	t.Helper()

	var status string
	require.NoError(t, fx.f.runtime.Pool.QueryRow(
		fx.f.ctx,
		"SELECT status FROM contracts WHERE id=$1",
		purchase.claim.ContractID,
	).Scan(&status))
	require.Equal(t, string(model.PaymentPendingContractStatus), status)
}

// Only the authoritative external status boundary is simulated. Process, its
// durable Inbox/Outbox, all aggregate row locks and recovery use real Postgres.
type pointAuthoritativePaymentClient struct {
	fc.Client
	status  fc.GetPaymentStatusResult
	arrived chan<- struct{}
	release <-chan struct{}
}

func (c pointAuthoritativePaymentClient) GetPaymentStatus(ctx context.Context, _ fc.GetPaymentStatusInput) (fc.GetPaymentStatusResult, error) {
	if c.arrived != nil {
		select {
		case c.arrived <- struct{}{}:
		case <-ctx.Done():
			return fc.GetPaymentStatusResult{}, ctx.Err()
		}
	}

	if c.release != nil {
		select {
		case <-c.release:
		case <-ctx.Done():
			return fc.GetPaymentStatusResult{}, ctx.Err()
		}
	}

	return c.status, nil
}

func (fx *pointTerminalRecoveryFixture) paymentResult(t *testing.T, purchase pointTerminalPurchase, status fc.PaymentStatus) (*financialcorepaymentresultuc.UseCase, financialcorepaymentresultuc.ProcessInput) {
	t.Helper()
	return fx.paymentResultWithBarrier(t, purchase, status, nil, nil)
}

func (fx *pointTerminalRecoveryFixture) paymentResultWithBarrier(
	t *testing.T,
	purchase pointTerminalPurchase,
	status fc.PaymentStatus,
	arrived chan<- struct{},
	release <-chan struct{},
) (*financialcorepaymentresultuc.UseCase, financialcorepaymentresultuc.ProcessInput) {
	t.Helper()

	return fx.paymentResultAtWithBarrier(t, purchase, status, time.Now().UTC().Truncate(time.Microsecond), arrived, release)
}

func (fx *pointTerminalRecoveryFixture) paymentResultAt(t *testing.T, purchase pointTerminalPurchase, status fc.PaymentStatus, at time.Time) (*financialcorepaymentresultuc.UseCase, financialcorepaymentresultuc.ProcessInput) {
	t.Helper()

	return fx.paymentResultAtWithBarrier(t, purchase, status, at, nil, nil)
}

func (fx *pointTerminalRecoveryFixture) paymentResultAtWithBarrier(
	t *testing.T,
	purchase pointTerminalPurchase,
	status fc.PaymentStatus,
	now time.Time,
	arrived chan<- struct{},
	release <-chan struct{},
) (*financialcorepaymentresultuc.UseCase, financialcorepaymentresultuc.ProcessInput) {
	t.Helper()

	intent, session, invoice := purchase.intentID, purchase.sessionID, purchase.invoiceID
	if !fx.upfront {
		_, err := fx.f.runtime.Pool.Exec(fx.f.ctx, `UPDATE payment_attempts SET financial_payment_intent_id=$2, financial_payment_session_id=$3 WHERE id=$1`, purchase.attemptID, intent, session)
		require.NoError(t, err)
	}

	client := pointAuthoritativePaymentClient{status: fc.GetPaymentStatusResult{
		PaymentIntentID: intent, Status: status, AmountMinor: purchase.amountMinor, Currency: "IRR", CompletedAt: now,
	}, arrived: arrived, release: release}
	o, err := observer.NewFinancialCorePaymentResult(lognoop.New())
	require.NoError(t, err)
	uc, err := financialcorepaymentresultuc.New(
		fx.f.runtime,
		fx.contractUC,
		fx.recovery,
		client,
		inboxrp.New(),
		outboxrp.New(),
		paymentattemptrp.New(),
		contractrp.New(),
		installmentrp.New(),
		installmentchargerp.New(),
		creditaccountrp.New(),
		uuidgen.New(),
		sha256fingerprint.New(),
		"fc.payment.applications",
		"bnpl.audit.events.v1",
		adapterclock.NewSystem(time.UTC, time.UTC),
		0,
		metricsnoop.New(),
		o,
	)
	require.NoError(t, err)
	uc.WithCollectionsCoordination(customerprofilerp.New(), nil)
	return uc, financialcorepaymentresultuc.ProcessInput{
		EventID: uuid.NewString(), EventType: "financial_core.payment_result.v1", EventVersion: "1", SourceService: "financial-core",
		RawPayload: []byte(`{}`), PaymentPurpose: model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		PaymentIntentID: intent, PaymentSessionID: session, InvoiceID: invoice,
		EventOccurredAt: now, SourceType: "bnpl_contract", SourceID: purchase.claim.ContractID.String(),
	}
}

func (fx *pointTerminalRecoveryFixture) requireLateSuccessEvidence(t *testing.T, purchase pointTerminalPurchase, eventID string, paidAt time.Time) {
	t.Helper()
	var state string
	var recorded, applied *time.Time
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT state, financial_paid_at, applied_at FROM payment_attempts WHERE id=$1`, purchase.attemptID).Scan(&state, &recorded, &applied))
	require.Equal(t, "failed", state)
	require.NotNil(t, recorded)
	require.True(t, paidAt.Equal(*recorded))
	require.Nil(t, applied)
	var inboxStatus string
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT status FROM integration_inbox WHERE event_id=$1`, eventID).Scan(&inboxStatus))
	require.Equal(t, "reconciliation_required", inboxStatus)
	var count int
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM payment_attempts WHERE contract_id=$1`, purchase.claim.ContractID).Scan(&count))
	require.Equal(t, 1, count)
}

func TestPostgreSQLPointLateSuccessBlocksTerminalRecovery(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	purchase := fx.seedFailedPurchase(t, "late-success-before-recovery")
	uc, input := fx.paymentResult(t, purchase, fc.SucceededPaymentStatus)
	out, err := uc.Process(fx.f.ctx, input)
	require.NoError(t, err)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultReconciliationRequired, out.Result)
	fx.requireLateSuccessEvidence(t, purchase, input.EventID, input.EventOccurredAt)
	recovered, err := fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
	require.NoError(t, err)
	require.Zero(t, recovered)
	fx.requirePending(t, purchase)
	require.Error(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		return fx.recovery.ApplyPointUpfrontPaymentTerminalFailure(ctx, tx, purchase.claim.ContractID, time.Now().UTC())
	}))
}

func TestPostgreSQLPointLateSuccessAfterCancellationPreservesEvidence(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	purchase := fx.seedFailedPurchase(t, "late-success-after-recovery")
	uc, input := fx.paymentResult(t, purchase, fc.SucceededPaymentStatus)
	fx.useExpiredRecoveryClock(t, 25)
	recovered, err := fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, recovered)
	out, err := uc.Process(fx.f.ctx, input)
	require.NoError(t, err)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultReconciliationRequired, out.Result)
	fx.requireLateSuccessEvidence(t, purchase, input.EventID, input.EventOccurredAt)
	fx.requireCanceled(t, purchase)
}

func TestPostgreSQLPointTerminalRecoveryRacesAuthoritativeSuccess(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	purchase := fx.seedFailedPurchase(t, "success-recovery-race")
	uc, input := fx.paymentResult(t, purchase, fc.SucceededPaymentStatus)
	fx.useExpiredRecoveryClock(t, 25)
	start := make(chan struct{})
	successResult := make(chan error, 1)
	recoveryResult := make(chan error, 1)
	go func() {
		<-start
		_, err := uc.Process(fx.f.ctx, input)
		successResult <- err
	}()
	go func() {
		<-start
		_, err := fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
		recoveryResult <- err
	}()
	close(start)
	require.NoError(t, <-successResult)
	// The recovery may have selected the candidate before success persisted.
	// In that ordering a conflict is expected, but no unrelated error is.
	if err := <-recoveryResult; err != nil {
		require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	}
	fx.requireLateSuccessEvidence(t, purchase, input.EventID, input.EventOccurredAt)
	recovered, err := fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
	require.NoError(t, err)
	require.Zero(t, recovered)
}

func TestPostgreSQLPointDuplicateTerminalEventsAreIdempotent(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	purchase := fx.seedFailedPurchase(t, "duplicate-terminal-failure")
	uc, input := fx.paymentResult(t, purchase, fc.FailedPaymentStatus)
	start := make(chan struct{})
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, err := uc.Process(fx.f.ctx, input)
			errs <- err
		}()
	}
	close(start)
	for range 2 {
		require.NoError(t, <-errs)
	}
	fx.requireRetryOpen(t, purchase)
	var count int
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM integration_inbox WHERE event_id=$1`, input.EventID).Scan(&count))
	require.Equal(t, 1, count)
}

func TestPostgreSQLPointTerminalRecoveryUnknownOutcome(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	purchase := fx.seedFailedPurchase(t, "unknown-terminal-outcome")
	_, err := fx.f.runtime.Pool.Exec(fx.f.ctx, `UPDATE payment_attempts SET financial_outcome_resolved=false WHERE id=$1`, purchase.attemptID)
	require.NoError(t, err)
	recovered, err := fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
	require.NoError(t, err)
	require.Zero(t, recovered)
	fx.requirePending(t, purchase)
	require.Error(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		return fx.recovery.ApplyPointUpfrontPaymentTerminalFailure(ctx, tx, purchase.claim.ContractID, time.Now().UTC())
	}))
}

func TestPostgreSQLPointTerminalConcurrentFailureAndSuccess(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	purchase := fx.seedFailedPurchase(t, "failure-success-race")
	success, successful := fx.paymentResult(t, purchase, fc.SucceededPaymentStatus)
	failure, failed := fx.paymentResult(t, purchase, fc.FailedPaymentStatus)
	start := make(chan struct{})
	successErr := make(chan error, 1)
	failureErr := make(chan error, 1)
	go func() {
		<-start
		_, err := success.Process(fx.f.ctx, successful)
		successErr <- err
	}()
	go func() {
		<-start
		_, err := failure.Process(fx.f.ctx, failed)
		failureErr <- err
	}()
	close(start)
	require.NoError(t, <-successErr)
	require.NoError(t, <-failureErr)
	fx.requireLateSuccessEvidence(t, purchase, successful.EventID, successful.EventOccurredAt)
	recovered, err := fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
	require.NoError(t, err)
	require.Zero(t, recovered)
}

func TestPostgreSQLPointTerminalRecoveryAllowsNextOwnerPurchase(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	first := fx.seedFailedPurchase(t, "previous-purchase")
	fx.useExpiredRecoveryClock(t, 25)
	var accountID uuid.UUID
	var ownerID model.CreditOwnerID
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, "SELECT credit_account_id, credit_owner_id FROM contracts WHERE id=$1", first.claim.ContractID).Scan(&accountID, &ownerID))
	recovered, err := fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
	require.NoError(t, err)
	require.Equal(t, 1, recovered)
	fx.requireCanceled(t, first)
	second := fx.seedPurchase(t, "next-owner-purchase", first.claim.Source.CustomerID, first.claim.BuyerSubjectID, accountID, false)
	require.NotEqual(t, first.claim.ContractID, second.claim.ContractID)
	var nextOwner model.CreditOwnerID
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, "SELECT credit_owner_id FROM contracts WHERE id=$1", second.claim.ContractID).Scan(&nextOwner))
	require.Equal(t, ownerID, nextOwner)
	fx.requirePending(t, second)
	require.Error(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		return fx.recovery.ApplyPointUpfrontPaymentTerminalFailure(ctx, tx, second.claim.ContractID, time.Now().UTC())
	}))
	recovered, err = fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
	require.NoError(t, err)
	require.Zero(t, recovered)
}

func TestPostgreSQLPointTerminalRecoveryPreservesFinancialBinding(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	purchase := fx.seedFailedPurchase(t, "terminal-financial-binding")
	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		_, err := contractrp.New().Tx(tx).BindReceivableIfAbsent(ctx, purchase.claim.ContractID, "financial-test-receivable-"+uuid.NewString(), time.Now().UTC())
		return err
	}))
	recovered, err := fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(fx.f.ctx)
	require.NoError(t, err)
	require.Zero(t, recovered)
	fx.requirePending(t, purchase)
	require.Error(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		return fx.recovery.ApplyPointUpfrontPaymentTerminalFailure(ctx, tx, purchase.claim.ContractID, time.Now().UTC())
	}))
}

// The payment-result and entitlement paths use the production Contract use case,
// repositories and durable execution store. FC is the only financial authority
// simulated here; unrelated origination/cancellation collaborators are strict
// test doubles. Activation uses a real pinned zero-fee commercial quote.
type pointPaymentEntitlementClient struct {
	fc.Client
	calls        atomic.Int64
	recognitions sync.Map
	arrived      chan<- struct{}
	release      <-chan struct{}
}

func (c *pointPaymentEntitlementClient) RecordMerchantEntitlement(ctx context.Context, input fc.RecordMerchantEntitlementInput) (fc.RecordMerchantEntitlementResult, error) {
	c.calls.Add(1)
	if c.arrived != nil {
		select {
		case c.arrived <- struct{}{}:
		case <-ctx.Done():
			return fc.RecordMerchantEntitlementResult{}, ctx.Err()
		}
	}

	if c.release != nil {
		select {
		case <-c.release:
		case <-ctx.Done():
			return fc.RecordMerchantEntitlementResult{}, ctx.Err()
		}
	}

	recognizedAt, reused := c.recognitions.LoadOrStore(input.SourceID, time.Now().UTC().Truncate(time.Microsecond))
	return fc.RecordMerchantEntitlementResult{
		MerchantEntitlementID:  model.ExternalMerchantEntitlementID(uuid.NewSHA1(uuid.NameSpaceOID, []byte(input.SourceID))),
		RecognizedAt:           recognizedAt.(time.Time),
		ReusedIdempotentResult: reused,
	}, nil
}

func newPointPaymentContractUseCase(t *testing.T, f *securityFixture, fcClient fc.Client) *contractuc.UseCase {
	t.Helper()

	clk := adapterclock.NewSystem(time.UTC, time.UTC)
	profiles := customerprofilerp.New()
	contracts := contractrp.New()
	accounts := creditaccountrp.New()
	allocations := checkoutdecisionallocationrp.New()
	cancelClient := coremock.NewContractCancellationClient(t)
	registry, err := dynamicpolicy.NewRegistry(merchantcommission.Family(), settlementpolicy.Family())
	require.NoError(t, err)
	managed, err := policymanagementuc.NewRuntime(
		managedpolicyrp.New(),
		registry,
		clk,
		allocations,
		financingplanrp.New(),
	)
	require.NoError(t, err)
	planner, err := merchantsettlementuc.New(
		f.runtime,
		merchantcommissionrp.New(),
		merchantsettlementplanrp.New(),
		merchantsettlementinstallmentrp.New(),
		merchantsettlementadjustmentrp.New(),
		contracts,
		merchantprofilerp.New(),
		allocations,
		agreementrp.New(),
		managed,
		managed,
		managed,
		coremock.NewMerchantSettlementClient(t),
		coremock.NewMerchantSettlementRecoveryStatusClient(t),
		clk,
		lognoop.New(),
		merchantsettlementuc.Settings{BatchSize: 25, ClaimLease: time.Minute, ClaimOwner: "initial-payment-test"},
	)
	require.NoError(t, err)
	sagaDefinition, err := contractuc.NewCancellationSagaDefinition(
		f.runtime,
		contracts,
		accounts,
		cancelClient,
		clk,
		time.Second,
		time.Minute,
		planner,
		profiles,
		financialcommandexecutionrp.New(), installmentrp.New(), installmentchargerp.New(),
	)
	require.NoError(t, err)
	policies, err := checkoutcatalog.NewRegistry()
	require.NoError(t, err)
	admission := contractucmock.NewMerchantAdmission(t)
	admission.EXPECT().Validate().Return(nil).Once()
	linkGuard, err := merchantadmission.NewPaymentLinkGuard(
		merchantpaymentlinkrp.New(),
		merchantoutletrp.New(),
		merchantreferenceversionrp.New(),
		coremock.NewMerchantReferenceClient(t),
		clk,
	)
	require.NoError(t, err)
	o, err := observer.NewContract(lognoop.New())
	require.NoError(t, err)
	uc, err := contractuc.New(
		f.runtime,
		profiles,
		coremock.NewCustomerSubjectResolver(t),
		merchantprofilerp.New(),
		accounts,
		decisionrp.New(),
		contracts,
		allocations,
		policies,
		installmentrp.New(),
		installmentchargerp.New(),
		paymentattemptrp.New(),
		fcClient,
		cancelClient,
		outboxrp.New(),
		checkoutsessionrp.New(),
		clk,
		"bnpl.audit.events.v1",
		"notification.commands",
		uuidgen.New(),
		"https://checkout.test/return",
		"",
		0,
		25,
		contractuc.CancellationSagaSettings{RetryBaseDelay: time.Second, RetryMaxDelay: time.Minute},
		sagarp.New(),
		coremock.NewExecutor(t),
		sagaDefinition,
		coremock.NewOriginationJurisdictions(t),
		lognoop.New(),
		metricsnoop.New(),
		false,
		coremock.NewContractNewCreditUsageGuard(t),
		o,
		managed,
		admission,
		linkGuard,
		planner,
		coremock.NewHostedCheckoutSync(t),
		financialcommandexecutionrp.New(),
	)
	require.NoError(t, err)
	return uc
}

func (fx *pointTerminalRecoveryFixture) requireInitialUpfrontPurchase(t *testing.T, purchase pointTerminalPurchase) {
	t.Helper()

	fx.requirePending(t, purchase)
	var state string
	var resolved bool
	var paid, applied *time.Time
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `
		SELECT state,financial_outcome_resolved,financial_paid_at,applied_at FROM payment_attempts WHERE id=$1`,
		purchase.attemptID,
	).Scan(&state, &resolved, &paid, &applied))
	require.Equal(t, "submitted", state)
	require.False(t, resolved)
	require.Nil(t, paid)
	require.Nil(t, applied)
	var confirmations, offered int
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM point_checkout_financial_confirmations WHERE contract_id=$1`, purchase.claim.ContractID).Scan(&confirmations))
	require.Equal(t, 1, confirmations)
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM installments WHERE contract_id=$1 AND status='offered'`, purchase.claim.ContractID).Scan(&offered))
	require.Equal(t, 4, offered)
	var entitlement *uuid.UUID
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT financial_merchant_entitlement_id FROM contracts WHERE id=$1`, purchase.claim.ContractID).Scan(&entitlement))
	require.Nil(t, entitlement)
}

func (fx *pointTerminalRecoveryFixture) requireInitialRaceSuccess(t *testing.T, purchase pointTerminalPurchase, paidAt time.Time) {
	t.Helper()

	var status, attemptState string
	var exposure int64
	var entitlement *uuid.UUID
	var recorded, applied *time.Time
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `
		SELECT c.status,a.exposure_amount_minor,c.financial_merchant_entitlement_id,p.state,p.financial_paid_at,p.applied_at
		FROM contracts c JOIN credit_accounts a ON a.id=c.credit_account_id
		JOIN payment_attempts p ON p.contract_id=c.id WHERE c.id=$1`, purchase.claim.ContractID,
	).Scan(&status, &exposure, &entitlement, &attemptState, &recorded, &applied))
	require.Equal(t, "active", status)
	require.Equal(t, int64(3_750_000), exposure)
	require.NotNil(t, entitlement)
	require.Equal(t, uuid.NewSHA1(uuid.NameSpaceOID, []byte(purchase.claim.ContractID.String())), *entitlement)
	require.Equal(t, "succeeded", attemptState)
	require.NotNil(t, recorded)
	require.True(t, paidAt.Equal(*recorded))
	require.NotNil(t, applied)
	var journal, paid, scheduled, attempts, commands int
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM credit_transactions WHERE reference_id=$1 AND type='exposure_increased'`, purchase.claim.ContractID).Scan(&journal))
	require.Equal(t, 1, journal)
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FILTER(WHERE status='paid'), count(*) FILTER(WHERE status='scheduled') FROM installments WHERE contract_id=$1`, purchase.claim.ContractID).Scan(&paid, &scheduled))
	require.Equal(t, 1, paid)
	require.Equal(t, 3, scheduled)
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM payment_attempts WHERE contract_id=$1`, purchase.claim.ContractID).Scan(&attempts))
	require.Equal(t, 1, attempts)
	commandID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.merchant-entitlement.v1:"+purchase.claim.ContractID.String()))
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM financial_command_executions WHERE command_id=$1 AND status='succeeded'`, commandID).Scan(&commands))
	require.Equal(t, 1, commands)
	var commission, settlementPlan int
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM merchant_commissions WHERE contract_id=$1`, purchase.claim.ContractID).Scan(&commission))
	require.Equal(t, 1, commission)
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM merchant_settlement_plans WHERE contract_id=$1`, purchase.claim.ContractID).Scan(&settlementPlan))
	require.Equal(t, 1, settlementPlan)
	require.Equal(t, int64(1), fx.entitlement.calls.Load())
}

func (fx *pointTerminalRecoveryFixture) requireInitialRaceFailure(t *testing.T, purchase pointTerminalPurchase, terminated ...bool) {
	t.Helper()

	isTerminal := len(terminated) > 0 && terminated[0]
	if isTerminal {
		fx.requireCanceled(t, purchase)
	} else {
		fx.requireRetryOpen(t, purchase)
	}
	var exposure int64
	var entitlement *uuid.UUID
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT a.exposure_amount_minor,c.financial_merchant_entitlement_id FROM contracts c JOIN credit_accounts a ON a.id=c.credit_account_id WHERE c.id=$1`, purchase.claim.ContractID).Scan(&exposure, &entitlement))
	require.Zero(t, exposure)
	require.Nil(t, entitlement)
	var journal, expired, attempts int
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM credit_transactions WHERE reference_id=$1`, purchase.claim.ContractID).Scan(&journal))
	require.Zero(t, journal)
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM installments WHERE contract_id=$1 AND status='expired'`, purchase.claim.ContractID).Scan(&expired))
	if isTerminal {
		require.Equal(t, 4, expired)
	} else {
		require.Zero(t, expired)
	}
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT count(*) FROM payment_attempts WHERE contract_id=$1`, purchase.claim.ContractID).Scan(&attempts))
	require.Equal(t, 1, attempts)
	require.Zero(t, fx.entitlement.calls.Load())
}

func TestPostgreSQLPointInitialPaymentSuccessFailureRace(t *testing.T) {
	for _, order := range []string{"success_first", "failure_first", "simultaneous"} {
		t.Run(order, func(t *testing.T) {
			fx := newPointTerminalRecoveryFixtureWithPlan(t, 25, true)
			purchase := fx.seedNewCustomerPurchase(t, "initial-payment-race", false)
			fx.requireInitialUpfrontPurchase(t, purchase)
			ctx, cancel := context.WithTimeout(fx.f.ctx, 20*time.Second)
			defer cancel()
			arrived := make(chan struct{}, 2)
			succeedGate, failGate := make(chan struct{}), make(chan struct{})
			success, successful := fx.paymentResultWithBarrier(t, purchase, fc.SucceededPaymentStatus, arrived, succeedGate)
			failure, failed := fx.paymentResultWithBarrier(t, purchase, fc.FailedPaymentStatus, arrived, failGate)
			type outcome struct {
				output financialcorepaymentresultuc.ProcessOutput
				err    error
			}
			successResult, failureResult := make(chan outcome, 1), make(chan outcome, 1)
			go func() { out, err := success.Process(ctx, successful); successResult <- outcome{out, err} }()
			go func() { out, err := failure.Process(ctx, failed); failureResult <- outcome{out, err} }()
			for range 2 {
				select {
				case <-arrived:
				case <-ctx.Done():
					t.Fatal("payment-result workers did not both reach the external authority barrier")
				}
			}
			var successOut, failureOut outcome
			switch order {
			case "success_first":
				close(succeedGate)
				successOut = <-successResult
				close(failGate)
				failureOut = <-failureResult
			case "failure_first":
				close(failGate)
				failureOut = <-failureResult
				close(succeedGate)
				successOut = <-successResult
			default:
				close(succeedGate)
				close(failGate)
				successOut = <-successResult
				failureOut = <-failureResult
			}
			require.NoError(t, successOut.err)
			require.NoError(t, failureOut.err)
			if order == "success_first" {
				require.Equal(t, financialcorepaymentresultuc.ProcessResultPaymentApplied, successOut.output.Result)
			}
			if order == "failure_first" {
				require.Equal(t, financialcorepaymentresultuc.ProcessResultFailureRecorded, failureOut.output.Result)
			}
			if successOut.output.Result == financialcorepaymentresultuc.ProcessResultPaymentApplied {
				fx.requireInitialRaceSuccess(t, purchase, successful.EventOccurredAt)
				require.Equal(t, financialcorepaymentresultuc.ProcessResultReconciliationRequired, failureOut.output.Result)
				fx.requireReconciliationInbox(t, failed.EventID)
				var acknowledgments int
				require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `
					SELECT count(*) FROM integration_outbox WHERE event_type='bnpl.payment_application_result.v1' AND payload->>'causation_event_id'=$1`,
					failed.EventID,
				).Scan(&acknowledgments))
				require.Zero(t, acknowledgments, "failure is not a successful-payment application acknowledgement")
				// A different notification for the same authoritative success must
				// not cause another entitlement call or another journal entry.
				successful.EventID = uuid.NewString()
				out, err := success.Process(ctx, successful)
				require.NoError(t, err)
				require.Equal(t, financialcorepaymentresultuc.ProcessResultAlreadyApplied, out.Result)
				fx.requireInitialRaceSuccess(t, purchase, successful.EventOccurredAt)
			} else {
				require.Equal(t, financialcorepaymentresultuc.ProcessResultReconciliationRequired, successOut.output.Result)
				fx.requireInitialRaceFailure(t, purchase)
				fx.requireLateSuccessEvidence(t, purchase, successful.EventID, successful.EventOccurredAt)
				failed.EventID = uuid.NewString()
				out, err := failure.Process(ctx, failed)
				require.NoError(t, err)
				require.Equal(t, financialcorepaymentresultuc.ProcessResultReconciliationRequired, out.Result)
				fx.requireReconciliationInbox(t, failed.EventID)
				fx.requireInitialRaceFailure(t, purchase)
			}
			recovered, err := fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(ctx)
			require.NoError(t, err)
			require.Zero(t, recovered)
		})
	}
}

func (fx *pointTerminalRecoveryFixture) requireReconciliationInbox(t *testing.T, eventID string) {
	t.Helper()

	var status string
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT status FROM integration_inbox WHERE event_id=$1`, eventID).Scan(&status))
	require.Equal(t, "reconciliation_required", status)
	var audits int
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `
		SELECT count(*) FROM integration_outbox WHERE payload #>> '{data,metadata,financial_core_event_id}'=$1
		AND payload #>> '{data,metadata,process_result}'='reconciliation_required'`,
		eventID,
	).Scan(&audits))
	require.Equal(t, 1, audits)
}

func TestPostgreSQLPointInitialRecoveryAndInFlightEntitlement(t *testing.T) {
	fx := newPointTerminalRecoveryFixtureWithPlan(t, 25, true)
	purchase := fx.seedNewCustomerPurchase(t, "initial-entitlement-in-flight", false)
	fx.requireInitialUpfrontPurchase(t, purchase)
	ctx, cancel := context.WithTimeout(fx.f.ctx, 20*time.Second)
	defer cancel()
	lookupArrived, lookupRelease := make(chan struct{}, 2), make(chan struct{})
	entitlementArrived, entitlementRelease := make(chan struct{}, 1), make(chan struct{})
	fx.entitlement.arrived = entitlementArrived
	fx.entitlement.release = entitlementRelease
	success, input := fx.paymentResultWithBarrier(t, purchase, fc.SucceededPaymentStatus, lookupArrived, lookupRelease)
	done := make(chan error, 1)
	go func() { _, err := success.Process(ctx, input); done <- err }()
	select {
	case <-lookupArrived:
	case <-ctx.Done():
		t.Fatal("authoritative success lookup not reached")
	}
	// Recovery starts while the original attempt is still submitted and no
	// result is known locally. It cannot infer an unsuccessful payment.
	recovered, err := fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(ctx)
	require.NoError(t, err)
	require.Zero(t, recovered)
	fx.requirePending(t, purchase)
	close(lookupRelease)
	select {
	case <-entitlementArrived:
	case err := <-done:
		t.Fatalf("success never reached entitlement dispatch: %v", err)
	case <-ctx.Done():
		t.Fatal("entitlement dispatch not reached")
	}
	// The successful payment is committed but entitlement is still blocked at
	// the external boundary, outside any database transaction.
	recovered, err = fx.recovery.RecoverConfirmedPointTerminalUpfrontFailures(ctx)
	require.NoError(t, err)
	require.Zero(t, recovered)
	var contractStatus, commandStatus string
	commandID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("bnpl.merchant-entitlement.v1:"+purchase.claim.ContractID.String()))
	require.NoError(t, fx.f.runtime.Pool.QueryRow(ctx, `SELECT status FROM contracts WHERE id=$1`, purchase.claim.ContractID).Scan(&contractStatus))
	require.Equal(t, "active", contractStatus)
	require.NoError(t, fx.f.runtime.Pool.QueryRow(ctx, `SELECT status FROM financial_command_executions WHERE command_id=$1`, commandID).Scan(&commandStatus))
	require.Equal(t, "dispatching", commandStatus)
	duplicate := input
	duplicate.EventID = uuid.NewString()
	_, err = success.Process(ctx, duplicate)
	require.ErrorIs(t, err, commandreceipt.ErrExecutionInProgress)
	require.Equal(t, int64(1), fx.entitlement.calls.Load())
	close(entitlementRelease)
	require.NoError(t, <-done)
	_, err = success.Process(ctx, duplicate)
	require.NoError(t, err)
	fx.requireInitialRaceSuccess(t, purchase, input.EventOccurredAt)
}

func TestPostgreSQLPointInitialFailureNextPurchaseAndLateSuccess(t *testing.T) {
	fx := newPointTerminalRecoveryFixtureWithPlan(t, 25, true)
	first := fx.seedNewCustomerPurchase(t, "initial-failure-old-purchase", false)
	fx.requireInitialUpfrontPurchase(t, first)
	failure, input := fx.paymentResult(t, first, fc.FailedPaymentStatus)
	out, err := failure.Process(fx.f.ctx, input)
	require.NoError(t, err)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultFailureRecorded, out.Result)
	fx.requireInitialRaceFailure(t, first)
	fx.cancelResolvedPointPurchase(t, first)
	var accountID uuid.UUID
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `SELECT credit_account_id FROM contracts WHERE id=$1`, first.claim.ContractID).Scan(&accountID))
	second := fx.seedPurchase(t, "initial-failure-next-purchase", first.claim.Source.CustomerID, first.claim.BuyerSubjectID, accountID, false)
	fx.requireInitialUpfrontPurchase(t, second)
	require.NotEqual(t, first.attemptID, second.attemptID)
	late, successful := fx.paymentResult(t, first, fc.SucceededPaymentStatus)
	out, err = late.Process(fx.f.ctx, successful)
	require.NoError(t, err)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultReconciliationRequired, out.Result)
	fx.requireLateSuccessEvidence(t, first, successful.EventID, successful.EventOccurredAt)
	fx.requireInitialRaceFailure(t, first, true)
	fx.requireInitialUpfrontPurchase(t, second)
}

func TestPostgreSQLPointInitialSuccessContradictoryPaidAt(t *testing.T) {
	fx := newPointTerminalRecoveryFixtureWithPlan(t, 25, true)
	purchase := fx.seedNewCustomerPurchase(t, "initial-conflicting-paid-at", false)
	fx.requireInitialUpfrontPurchase(t, purchase)
	success, input := fx.paymentResult(t, purchase, fc.SucceededPaymentStatus)
	out, err := success.Process(fx.f.ctx, input)
	require.NoError(t, err)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultPaymentApplied, out.Result)
	fx.requireInitialRaceSuccess(t, purchase, input.EventOccurredAt)
	// Create a distinct authoritative status observation with a timestamp that
	// differs at database precision. The original amount and identity match.
	other, conflicting := fx.paymentResultAt(t, purchase, fc.SucceededPaymentStatus, input.EventOccurredAt.Add(time.Microsecond))
	out, err = other.Process(fx.f.ctx, conflicting)
	require.NoError(t, err)
	require.Equal(t, financialcorepaymentresultuc.ProcessResultReconciliationRequired, out.Result)
	fx.requireReconciliationInbox(t, conflicting.EventID)
	fx.requireInitialRaceSuccess(t, purchase, input.EventOccurredAt)
}

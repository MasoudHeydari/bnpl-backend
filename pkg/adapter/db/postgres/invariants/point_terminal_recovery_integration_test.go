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

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/inboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/outboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/observer"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	fc "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
)

var pointTerminalNationalSeq atomic.Uint64

type pointTerminalRecoveryFixture struct {
	f           *securityFixture
	withTx      func(repo.TxHandler) error
	recovery    *checkoutsessionuc.UseCase
	publication model.PublishedMerchantPointPaymentLink
	proof       model.PointActivationEvidence
	scope       model.MerchantPointPaymentLinkScope
}

type pointTerminalPurchase struct {
	claim         model.PointCheckoutFinancialConfirmation
	installmentID model.InstallmentID
	attemptID     model.PaymentAttemptID
}

func TestPostgreSQLApplyPointUpfrontPaymentTerminalFailureCancelsPendingContract(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	purchase := fx.seedFailedPurchase(t, "apply-terminal")

	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		return fx.recovery.ApplyPointUpfrontPaymentTerminalFailure(ctx, tx, purchase.claim.ContractID, time.Now().UTC())
	}))

	fx.requireCanceled(t, purchase)
}

func TestPostgreSQLRecoverConfirmedPointTerminalUpfrontFailuresCancelsPendingContract(t *testing.T) {
	fx := newPointTerminalRecoveryFixture(t, 25)
	purchase := fx.seedFailedPurchase(t, "recover-terminal")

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

	f := newSecurityFixture(t)
	f.init(t)
	require.NoError(t, VerifyRuntime(f.ctx, f.runtime))

	owner := insertAcceptancePointProfile(t, f)
	masterID := insertPointActivationMaster(t, f, owner)
	testPointAnnexIssuanceEvidence(t, f, owner, masterID)

	var (
		pointID model.MerchantAcceptancePointID
		signer  model.SubjectID
		proof   model.PointActivationEvidence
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
		&proof.PlanVersionID,
		&proof.Master.ID,
		&proof.Master.TemplateID,
		&proof.Master.TemplateVersion,
		&proof.Master.DocumentSHA256,
		&proof.MasterConsentCommandID,
		&proof.Annex.ID,
		&proof.Annex.TemplateID,
		&proof.Annex.TemplateVersion,
		&proof.Annex.DocumentSHA256,
		&proof.AnnexConsentCommandID,
	)
	require.NoError(t, err)

	policiesAt := time.Now().UTC().Truncate(time.Microsecond)
	proof.CommissionPolicy = insertActivationPointPolicy(t, f, pointID, "merchant_commission", policiesAt)
	proof.SettlementPolicy = insertActivationPointPolicy(t, f, pointID, "merchant_settlement", policiesAt)
	proof.ApprovalRevision = 1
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
		return q.RecordTransition(ctx, ev)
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

	return &pointTerminalRecoveryFixture{
		f:           f,
		withTx:      withTx,
		recovery:    recovery,
		publication: publication,
		proof:       proof,
		scope:       scope,
	}
}

func (fx *pointTerminalRecoveryFixture) seedFailedPurchase(t *testing.T, key string) pointTerminalPurchase {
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

	return fx.seedPurchase(t, key, customer, subject, uuid.Nil, true)
}

func (fx *pointTerminalRecoveryFixture) seedPurchase(t *testing.T, key string, customer model.CustomerID, subject model.ExternalSubjectID, accountID uuid.UUID, failed bool) pointTerminalPurchase {
	t.Helper()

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
		seedPointFinancialCommitment(t, fx.f, in, fx.proof, fx.withTx)
	} else {
		seedPointFinancialCommitmentWithAccount(t, fx.f, in, fx.proof, fx.withTx, accountID)
	}
	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		_, claimErr := checkoutsessionrp.New().ClaimPointFinancialConfirmation(ctx, tx, in)
		return claimErr
	}))

	installmentID := model.InstallmentID(uuid.New())
	attemptID := model.PaymentAttemptID(uuid.New())
	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		_, insertErr := tx.Exec(ctx, `
			INSERT INTO installments (
				id, decision_id, contract_id, customer_id, merchant_profile_id, installment_order, currency,
				principal_amount_minor, total_amount_minor, due_at, status, collections_policy_id,
				collections_policy_version, collections_default_after_days
			) SELECT $1,decision_id,id,customer_id,merchant_profile_id,1,'IRR',100,100,now(),'offered',
				'collections_default','v3',90 FROM contracts WHERE id=$2`,
			installmentID,
			in.ContractID,
		)
		if insertErr != nil {
			return insertErr
		}

		_, insertErr = tx.Exec(ctx, `
			INSERT INTO payment_attempts (
				id,contract_id,installment_id,amount_minor,currency,purpose,success_return_url,failure_return_url,
				cancel_return_url,state,channel,idempotency_key,request_fingerprint
			) VALUES($1,$2,$3,100,'IRR','checkout_first_installment',
				'https://checkout.test','https://checkout.test','https://checkout.test','created','gateway',
				$4,'sha256:' || repeat('b',64))`,
			attemptID,
			in.ContractID,
			installmentID,
			key,
		)
		if insertErr != nil {
			return insertErr
		}

		_, insertErr = tx.Exec(ctx, `
			INSERT INTO payment_attempt_items(payment_attempt_id,item_type,source_id,amount_minor,effect)
			VALUES($1,'principal',$2,100,'debit')`,
			attemptID,
			installmentID,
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
	return pointTerminalPurchase{claim: in, installmentID: installmentID, attemptID: attemptID}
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
	status fc.GetPaymentStatusResult
}

func (c pointAuthoritativePaymentClient) GetPaymentStatus(context.Context, fc.GetPaymentStatusInput) (fc.GetPaymentStatusResult, error) {
	return c.status, nil
}

func (fx *pointTerminalRecoveryFixture) paymentResult(t *testing.T, purchase pointTerminalPurchase, status fc.PaymentStatus) (*financialcorepaymentresultuc.UseCase, financialcorepaymentresultuc.ProcessInput) {
	t.Helper()
	intent := "point-intent-" + purchase.attemptID.String()
	session := "point-session-" + purchase.attemptID.String()
	invoice := "point-invoice-" + purchase.attemptID.String()
	_, err := fx.f.runtime.Pool.Exec(fx.f.ctx, `UPDATE payment_attempts SET financial_payment_intent_id=$2, financial_payment_session_id=$3 WHERE id=$1`, purchase.attemptID, intent, session)
	require.NoError(t, err)
	now := time.Now().UTC().Truncate(time.Microsecond)
	client := pointAuthoritativePaymentClient{status: fc.GetPaymentStatusResult{
		PaymentIntentID: intent, Status: status, AmountMinor: 100, Currency: "IRR", CompletedAt: now,
	}}
	o, err := observer.NewFinancialCorePaymentResult(lognoop.New())
	require.NoError(t, err)
	uc, err := financialcorepaymentresultuc.New(
		fx.f.runtime,
		&contractuc.UseCase{},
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
	fx.requireCanceled(t, purchase)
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

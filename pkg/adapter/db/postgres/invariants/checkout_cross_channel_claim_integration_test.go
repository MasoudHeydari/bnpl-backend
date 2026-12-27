//go:build development && integration

package invariants

import (
	"context"
	"crypto/rand"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
)

// A database invariant test, intentionally independent of HTTP. Valid source
// associations and decisions are seeded; the production repository performs
// the financial admission. The Point uses its actual published preparation,
// contract attachment and immutable confirmation writer.
type crossChannelSource string

const (
	crossChannelPOS    crossChannelSource = "pos"
	crossChannelOnline crossChannelSource = "website"
	crossChannelLink   crossChannelSource = "outlet_payment_link"
	crossChannelPoint  crossChannelSource = "point_payment_link"
)

type crossChannelMerchant struct {
	profile model.MerchantProfileID
	online  model.MerchantOutletID
	pos     model.MerchantOutletID
	webTerm model.MerchantTerminalID
	posTerm model.MerchantTerminalID
	link    model.MerchantPaymentLinkID
}

type crossChannelCustomer struct {
	id      model.CustomerID
	subject model.ExternalSubjectID
}

type crossChannelAdmission struct {
	session model.CheckoutSessionID
	attempt model.ConfirmationAttemptID
	source  crossChannelSource
	run     repo.TxHandler
}

func newCrossChannelMerchant(t *testing.T, f *securityFixture) crossChannelMerchant {
	t.Helper()

	merchant := insertAcceptancePointProfile(t, f)
	out := crossChannelMerchant{
		profile: merchant.ID, online: model.MerchantOutletID(uuid.New()), pos: model.MerchantOutletID(uuid.New()),
		webTerm: model.MerchantTerminalID(uuid.New()), posTerm: model.MerchantTerminalID(uuid.New()),
		link: model.MerchantPaymentLinkID(uuid.New()),
	}
	externalOnline := model.ExternalOutletID(uuid.New())
	_, err := f.admin.Exec(f.ctx, `
		INSERT INTO bnpl.merchant_outlets(id,merchant_profile_id,external_merchant_id,external_outlet_id,status,presences,jurisdiction)
		VALUES($1,$2,$3,$4,'active','["VIRTUAL"]','IR'),($5,$2,$3,$6,'active','["PHYSICAL"]','IR')`,
		out.online, out.profile, merchant.ExternalMerchantID, externalOnline, out.pos, uuid.New())
	require.NoError(t, err)

	_, err = f.admin.Exec(f.ctx, `
		INSERT INTO bnpl.merchant_terminals(id,merchant_outlet_id,external_merchant_id,terminal_id,channel,status)
		VALUES($1,$2,$3,11,'online','active'),($4,$5,$3,12,'pos','active')`,
		out.webTerm, out.online, merchant.ExternalMerchantID, out.posTerm, out.pos)
	require.NoError(t, err)

	_, err = f.admin.Exec(f.ctx, `
		INSERT INTO bnpl.merchant_payment_links(id,merchant_profile_id,merchant_outlet_id,external_merchant_id,
			external_outlet_id,public_token,root_link_id,version,status,valid_from)
		VALUES($1,$2,$3,$4,$5,$6,$1,1,'active',now())`,
		out.link, out.profile, out.online, merchant.ExternalMerchantID, externalOnline, uuid.NewString())
	require.NoError(t, err)

	return out
}

func newCrossChannelCustomer(t *testing.T, f *securityFixture, owner model.CreditOwnerID) crossChannelCustomer {
	t.Helper()

	customer := crossChannelCustomer{model.CustomerID(uuid.New()), model.ExternalSubjectID(uuid.New())}
	_, err := f.admin.Exec(f.ctx, `
		INSERT INTO bnpl.customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
		VALUES($1,$2,$3,$4,'IR','active')`,
		customer.id, customer.subject, uuid.New(), owner)
	require.NoError(t, err)

	return customer
}

func crossChannelEnroll(t *testing.T, f *securityFixture, owner model.CreditOwnerID, customer crossChannelCustomer, account uuid.UUID) {
	t.Helper()

	_, err := f.admin.Exec(f.ctx, `
		INSERT INTO bnpl.customer_credit_enrollments(customer_id,credit_account_id,credit_owner_id)
		VALUES($1,$2,$3)`, customer.id, account, owner)
	require.NoError(t, err)
}

func newCrossChannelOwner(t *testing.T, f *securityFixture) (model.CreditOwnerID, crossChannelCustomer, crossChannelCustomer, uuid.UUID) {
	t.Helper()

	owner := model.CreditOwnerID(uuid.New())
	nationalCode := fmt.Sprintf("8%09d", pointTerminalNationalSeq.Add(1))
	_, err := f.admin.Exec(f.ctx, "INSERT INTO bnpl.credit_owners(id,national_code) VALUES($1,$2)", owner, nationalCode)
	require.NoError(t, err)

	a := newCrossChannelCustomer(t, f, owner)
	b := newCrossChannelCustomer(t, f, owner)
	account := uuid.New()
	_, err = f.admin.Exec(f.ctx, `
		INSERT INTO bnpl.credit_accounts(id,customer_id,currency,credit_kind,status,effective_from,limit_amount_minor)
		VALUES($1,$2,'IRR','pay_in_installments','active',now(),10000000)`, account, a.id)
	require.NoError(t, err)
	crossChannelEnroll(t, f, owner, b, account)

	return owner, a, b, account
}

func prepareCrossChannelAdmission(
	t *testing.T,
	fx *pointTerminalRecoveryFixture,
	merchant crossChannelMerchant,
	source crossChannelSource,
	customer crossChannelCustomer,
	account uuid.UUID,
) crossChannelAdmission {
	t.Helper()

	if source == crossChannelPoint {
		return preparePublishedPointAdmission(t, fx, customer, account)
	}

	session := model.CheckoutSessionID(uuid.New())
	decision := model.DecisionID(uuid.New())
	attempt := model.ConfirmationAttemptID(uuid.New())
	token, err := model.GenerateCheckoutSessionToken(rand.Reader)
	require.NoError(t, err)
	outlet := merchant.online
	channel := model.OnlinePurchaseChannel
	origin := "external_partner"
	var terminal *model.MerchantTerminalID
	var link *model.MerchantPaymentLinkID
	switch source {
	case crossChannelPOS:
		outlet, channel, terminal = merchant.pos, model.POSPurchaseChannel, &merchant.posTerm

	case crossChannelOnline:
		terminal = &merchant.webTerm

	case crossChannelLink:
		origin, channel, link = "internal", model.PaymentLinkPurchaseChannel, &merchant.link
	}

	_, err = fx.f.admin.Exec(fx.f.ctx, `
		INSERT INTO bnpl.decisions(id,type,target_type,target_id,outcome,policy_id,policy_version,jurisdiction,actor_type,expires_at,decided_at)
		VALUES($1,'contract_approval','checkout_key',$2,'approved','checkout_contract_approval','v2','IR','system',now()+interval '10 minutes',now())`,
		decision, session)
	require.NoError(t, err)

	_, err = fx.f.admin.Exec(fx.f.ctx, `
		INSERT INTO bnpl.checkout_sessions(id,public_token,origin,merchant_profile_id,merchant_outlet_id,purchase_channel,
			merchant_terminal_id,merchant_payment_link_id,idempotency_key,merchant_order_id,customer_id,
			return_destination,return_url,requested_amount_minor,currency,status,expires_at,selected_credit_kind,decision_id)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'merchant','https://checkout.test/return',
			5000000,'IRR','open',now()+interval '10 minutes','pay_in_installments',$12)`,
		session, token, origin, merchant.profile, outlet, channel, terminal, link, uuid.NewString(), uuid.NewString(), customer.id, decision)
	require.NoError(t, err)

	return crossChannelAdmission{
		session: session, attempt: attempt, source: source,
		run: func(ctx context.Context, tx repo.Tx) error {
			q := checkoutsessionrp.New().Tx(tx)
			_, err := q.MarkConfirming(ctx, session, attempt, time.Now().UTC())
			return err
		},
	}
}

// Capture the real transaction handler from the shared Point fixture. Its
// decision allocation is already seeded, but contract creation/linking and
// the immutable confirmation execute only inside the competing transaction.
func preparePublishedPointAdmission(
	t *testing.T,
	fx *pointTerminalRecoveryFixture,
	customer crossChannelCustomer,
	account uuid.UUID,
) crossChannelAdmission {
	t.Helper()

	token, err := model.GenerateCheckoutSessionToken(rand.Reader)
	require.NoError(t, err)
	now := time.Now().UTC()
	preparation := repo.PointCheckoutPreparation{
		Scope: fx.scope, LinkID: fx.publication.Link.ID,
		PublishedActivationRevision: fx.publication.ActivationRevision, CustomerID: customer.id,
		CommandID: uuid.New(), AmountMinor: 5_000_000, Currency: model.IRRCurrency,
		Token: token, ReturnURL: "https://checkout.test/checkout/" + string(token),
		Now: now, ExpiresAt: now.Add(2 * time.Minute),
	}
	claim := model.PointCheckoutFinancialConfirmation{
		ActivationRevision: fx.publication.ActivationRevision,
		DecisionID:         model.DecisionID(uuid.New()), ContractID: model.ContractID(uuid.New()),
		Destination: fx.proof.SettlementDestination, CommandID: uuid.New(), BuyerSubjectID: customer.subject,
	}
	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		q := checkoutsessionrp.New().Tx(tx).(repo.CheckoutSessionPointTxQueryer)
		var err error
		claim.Source, err = q.PreparePointCheckout(ctx, preparation)
		return err
	}))

	var prepare repo.TxHandler
	seedPointFinancialCommitmentWithTerms(t, fx.f, claim, fx.proof, func(run repo.TxHandler) error {
		prepare = run
		return nil
	}, account, false, true)
	require.NotNil(t, prepare)

	return crossChannelAdmission{
		session: claim.Source.SessionID, source: crossChannelPoint,
		run: func(ctx context.Context, tx repo.Tx) error {
			if err := prepare(ctx, tx); err != nil {
				return err
			}

			_, err := checkoutsessionrp.New().ClaimPointFinancialConfirmation(ctx, tx, claim)
			return err
		},
	}
}

func requireCrossChannelClaim(
	t *testing.T,
	f *securityFixture,
	owner model.CreditOwnerID,
	expected *model.CheckoutSessionID,
) {
	t.Helper()

	rows, err := f.runtime.Pool.Query(f.ctx, `
		SELECT checkout_session_id FROM credit_owner_checkout_claims
		WHERE credit_owner_id=$1 AND released_at IS NULL`, owner)
	require.NoError(t, err)
	defer rows.Close()

	var active []model.CheckoutSessionID
	for rows.Next() {
		var session model.CheckoutSessionID
		require.NoError(t, rows.Scan(&session))
		active = append(active, session)
	}
	require.NoError(t, rows.Err())

	if expected == nil {
		require.Empty(t, active)
	} else {
		require.Equal(t, []model.CheckoutSessionID{*expected}, active)
	}
}

func runCrossChannelRace(t *testing.T, fx *pointTerminalRecoveryFixture, a, b crossChannelAdmission) (crossChannelAdmission, crossChannelAdmission) {
	t.Helper()

	// Both transactions acquire independent pooled connections before either
	// invokes its admission handler. No sleeps or timing assumptions.
	ready := make(chan struct{}, 2)
	start := make(chan struct{})
	type outcome struct {
		admission crossChannelAdmission
		err       error
	}
	results := make(chan outcome, 2)
	for _, admission := range []crossChannelAdmission{a, b} {
		go func(admission crossChannelAdmission) {
			err := fx.f.runtime.Conn(fx.f.ctx, func(ctx context.Context, conn repo.Conn) error {
				return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					ready <- struct{}{}
					select {
					case <-start:
						return admission.run(ctx, tx)
					case <-ctx.Done():
						return ctx.Err()
					}
				})
			})
			results <- outcome{admission, err}
		}(admission)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-ready:
		case <-fx.f.ctx.Done():
			close(start)
			t.Fatal("could not acquire two independent transactions")
		}
	}
	close(start)

	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	require.NoError(t, first.err)
	require.Error(t, second.err)
	require.True(t, cerr.IsCode(second.err, cerr.CodeConflict), "%v", second.err)

	return first.admission, second.admission
}

func TestPostgreSQLCrossChannelOwnerAdmissionMatrix(t *testing.T) {
	fx := newPointTerminalRecoveryFixtureWithPlan(t, 25, false, true)
	merchant := newCrossChannelMerchant(t, fx.f)
	sources := []crossChannelSource{crossChannelPOS, crossChannelOnline, crossChannelLink, crossChannelPoint}
	for _, first := range sources {
		for _, next := range sources {
			t.Run(string(first)+"/"+string(next), func(t *testing.T) {
				owner, customerA, customerB, account := newCrossChannelOwner(t, fx.f)
				a := prepareCrossChannelAdmission(t, fx, merchant, first, customerA, account)
				b := prepareCrossChannelAdmission(t, fx, merchant, next, customerB, account)

				var open int
				require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `
					SELECT count(*) FROM checkout_sessions WHERE id IN ($1,$2) AND status='open'`,
					a.session, b.session).Scan(&open))
				require.Equal(t, 2, open)
				requireCrossChannelClaim(t, fx.f, owner, nil)

				winner, loser := runCrossChannelRace(t, fx, a, b)
				requireCrossChannelClaim(t, fx.f, owner, &winner.session)
				var state string
				require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, "SELECT status FROM checkout_sessions WHERE id=$1", loser.session).Scan(&state))
				require.Equal(t, "open", state)
				var pointClaims, contracts int
				require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `
					SELECT (SELECT count(*) FROM point_checkout_financial_confirmations WHERE checkout_session_id IN ($1,$2)),
					       (SELECT count(*) FROM contracts WHERE point_checkout_session_id IN ($1,$2))`, a.session, b.session).Scan(&pointClaims, &contracts))
				if winner.source == crossChannelPoint {
					require.Equal(t, 1, pointClaims)
					require.Equal(t, 1, contracts)
				} else {
					require.Zero(t, pointClaims)
					require.Zero(t, contracts)
				}

				_, err := fx.f.runtime.Pool.Exec(fx.f.ctx, `
					UPDATE credit_owner_checkout_claims SET released_at=now()
					WHERE checkout_session_id=$1 AND released_at IS NULL`, winner.session)
				assertViolation(t, err, "23514")

				// A pre-contract non-Point confirmation can safely reopen.
				// The old attempt must not release the distinct next claim.
				if winner.source != crossChannelPoint {
					reopen := func(ctx context.Context, tx repo.Tx) error {
						q := checkoutsessionrp.New().Tx(tx)
						_, err := q.ReopenConfirmingToOpen(ctx, winner.session, winner.attempt, time.Now().UTC())
						return err
					}
					require.NoError(t, fx.withTx(reopen))
					requireCrossChannelClaim(t, fx.f, owner, nil)
					require.NoError(t, fx.withTx(loser.run))
					requireCrossChannelClaim(t, fx.f, owner, &loser.session)
					require.Error(t, fx.withTx(reopen))
					requireCrossChannelClaim(t, fx.f, owner, &loser.session)
				}
			})
		}
	}
}

func TestPostgreSQLPointClaimReleasesOnlyAfterRecognizedExposure(t *testing.T) {
	fx := newPointTerminalRecoveryFixtureWithPlan(t, 25, false, true)
	merchant := newCrossChannelMerchant(t, fx.f)
	purchase := fx.seedNewCustomerPurchase(t, "cross-channel-point-exposure", false, true)
	var owner model.CreditOwnerID
	var account uuid.UUID
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `
		SELECT credit_owner_id,credit_account_id FROM contracts WHERE id=$1`,
		purchase.claim.ContractID).Scan(&owner, &account))
	secondCustomer := newCrossChannelCustomer(t, fx.f, owner)
	crossChannelEnroll(t, fx.f, owner, secondCustomer, account)
	second := prepareCrossChannelAdmission(t, fx, merchant, crossChannelPOS, secondCustomer, account)
	requireCrossChannelClaim(t, fx.f, owner, &purchase.claim.Source.SessionID)
	require.Error(t, fx.withTx(second.run))
	requireCrossChannelClaim(t, fx.f, owner, &purchase.claim.Source.SessionID)

	ctx := trace.WithCorrelationID(trace.WithTraceID(fx.f.ctx, "point-owner-exposure"), "point-owner-exposure-correlation")
	out, err := fx.contractUC.SubmitPointCheckoutConfirmation(ctx, purchase.claim)
	require.NoError(t, err)
	require.Equal(t, model.ActiveContractStatus, out.Contract.Status)
	requireCrossChannelClaim(t, fx.f, owner, nil)
	var exposure int64
	var recognitionCount int
	require.NoError(t, fx.f.runtime.Pool.QueryRow(ctx, `
		SELECT a.exposure_amount_minor, (SELECT count(*) FROM credit_transactions
			WHERE credit_account_id=a.id AND reference_id=$2 AND type='exposure_increased')
		FROM credit_accounts a WHERE a.id=$1`, account, purchase.claim.ContractID).Scan(&exposure, &recognitionCount))
	require.EqualValues(t, 5_000_000, exposure)
	require.Equal(t, 1, recognitionCount)
	require.NoError(t, fx.withTx(second.run))
	requireCrossChannelClaim(t, fx.f, owner, &second.session)
	_, err = fx.contractUC.SubmitPointCheckoutConfirmation(ctx, purchase.claim)
	require.NoError(t, err)
	require.EqualValues(t, 1, fx.entitlement.calls.Load())
	requireCrossChannelClaim(t, fx.f, owner, &second.session)
}

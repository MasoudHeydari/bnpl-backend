//go:build development && integration

package invariants

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"
	merchantnoop "github.com/parstis/bnpl-backend/pkg/adapter/external/services/merchant/noop"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/businesspartnermembershiprp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/businesspartnerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditownerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/signingauthorityrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	storagenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/objectstorage/noop"
	pdfnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf/noop"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnermembershipuc"
)

type guaranteeFixture struct {
	*fixture
	ownerA, ownerB       model.CreditOwnerID
	memberA, memberB     model.BusinessPartnerMembershipID
	customerA, customerB model.CustomerID
	partner              model.BusinessPartnerID
	guarantee            model.AgreementID
	checker              *agreementuc.OwnerCapacityChecker
	agreements           *agreementuc.UseCase
	now                  time.Time
}

func makeGuaranteeFixture(t *testing.T, currency model.Currency, ceiling uint64) *guaranteeFixture {
	t.Helper()
	f := newFixture(t, true)
	ownerA, customerA, partnerID, approvalA := seedPeriodFixture(t, f)
	memberA := activateTestPeriod(
		t,
		f,
		ownerA,
		partnerID,
		approvalA,
	)

	ownerB, customerB, approvalB := uuid.New(), uuid.New(), uuid.New()
	f.exec(t, `INSERT INTO credit_owners(id,national_code) VALUES($1,'7149036319')`, ownerB)
	f.exec(
		t,
		`INSERT INTO customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
	  VALUES($1,$2,$3,$4,'IR','active')`,
		customerB,
		uuid.New(),
		uuid.New(),
		ownerB,
	)
	f.exec(t, `INSERT INTO decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,decided_at)
	  VALUES($1,'eligibility','credit_owner',$2,'approved',ARRAY['MEMBERSHIP_ELIGIBILITY_APPROVED'],'business-partner-membership','v1','IR','system',now())`, approvalB, ownerB)
	f.exec(
		t,
		`INSERT INTO business_partner_membership_eligibilities(decision_id,business_partner_id,credit_owner_id) VALUES($1,$2,$3)`,
		approvalB,
		partnerID,
		ownerB,
	)
	memberB := activateTestPeriod(
		t,
		f,
		ownerB,
		partnerID,
		approvalB,
	)

	agreementID, template, signer := uuid.New(), uuid.New(), uuid.New()
	var authority uuid.UUID
	now := time.Date(
		2026,
		12,
		8,
		12,
		0,
		0,
		0,
		time.UTC,
	)
	digest := strings.Repeat("a", 64)
	f.exec(t, `INSERT INTO agreement_templates(id,code,agreement_type,name,status,current_version,created_by)
	  VALUES($1,'guarantee_fixture','organizational_credit_guarantee','Fixture','active',1,$2)`, template, signer)
	f.exec(
		t,
		`INSERT INTO agreement_template_versions(template_id,version,html_body,published_at,published_by,created_by)
	  VALUES($1,1,'<p>Fixture</p>',$2,$3,$3)`,
		template,
		now.Add(-time.Hour),
		signer,
	)
	f.exec(
		t,
		`INSERT INTO agreements(id,agreement_type,template_id,template_version,party_type,business_partner_id,status,
	   guaranteed_limit_minor,guaranteed_limit_currency,document_storage_key,document_sha256,created_by,created_at,updated_at,valid_from)
	  VALUES($1,'organizational_credit_guarantee',$2,1,'business_partner',$3,'pending_acceptance',$4,$5,'fixture.pdf',$6,$7,$8,$8,$8)`,
		agreementID,
		template,
		partnerID,
		ceiling,
		currency,
		digest,
		signer,
		now.Add(-time.Minute),
	)
	require.NoError(t, f.pool.Pool.QueryRow(
		f.ctx,
		`SELECT seed_test_signing_authority($1,$2,'business_partner','organizational_credit_guarantee',$3,$4)`,
		partnerID,
		signer,
		currency,
		now.Add(-time.Minute),
	).Scan(&authority))
	f.exec(
		t,
		`INSERT INTO agreement_acceptances(agreement_id,signer_subject_id,signing_authority_id,document_sha256,template_version,accepted_at)
	  VALUES($1,$2,$3,$4,1,$5)`,
		agreementID,
		signer,
		authority,
		digest,
		now,
	)
	f.exec(t, `UPDATE agreements SET status='active',governing_since=$2,updated_at=$2 WHERE id=$1`, agreementID, now)

	agreementRepo := agreementrp.New()
	accounts := creditaccountrp.NewGuaranteeRepo()
	clk := adapterclock.NewFixed(now, time.UTC)
	validator, err := agreementuc.NewGuaranteeValidator(f.pool, agreementRepo, accounts, clk)
	require.NoError(t, err)
	checker, err := agreementuc.NewOwnerCapacityChecker(creditownerrp.New(), businesspartnermembershiprp.New(), validator)
	require.NoError(t, err)
	uc, err := agreementuc.New(
		f.pool,
		agreementRepo,
		accounts,
		signingauthorityrp.New(),
		decisionrp.New(),
		storagenoop.New(),
		pdfnoop.New(),
		uuidgen.New(),
		sha256fingerprint.New(),
		clk,
		model.DevelopmentRuntimeEnvironment,
		merchantprofilerp.New(),
		commandreceiptrp.New(),
		generationDisabled{},
		merchantnoop.NewReferenceClient(),
		merchantreferenceversionrp.New(),
	)
	require.NoError(t, err)
	return &guaranteeFixture{fixture: f, ownerA: model.CreditOwnerID(ownerA), ownerB: model.CreditOwnerID(ownerB),
		memberA: model.BusinessPartnerMembershipID(memberA), memberB: model.BusinessPartnerMembershipID(memberB),
		customerA: model.CustomerID(customerA), customerB: model.CustomerID(customerB), partner: model.BusinessPartnerID(partnerID),
		guarantee: model.AgreementID(agreementID), checker: checker, agreements: uc, now: now}
}

func (f *guaranteeFixture) transaction(action func(context.Context, repo.Tx) error) error {
	return f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error { return conn.Tx(ctx, action) })
}

// grant uses the production guarantee port at the same transaction boundary
// as credit-request finalization. Channels only control fixture scheduling.
func (f *guaranteeFixture) grant(owner model.CreditOwnerID, customer model.CustomerID, currency model.Currency,
	kind model.CreditKind, limit uint64, afterMutation func() error) error {
	return f.transaction(func(ctx context.Context, tx repo.Tx) error {
		if err := f.checker.FenceForOwner(ctx, tx, owner); err != nil {
			return err
		}

		if err := f.checker.AssertForLimit(
			ctx,
			tx,
			owner,
			currency,
			model.CreditAccountID{},
			limit,
			f.now,
		); err != nil {
			return err
		}

		if _, err := tx.Exec(
			ctx,
			`INSERT INTO credit_accounts(customer_id,currency,credit_kind,status,effective_from,limit_amount_minor)
		  VALUES($1,$2,$3,'active',$4,$5)`,
			customer,
			currency,
			kind,
			f.now,
			limit,
		); err != nil {
			return err
		}

		if afterMutation != nil {
			return afterMutation()
		}

		return nil
	})
}

func TestOrganizationalGuaranteeSerializesDifferentOwnersAndCreditKinds(t *testing.T) {
	f := makeGuaranteeFixture(t, model.IRRCurrency, 100)
	inserted, release := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	go func() {
		first <- f.grant(
			f.ownerA,
			f.customerA,
			model.IRRCurrency,
			model.PayInInstallmentsCreditKind,
			60,
			func() error {
				close(inserted)
				<-release
				return nil
			},
		)
	}()
	select {
	case <-inserted:

	case err := <-first:
		t.Fatalf("first grant did not write: %v", err)

	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}

	second := make(chan error, 1)
	go func() {
		second <- f.grant(
			f.ownerB,
			f.customerB,
			model.IRRCurrency,
			model.PayNextMonthCreditKind,
			60,
			nil,
		)
	}()
	select {
	case err := <-second:
		close(release)
		t.Fatalf("different owner must wait for partner commit; got %v", err)

	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	require.NoError(t, <-first)
	require.ErrorIs(t, <-second, purchasegate.ErrGuaranteeCapacityExceeded)
	require.NoError(t, f.grant(
		f.ownerB,
		f.customerB,
		model.IRRCurrency,
		model.PayNextMonthCreditKind,
		40,
		nil,
	))
	var committed int
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT SUM(limit_amount_minor)::int FROM credit_accounts
	 WHERE credit_owner_id IN ($1,$2)`, f.ownerA, f.ownerB).Scan(&committed))
	require.Equal(t, 100, committed)
}

func TestOrganizationalGuaranteeRollbackCurrencyAndRevocation(t *testing.T) {
	f := makeGuaranteeFixture(t, model.IRRCurrency, 100)
	rollback := errors.New("fixture transaction rolls back")
	require.ErrorIs(t, f.grant(
		f.ownerA,
		f.customerA,
		model.IRRCurrency,
		model.PayInInstallmentsCreditKind,
		100,
		func() error { return rollback },
	), rollback)
	require.ErrorIs(t, f.grant(
		f.ownerA,
		f.customerA,
		model.USDCurrency,
		model.PayInInstallmentsCreditKind,
		1,
		nil,
	),
		purchasegate.ErrGuaranteeRequired)

	committed, release := make(chan struct{}), make(chan struct{})
	grant := make(chan error, 1)
	go func() {
		grant <- f.grant(
			f.ownerB,
			f.customerB,
			model.IRRCurrency,
			model.PayNextMonthCreditKind,
			100,
			func() error {
				close(committed)
				<-release
				return nil
			},
		)
	}()
	select {
	case <-committed:

	case err := <-grant:
		t.Fatalf("expected rollback to preserve full capacity: %v", err)

	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}

	terminated := make(chan error, 1)
	go func() {
		_, err := f.agreements.Terminate(f.ctx, agreementuc.LifecycleInput{
			CommandID: uuid.New(), AgreementID: f.guarantee, Actor: model.SubjectID(uuid.New()),
		})
		terminated <- err
	}()
	select {
	case err := <-terminated:
		close(release)
		t.Fatalf("revocation must not overtake its partner's allocation: %v", err)

	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	require.NoError(t, <-grant)
	require.NoError(t, <-terminated)
	require.ErrorIs(t, f.transaction(func(ctx context.Context, tx repo.Tx) error {
		return f.checker.AssertForOwner(
			ctx,
			tx,
			f.ownerB,
			model.IRRCurrency,
			f.now,
		)
	}), purchasegate.ErrGuaranteeRequired)
	require.ErrorIs(t, f.transaction(func(ctx context.Context, tx repo.Tx) error {
		return f.checker.AssertForLimit(
			ctx,
			tx,
			f.ownerB,
			model.IRRCurrency,
			model.CreditAccountID{},
			0,
			f.now,
		)
	}), purchasegate.ErrGuaranteeRequired, "a zero delta does not authorize an absent guarantee")
}

func TestOrganizationalGuaranteePendingCommitmentBecomesExposureOnce(t *testing.T) {
	f := makeGuaranteeFixture(t, model.IRRCurrency, 100)
	require.NoError(t, f.grant(
		f.ownerA,
		f.customerA,
		model.IRRCurrency,
		model.PayInInstallmentsCreditKind,
		60,
		nil,
	))

	var account uuid.UUID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT id FROM credit_accounts
	 WHERE credit_owner_id=$1`, f.ownerA).Scan(&account))
	f.exec(t, `UPDATE credit_accounts SET exposure_amount_minor=10, status='expired', expires_at=$2
	  WHERE id=$1`, account, f.now.Add(time.Minute))

	pending, decision := uuid.New(), uuid.New()
	f.exec(
		t,
		`INSERT INTO decisions(id,type,target_type,target_id,outcome,reason_codes,policy_id,policy_version,jurisdiction,actor_type,decided_at)
	  VALUES($1,'eligibility','customer_profile',$2,'approved',ARRAY['FIXTURE_CHECKOUT'],'checkout_default','v2','IR','system',$3)`,
		decision,
		f.customerA,
		f.now,
	)
	checkoutKey := uuid.NewString()
	f.exec(
		t,
		`INSERT INTO checkout_decision_allocations(
	  decision_id,checkout_key,customer_id,merchant_profile_id,purchase_channel,purchase_source_id,
	  requested_amount_minor,approved_financed_amount_minor,currency,installment_count,credit_kind,
	  financing_plan_id,financing_plan_version_id,financing_plan_code,initial_payment_required,
	  agreement_id,guarantee_agreement_id,agreement_template_id,agreement_template_version,business_rule_id,business_rule_version,expires_at,created_at)
	  SELECT $1,$2,$3,c.merchant_profile_id,'online',$4,40,40,'IRR',2,'pay_in_installments',
	  v.plan_id,v.id,c.financing_plan_code,FALSE,c.agreement_id,$5,c.agreement_template_id,c.agreement_template_version,'checkout_full_financing_only','v1',$6,$7
	  FROM contracts c JOIN financing_plan_versions v ON v.id=c.financing_plan_version_id WHERE c.id=$8`,
		decision,
		checkoutKey,
		f.customerA,
		uuid.New(),
		f.guarantee,
		f.now.Add(time.Hour),
		f.now,
		f.contract,
	)
	// A persisted payment-pending merchant funding contract does not create
	// CreditAccount exposure until FC's authoritative activation is applied.
	f.exec(
		t,
		`INSERT INTO contracts(id,decision_id,checkout_key,customer_id,credit_account_id,
	  merchant_profile_id,purchase_channel,credit_kind,financing_plan_version_id,financing_plan_code,
	  agreement_id,guarantee_agreement_id,agreement_template_id,agreement_template_version,currency,requested_amount_minor,
	  approved_financed_amount_minor,installment_count,payable_now_amount_minor,remaining_principal_amount_minor,status,expires_at,created_at)
	  SELECT $1,$2,$3,$4,$5,c.merchant_profile_id,'online','pay_in_installments',c.financing_plan_version_id,
	  c.financing_plan_code,c.agreement_id,$8,c.agreement_template_id,c.agreement_template_version,'IRR',40,40,2,0,40,
	  'payment_pending',$6,$9 FROM contracts c WHERE id=$7`,
		pending,
		decision,
		checkoutKey,
		f.customerA,
		account,
		f.now.Add(time.Hour),
		f.contract,
		f.guarantee,
		f.now,
	)

	read := func() model.GuaranteeAccountCommitment {
		t.Helper()
		var rows []model.GuaranteeAccountCommitment
		err := f.transaction(func(ctx context.Context, tx repo.Tx) error {
			var e error
			rows, e = creditaccountrp.NewGuaranteeRepo().Tx(tx).ListOrganizationalByBusinessPartner(ctx, f.partner, model.IRRCurrency)
			return e
		})
		require.NoError(t, err)
		require.Len(t, rows, 1)
		return rows[0]
	}
	a := read()
	require.EqualValues(t, 10, a.ExposureAmountMinor)
	require.EqualValues(t, 40, a.PendingPrincipal)
	amount, err := a.Amount(model.IRRCurrency, f.now.Add(time.Minute))
	require.NoError(t, err)
	require.EqualValues(t, 50, amount)
	// Renewal must reserve the real difference, not only the delta from the
	// expired nominal limit. A different owner can take just 50.
	require.ErrorIs(t, f.grant(
		f.ownerB,
		f.customerB,
		model.IRRCurrency,
		model.PayNextMonthCreditKind,
		51,
		nil,
	), purchasegate.ErrGuaranteeCapacityExceeded)
	require.NoError(t, f.transaction(func(ctx context.Context, tx repo.Tx) error {
		if _, e := tx.Exec(ctx, `UPDATE contracts SET status='active', activated_at=$2 WHERE id=$1`, pending, f.now); e != nil {
			return e
		}

		_, e := tx.Exec(ctx, `UPDATE credit_accounts SET exposure_amount_minor=50 WHERE id=$1`, account)
		return e
	}))
	a = read()
	require.EqualValues(t, 50, a.ExposureAmountMinor)
	require.Zero(t, a.PendingPrincipal)
	amount, err = a.Amount(model.IRRCurrency, f.now.Add(time.Minute))
	require.NoError(t, err)
	require.EqualValues(t, 50, amount, "booked exposure must replace, not duplicate, pending principal")
	require.NoError(t, f.grant(
		f.ownerB,
		f.customerB,
		model.IRRCurrency,
		model.PayNextMonthCreditKind,
		50,
		nil,
	))

	// A smaller legal successor does not assume or erase the old liability.
	// Its spend gate counts the outstanding 50 and owner's B limit exactly
	// once (100); it is overcommitted until historical principal is repaid.
	successor := f.pendingSuccessor(
		t,
		nil,
		nil,
		"replacement",
		f.guarantee,
		80,
	)
	_, err = f.sign(t, f.agreements, successor)
	require.NoError(t, err)
	assertCurrent := func() error {
		return f.transaction(func(ctx context.Context, tx repo.Tx) error {
			return f.checker.AssertForOwner(
				ctx,
				tx,
				f.ownerB,
				model.IRRCurrency,
				f.now,
			)
		})
	}
	require.ErrorIs(t, assertCurrent(), purchasegate.ErrGuaranteeCapacityExceeded)
	var pinned model.AgreementID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT guarantee_agreement_id FROM contracts WHERE id=$1`, pending).Scan(&pinned))
	require.Equal(t, f.guarantee, pinned)
	require.NoError(t, f.transaction(func(ctx context.Context, tx repo.Tx) error {
		q := creditaccountrp.New().Tx(tx)
		if _, e := q.ReduceExposureIfSufficient(ctx, model.CreditAccountID(account), 20, f.now); e != nil {
			return e
		}

		_, e := tx.Exec(ctx, `UPDATE contracts SET remaining_principal_amount_minor=20 WHERE id=$1`, pending)
		return e
	}))
	require.NoError(t, assertCurrent())
	var existing model.CreditAccountID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT id FROM credit_accounts WHERE credit_owner_id=$1`, f.ownerB).Scan(&existing))
	require.ErrorIs(t, f.transaction(func(ctx context.Context, tx repo.Tx) error {
		return f.checker.AssertForLimit(
			ctx,
			tx,
			f.ownerB,
			model.IRRCurrency,
			existing,
			51,
			f.now,
		)
	}), purchasegate.ErrGuaranteeCapacityExceeded)
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT guarantee_agreement_id FROM contracts WHERE id=$1`, pending).Scan(&pinned))
	require.Equal(t, f.guarantee, pinned, "repayment targets the historical account and does not reassign the instrument")
}

type membershipLocalValidator struct{}

func (membershipLocalValidator) ValidatePartnerForCredit(context.Context, model.BusinessPartnerID) (model.BusinessPartner, error) {
	return model.BusinessPartner{}, errors.New("termination must not invoke an external preflight")
}
func (membershipLocalValidator) ValidatePartnerForCreditTx(context.Context, repo.Tx, model.BusinessPartnerID) error {
	return errors.New("termination does not require active guarantee")
}

func TestOrganizationalGuaranteeMembershipTerminationWaitsForOtherMember(t *testing.T) {
	f := makeGuaranteeFixture(t, model.IRRCurrency, 100)
	require.NoError(t, f.grant(
		f.ownerB,
		f.customerB,
		model.IRRCurrency,
		model.PayNextMonthCreditKind,
		60,
		nil,
	))

	uc, err := businesspartnermembershipuc.New(
		f.pool,
		businesspartnerrp.New(),
		businesspartnermembershiprp.New(),
		creditownerrp.New(),
		decisionrp.New(),
		membershipLocalValidator{},
		commandreceiptrp.New(),
		adapterclock.NewFixed(f.now, time.UTC),
	)
	require.NoError(t, err)

	inserted, release := make(chan struct{}), make(chan struct{})
	allocation, termination := make(chan error, 1), make(chan error, 1)
	go func() {
		allocation <- f.grant(
			f.ownerA,
			f.customerA,
			model.IRRCurrency,
			model.PayInInstallmentsCreditKind,
			40,
			func() error {
				close(inserted)
				<-release
				return nil
			},
		)
	}()
	select {
	case <-inserted:

	case err := <-allocation:
		t.Fatalf("allocation did not acquire the partner fence: %v", err)

	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}

	go func() {
		_, e := uc.Terminate(f.ctx, businesspartnermembershipuc.MembershipInput{
			CommandID: uuid.New(), BusinessPartnerID: f.partner, MembershipID: f.memberB, ActorID: uuid.New(),
		})
		termination <- e
	}()
	select {
	case e := <-termination:
		close(release)
		t.Fatalf("termination should wait for another member's allocation: %v", e)

	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	require.NoError(t, <-allocation)
	require.NoError(t, <-termination)

	var priorStatus string
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT status FROM credit_accounts
	 WHERE credit_owner_id=$1`, f.ownerB).Scan(&priorStatus))
	require.Equal(t, "expired", priorStatus)
	require.NoError(t, f.transaction(func(ctx context.Context, tx repo.Tx) error {
		// 40 still org + 60 now released capacity.
		return f.checker.AssertForLimit(
			ctx,
			tx,
			f.ownerA,
			model.IRRCurrency,
			model.CreditAccountID{},
			60,
			f.now,
		)
	}))
}

func TestOrganizationalGuaranteeDoesNotLeaseNestedConnection(t *testing.T) {
	f := makeGuaranteeFixture(t, model.IRRCurrency, 100)
	cfg := f.pool.Config()
	cfg.MaxConns, cfg.MinConns = 1, 0
	only, err := postgres.NewPool(f.ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = only.Close() })
	// Use a short deadline. If the checker attempted another connection on
	// this pool it could not complete while the calling transaction holds one.
	ctx, stop := context.WithTimeout(f.ctx, 2*time.Second)
	defer stop()
	validator, err := agreementuc.NewGuaranteeValidator(only, agreementrp.New(), creditaccountrp.NewGuaranteeRepo(),
		adapterclock.NewFixed(f.now, time.UTC))
	require.NoError(t, err)
	checker, err := agreementuc.NewOwnerCapacityChecker(creditownerrp.New(), businesspartnermembershiprp.New(), validator)
	require.NoError(t, err)
	require.NoError(t, only.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			return checker.AssertForLimit(
				ctx,
				tx,
				f.ownerA,
				model.IRRCurrency,
				model.CreditAccountID{},
				50,
				f.now,
			)
		})
	}))
	require.NoError(t, only.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			return checker.ReadForOwner(
				ctx,
				tx,
				f.ownerA,
				model.IRRCurrency,
				f.now,
			)
		})
	}))
}

type guaranteeExplainTrace struct {
	sql  string
	args []any
}

func (tr *guaranteeExplainTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "AS pending_principal") && !strings.HasPrefix(data.SQL, "EXPLAIN") {
		tr.sql, tr.args = data.SQL, data.Args
	}

	return ctx
}
func (*guaranteeExplainTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestOrganizationalGuaranteeProjectionExplain(t *testing.T) {
	f := makeGuaranteeFixture(t, model.IRRCurrency, 100)
	require.NoError(t, f.grant(
		f.ownerA,
		f.customerA,
		model.IRRCurrency,
		model.PayInInstallmentsCreditKind,
		50,
		nil,
	))
	require.NoError(t, f.grant(
		f.ownerB,
		f.customerB,
		model.IRRCurrency,
		model.PayNextMonthCreditKind,
		50,
		nil,
	))

	// Give cost estimates enough unrelated history to distinguish partner
	// scope from a full account scan. This is query-plan evidence, not load.
	f.exec(t, `INSERT INTO credit_owners(national_code)
	 SELECT '555500'||lpad(n::text,4,'0') FROM generate_series(1,1000) n`)
	f.exec(t, `INSERT INTO customer_profiles(external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
	 SELECT gen_random_uuid(),gen_random_uuid(),id,'IR','active' FROM credit_owners WHERE national_code LIKE '555500%'`)
	f.exec(t, `INSERT INTO credit_accounts(customer_id,currency,status,effective_from)
	 SELECT p.id,'IRR','active',$1 FROM customer_profiles p
	 JOIN credit_owners o ON o.id=p.credit_owner_id WHERE o.national_code LIKE '555500%'`, f.now)
	f.exec(t, `ANALYZE credit_accounts`)

	trace := &guaranteeExplainTrace{}
	cfg := f.pool.Config()
	cfg.ConnConfig.Tracer = trace
	p, err := postgres.NewPool(f.ctx, cfg)
	require.NoError(t, err)
	defer func() { _ = p.Close() }()
	err = p.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		rs, e := creditaccountrp.NewGuaranteeRepo().Conn(conn).ListOrganizationalByBusinessPartner(ctx, f.partner, model.IRRCurrency)
		require.NoError(t, e)
		require.Len(t, rs, 2)
		return e
	})
	require.NoError(t, err)
	require.NotEmpty(t, trace.sql)
	rows, err := p.Query(f.ctx, "EXPLAIN (ANALYZE, BUFFERS) "+trace.sql, trace.args...)
	require.NoError(t, err)
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var line string
		require.NoError(t, rows.Scan(&line))
		plan.WriteString(line + "\n")
	}

	require.NoError(t, rows.Err())
	require.Contains(t, plan.String(), "Execution Time")
	t.Log(plan.String())
}

type allowFixtureCollections struct{}

func (allowFixtureCollections) LockCreditOwnerForCheckout(context.Context, repo.Tx, model.ExternalSubjectID) error {
	return nil
}
func (allowFixtureCollections) AssertNewCreditAllowed(context.Context, repo.Tx, model.CustomerID, time.Time) error {
	return nil
}

func TestOrganizationalGuaranteeCheckoutSerializesWithReplacement(t *testing.T) {
	f := makeGuaranteeFixture(t, model.IRRCurrency, 100)
	require.NoError(t, f.grant(
		f.ownerA,
		f.customerA,
		model.IRRCurrency,
		model.PayInInstallmentsCreditKind,
		60,
		nil,
	))

	owners := creditownerrp.New()
	scopeGate, err := purchasegate.New(owners)
	require.NoError(t, err)
	guard, err := purchasegate.NewGuard(
		scopeGate,
		allowFixtureCollections{},
		owners,
		customerprofilerp.New(),
		f.checker,
	)
	require.NoError(t, err)

	replacement := uuid.New()
	digest := strings.Repeat("a", 64)
	var signer uuid.UUID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT signer_subject_id FROM agreement_acceptances WHERE agreement_id=$1`,
		f.guarantee).Scan(&signer))
	f.exec(
		t,
		`INSERT INTO agreements(id,agreement_type,template_id,template_version,party_type,business_partner_id,status,
	   guaranteed_limit_minor,guaranteed_limit_currency,document_storage_key,document_sha256,created_by,created_at,updated_at,change_kind,predecessor_id)
	 SELECT $1,agreement_type,template_id,template_version,party_type,business_partner_id,'pending_acceptance',50,
	  guaranteed_limit_currency,'replacement.pdf',document_sha256,created_by,$3,$3,'replacement',id FROM agreements WHERE id=$2`,
		replacement,
		f.guarantee,
		f.now,
	)

	admitted, release := make(chan struct{}), make(chan struct{})
	checkout, accepted := make(chan error, 1), make(chan error, 1)
	go func() {
		checkout <- f.transaction(func(ctx context.Context, tx repo.Tx) error {
			if e := guard.AssertNewCreditAllowed(
				ctx,
				tx,
				f.customerA,
				model.IRRCurrency,
				f.now,
			); e != nil {
				return e
			}

			close(admitted)
			<-release
			return nil
		})
	}()
	select {
	case <-admitted:

	case e := <-checkout:
		t.Fatalf("checkout was not admitted under original guarantee: %v", e)

	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}

	go func() {
		ctx := permission.WithAuthContext(f.ctx, permission.AuthContext{
			SubjectID: model.SubjectID(signer), TenantID: model.TenantID(uuid.New()), ContextID: model.ContextID(uuid.New()),
			Permissions: []string{permission.AgreementsAcceptBusinessPartner.Code},
		})
		_, e := f.agreements.AcceptForPartner(ctx, f.partner, agreementuc.AcceptInput{
			CommandID: uuid.New(), AgreementID: model.AgreementID(replacement), Signer: model.SubjectID(signer),
			DocumentSHA256: digest, TemplateVersion: 1,
		})
		accepted <- e
	}()
	select {
	case e := <-accepted:
		close(release)
		t.Fatalf("replacement acceptance should wait for checkout's partner fence: %v", e)

	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	require.NoError(t, <-checkout)
	require.NoError(t, <-accepted)
	err = f.transaction(func(ctx context.Context, tx repo.Tx) error {
		return guard.AssertNewCreditAllowed(
			ctx,
			tx,
			f.customerA,
			model.IRRCurrency,
			f.now,
		)
	})
	var blocked *purchasegate.BlockedError
	require.ErrorAs(t, err, &blocked)
	require.Equal(t, purchasegate.ReasonGuaranteeCapacity, blocked.Reason)
}

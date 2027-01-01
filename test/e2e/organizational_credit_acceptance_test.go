//go:build e2e

package e2e_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/adapter/config"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/observer"
	metricsnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/metrics/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	collectionsv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v1"
	collectionsv2 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v2"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/checkoutsessionuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/collectionsuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/installmentrepaymentuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

const organizationalFixtureLimit = uint64(12_000_000)

func TestE2E_OrganizationalCreditCheckoutPreservesSponsorAndDebtor(t *testing.T) {
	resetDatabase(t)

	externalCustomerID := newExternalCustomer(t)
	h := newConfirmSagaHarness(t, confirmSagaHarnessOptions{
		externalCustomerID:   externalCustomerID,
		organizationalCredit: true,
	})
	seed, _ := createMerchantFundingCheckout(t, h, externalCustomerID)
	sponsor := seedOrganizationalCredit(t, h, seed.CustomerID)

	selected, err := h.CheckoutSession.SelectSelection(h.ctx, checkoutsessionuc.SelectSelectionInput{
		Token:                        seed.Session.PublicToken,
		CreditKind:                   model.PayInInstallmentsCreditKind,
		ExpectedEvaluationGeneration: seed.Session.EvaluationGeneration,
	})
	require.NoError(t, err)
	require.Equal(t, checkoutsessionuc.ApprovedOfferOutcome, selected.Offer.Outcome)
	require.Equal(t, model.PayInInstallmentsCreditKind, selected.Offer.CreditKind)
	require.Equal(t, organizationalFixtureLimit, selected.Offer.AvailableCreditMinor,
		"the older personal installment account must not fund organizational checkout")
	require.Equal(t, confirmSagaTestAmountMinor, selected.Offer.ApprovedFinancedAmountMinor)

	seed.Session = h.querySession(seed.Session.ID)
	require.NotNil(t, seed.Session.DecisionID)
	var pinnedGuarantee model.AgreementID
	err = testDB.QueryRow(h.ctx, `
		SELECT guarantee_agreement_id FROM bnpl.checkout_decision_allocations WHERE decision_id = $1
	`, *seed.Session.DecisionID).Scan(&pinnedGuarantee)
	require.NoError(t, err)
	require.Equal(t, sponsor.agreement, pinnedGuarantee)

	out, err := h.CheckoutSession.Confirm(h.ctx, confirmInputForSeed(seed))
	require.NoError(t, err)
	require.False(t, out.PaymentRequired)
	require.Equal(t, model.VerifyPendingCheckoutSessionStatus, out.Session.Status)
	contract := h.queryContractBySession(out.Session)
	require.Equal(t, model.ActiveContractStatus, contract.Status)
	require.Equal(t, seed.CustomerID, contract.CustomerID)
	require.Equal(t, sponsor.owner, contract.CreditOwnerID)
	require.Equal(t, sponsor.account, contract.CreditAccountID)
	require.Equal(t, model.PayInInstallmentsCreditKind, contract.CreditKind)
	require.NotNil(t, contract.GuaranteeAgreementID)
	require.Equal(t, sponsor.agreement, *contract.GuaranteeAgreementID)
	require.Equal(t, 1, h.fc.committedEntitlementCount())

	assertOrganizationalExposure(t, h, seed.CustomerID, sponsor)

	require.NotNil(t, out.Session.MerchantTerminalID)
	verified, err := h.CheckoutSession.VerifyByMerchant(h.ctx, checkoutsessionuc.VerifyByMerchantInput{
		CheckoutSessionToken: seed.Session.PublicToken,
		ExternalMerchantID:   seed.ExternalMerchantID,
		MerchantOutletID:     out.Session.MerchantOutletID,
		MerchantOrderID:      out.Session.MerchantOrderID,
		TerminalID:           *out.Session.MerchantTerminalID,
	})
	require.NoError(t, err)
	require.Equal(t, model.CompletedCheckoutSessionStatus, verified.Status)

	assertOrganizationalRepaymentParties(t, h, seed, sponsor.partner, contract)
}

type organizationalCreditFixture struct {
	owner      model.CreditOwnerID
	partner    model.BusinessPartnerID
	membership model.BusinessPartnerMembershipID
	agreement  model.AgreementID
	account    model.CreditAccountID
}

func seedOrganizationalCredit(
	t *testing.T,
	h *confirmSagaHarness,
	customer model.CustomerID,
) organizationalCreditFixture {
	t.Helper()

	result := organizationalCreditFixture{
		partner:    model.BusinessPartnerID(uuid.New()),
		membership: model.BusinessPartnerMembershipID(uuid.New()),
		agreement:  model.AgreementID(uuid.New()),
	}
	approval, transfer, grant := model.DecisionID(uuid.New()), model.DecisionID(uuid.New()), model.DecisionID(uuid.New())
	tx, err := testDB.Begin(h.ctx)
	require.NoError(t, err)
	defer func() {
		rollbackErr := tx.Rollback(context.WithoutCancel(h.ctx))
		if rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			t.Errorf("rollback organizational checkout fixture: %v", rollbackErr)
		}
	}()

	err = tx.QueryRow(h.ctx, `
		SELECT credit_owner_id FROM bnpl.customer_profiles WHERE id = $1
	`, customer).Scan(&result.owner)
	require.NoError(t, err)
	_, err = tx.Exec(h.ctx, `
		INSERT INTO bnpl.business_partners(id,external_organization_id,display_name,status)
		VALUES($1,$2,'Organizational checkout fixture','active')
	`, result.partner, uuid.New())
	require.NoError(t, err)
	_, err = tx.Exec(
		h.ctx,
		`INSERT INTO bnpl.decisions(id,type,target_type,target_id,outcome,reason_codes,
		         policy_id,policy_version,jurisdiction,actor_type,decided_at,prior_decision_id)
		  VALUES($1,'eligibility','credit_owner',$3,'approved',ARRAY['MEMBERSHIP_ELIGIBILITY_APPROVED'],
		         'business-partner-membership','v1','IR','system',$4,NULL),
		        ($2,'credit_scope','credit_owner',$3,'approved',ARRAY['CREDIT_SCOPE_TRANSFERRED_TO_ORGANIZATIONAL'],
		         'business-partner-membership','v1','IR','system',$4,$1),
		        ($5,'credit_limit','customer_profile',$6,'limit_set',ARRAY['ORGANIZATIONAL_FIXTURE_LIMIT'],
		         'fixture-organizational-allocation','v1','IR','system',$4,NULL)`,
		approval,
		transfer,
		result.owner,
		h.clock.Now(),
		grant,
		customer,
	)
	require.NoError(t, err)
	_, err = tx.Exec(
		h.ctx,
		`INSERT INTO bnpl.business_partner_membership_eligibilities(decision_id,business_partner_id,credit_owner_id)
		  VALUES($1,$2,$3)`,
		approval,
		result.partner,
		result.owner,
	)
	require.NoError(t, err)
	_, err = tx.Exec(
		h.ctx,
		`INSERT INTO bnpl.business_partner_memberships(id,business_partner_id,credit_owner_id,
		         eligibility_decision_id,status,last_decision_id,created_at,updated_at)
		  VALUES($1,$2,$3,$4,'active',$5,$6,$6)`,
		result.membership,
		result.partner,
		result.owner,
		approval,
		transfer,
		h.clock.Now(),
	)
	require.NoError(t, err)
	_, err = tx.Exec(h.ctx, `
		UPDATE bnpl.credit_owners SET credit_scope='organizational',open_membership_id=$2 WHERE id=$1
	`, result.owner, result.membership)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(h.ctx))

	seedOrganizationalAgreement(t, h, result)

	// The production owner fence and capacity check are used to set up the grant,
	// as in the repository's guarantee-capacity integration fixtures.
	err = h.pool.Conn(h.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			require.NoError(t, h.organizationalCapacity.FenceForOwner(ctx, tx, result.owner))
			err := h.organizationalCapacity.AssertForLimit(
				ctx,
				tx,
				result.owner,
				model.IRRCurrency,
				model.CreditAccountID{},
				organizationalFixtureLimit,
				h.clock.Now(),
			)
			require.NoError(t, err)

			accountQ := h.repos.CreditAccount.Tx(tx)
			account, err := accountQ.CreateWithLimitForKind(
				ctx,
				customer,
				model.IRRCurrency,
				model.PayInInstallmentsCreditKind,
				organizationalFixtureLimit,
				grant,
				h.clock.Now(),
				nil,
				h.clock.Now(),
				h.clock.Now(),
			)
			if err != nil {
				return err
			}

			result.account = account.ID
			return nil
		})
	})
	require.NoError(t, err)

	return result
}

func seedOrganizationalAgreement(t *testing.T, h *confirmSagaHarness, fixture organizationalCreditFixture) {
	t.Helper()

	template := model.AgreementTemplateID(uuid.New())
	signer := model.SubjectID(uuid.New())
	at := h.clock.Now()
	hash := strings.Repeat("a", 64)

	tx, err := testDB.Begin(h.ctx)
	require.NoError(t, err)
	defer func() {
		rollbackErr := tx.Rollback(context.WithoutCancel(h.ctx))
		if rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			t.Errorf("rollback organizational checkout fixture: %v", rollbackErr)
		}
	}()

	_, err = tx.Exec(h.ctx, `
		INSERT INTO bnpl.agreement_templates(id,code,agreement_type,name,status,current_version,created_by)
		VALUES($1,'org_checkout_fixture','organizational_credit_guarantee','Organizational test guarantee','active',1,$2)
	`, template, signer)
	require.NoError(t, err)
	_, err = tx.Exec(
		h.ctx,
		`INSERT INTO bnpl.agreement_template_versions(template_id,version,html_body,published_at,published_by,created_by)
		  VALUES($1,1,'<p>Synthetic guarantee</p>',$2,$3,$3)`,
		template,
		at.Add(-time.Hour),
		signer,
	)
	require.NoError(t, err)
	_, err = tx.Exec(
		h.ctx,
		`INSERT INTO bnpl.agreements(id,agreement_type,template_id,template_version,party_type,business_partner_id,
		         status,guaranteed_limit_minor,guaranteed_limit_currency,document_storage_key,document_sha256,
		         created_by,created_at,updated_at,valid_from)
		  VALUES($1,'organizational_credit_guarantee',$2,1,'business_partner',$3,
		         'pending_acceptance',$4,'IRR','org-fixture.pdf',$5,$6,$7,$7,$7)`,
		fixture.agreement,
		template,
		fixture.partner,
		organizationalFixtureLimit,
		hash,
		signer,
		at.Add(-time.Minute),
	)
	require.NoError(t, err)
	var authority model.SigningAuthorityID
	err = tx.QueryRow(
		h.ctx,
		`SELECT bnpl.seed_test_signing_authority($1,$2,'business_partner','organizational_credit_guarantee','IRR',$3)`,
		fixture.partner,
		signer,
		at.Add(-time.Minute),
	).Scan(&authority)
	require.NoError(t, err)

	_, err = tx.Exec(
		h.ctx,
		`INSERT INTO bnpl.agreement_acceptances(agreement_id,signer_subject_id,signing_authority_id,document_sha256,
		         template_version,accepted_at) VALUES($1,$2,$3,$4,1,$5)`,
		fixture.agreement,
		signer,
		authority,
		hash,
		at,
	)
	require.NoError(t, err)
	_, err = tx.Exec(h.ctx, `
		UPDATE bnpl.agreements SET status='active',governing_since=$2,updated_at=$2 WHERE id=$1
	`, fixture.agreement, at)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(h.ctx))
}

func assertOrganizationalExposure(
	t *testing.T,
	h *confirmSagaHarness,
	customer model.CustomerID,
	sponsor organizationalCreditFixture,
) {
	t.Helper()

	var organizational, personal uint64
	var matchingMembership bool
	err := testDB.QueryRow(
		h.ctx,
		`SELECT c.exposure_amount_minor, old.exposure_amount_minor,
		       c.credit_owner_id=o.id AND c.credit_scope='organizational' AND c.scope_generation=o.scope_generation
		       AND c.membership_id=m.id AND o.open_membership_id=m.id AND m.status='active'
		       AND m.business_partner_id=$3
		  FROM bnpl.credit_accounts c
		  JOIN bnpl.credit_owners o ON o.id=c.credit_owner_id
		  JOIN bnpl.business_partner_memberships m ON m.id=c.membership_id
		  JOIN bnpl.credit_accounts old ON old.credit_owner_id=o.id AND old.credit_scope='personal'
		  WHERE c.id=$1 AND c.customer_id=$2 AND m.id=$4`,
		sponsor.account,
		customer,
		sponsor.partner,
		sponsor.membership,
	).Scan(&organizational, &personal, &matchingMembership)
	require.NoError(t, err)
	require.True(t, matchingMembership)
	require.Equal(t, confirmSagaTestAmountMinor, organizational)
	require.Zero(t, personal)
}

func assertOrganizationalRepaymentParties(
	t *testing.T,
	h *confirmSagaHarness,
	seed confirmSagaSeed,
	partner model.BusinessPartnerID,
	contract model.Contract,
) {
	t.Helper()

	root, err := repositoryRoot()
	require.NoError(t, err)
	cfg, err := config.Load(filepath.Join(root, "configs/runtime.yaml"))
	require.NoError(t, err)

	repaymentObserver, err := observer.NewInstallmentRepayment(h.logger)
	require.NoError(t, err)
	repayment, err := cfg.NewInstallmentRepaymentUseCase(
		h.pool,
		h.repos.CustomerProfile,
		h.repos.MerchantProfile,
		h.repos.Contract,
		h.repos.Installment,
		h.repos.InstallmentCharge,
		h.repos.PaymentAttempt,
		h.repos.Outbox,
		h.repos.BusinessPartnerObligation,
		h.repos.PaymentAttemptPayer,
		h.fc,
		h.clock,
		h.logger,
		e2eUUIDIdentifierGenerator{},
		repaymentObserver,
	)
	require.NoError(t, err)

	installment, amount := queryNextUnpaidInstallment(t, contract.ID)
	payer := model.BusinessPartnerPayerRef(partner)
	pay := installmentrepaymentuc.CreatePaymentAttemptInput{
		TenantID:       model.TenantID(uuid.New()),
		ContextID:      model.ContextID(uuid.New()),
		ContractID:     contract.ID,
		InstallmentID:  installment,
		IdempotencyKey: "org-payer-" + uuid.NewString(),
		Channel:        model.GatewayPaymentChannel,
		Payer:          &payer,
		ActorSubjectID: model.SubjectID(uuid.New()),
	}
	before := len(h.fc.callRecords())
	_, err = repayment.CreatePaymentAttempt(h.ctx, pay)
	require.True(t, cerr.IsCode(err, cerr.CodeServiceUnavailable), "unsupported partner payment must fail closed; got %v", err)
	require.Len(t, h.fc.callRecords(), before)
	require.Zero(t, countInstallmentRepaymentAttempts(t, contract.ID))

	// A refused sponsor cannot occupy the debtor's installment payment slot.
	pay.Payer = nil
	pay.ActorSubjectID = model.SubjectID{}
	pay.ExternalSubjectID = externalSubjectIDForExternalCustomer(t, seed.ExternalCustomerID)
	pay.IdempotencyKey = "customer-payer-" + uuid.NewString()
	customerAttempt, err := repayment.CreatePaymentAttempt(h.ctx, pay)
	require.NoError(t, err)
	require.Equal(t, contract.ID, customerAttempt.PaymentAttempt.ContractID)
	require.Equal(t, amount, customerAttempt.PaymentAttempt.AmountMinor)
	require.Equal(t, 1, h.fc.committedPaymentCount())
	require.Equal(t, 1, countInstallmentRepaymentAttempts(t, contract.ID))
	var debtor model.CustomerID
	err = testDB.QueryRow(h.ctx, `SELECT customer_id FROM bnpl.contracts WHERE id=$1`, contract.ID).Scan(&debtor)
	require.NoError(t, err)
	require.Equal(t, seed.CustomerID, debtor)
}

func newOrganizationalCheckoutGuards(
	t *testing.T,
	cfg *config.Config,
	pool repo.Pool,
	repos bootstrap.Repos,
	infra bootstrap.Infrastructure,
	clk *adapterclock.Fixed,
	runtime *policymanagementuc.Runtime,
) (*purchasegate.Gate, *purchasegate.Guard, *agreementuc.OwnerCapacityChecker, *collectionsuc.UseCase) {
	t.Helper()

	validator, err := agreementuc.NewGuaranteeValidator(pool, repos.Agreement, repos.GuaranteeCreditAccount, clk)
	require.NoError(t, err)
	capacity, err := agreementuc.NewOwnerCapacityChecker(repos.CreditOwner, repos.BusinessPartnerMembership, validator)
	require.NoError(t, err)
	gate, err := purchasegate.New(repos.CreditOwner)
	require.NoError(t, err)

	policy, err := collections.NewRegistry(
		collectionsv3.New(clk.BusinessLocation()),
		collectionsv1.New(),
		collectionsv2.New(clk.BusinessLocation()),
	)
	require.NoError(t, err)
	collectionsUC, err := collectionsuc.New(
		pool,
		repos.CustomerProfile,
		repos.Installment,
		repos.Decision,
		repos.DefaultEpisode,
		repos.CustomerRestriction,
		repos.CollectionsCase,
		repos.Outbox,
		clk,
		infra.DomainUUIDGenerator,
		infra.FingerprintHasher,
		metricsnoop.New(),
		cfg.AuditEventsTopic(),
		100,
		policy,
		creditaccountrp.NewSharedCredit(),
		runtime,
	)
	require.NoError(t, err)
	guard, err := purchasegate.NewGuard(gate, collectionsUC, repos.CreditOwner, repos.CustomerProfile, capacity)
	require.NoError(t, err)

	return gate, guard, capacity, collectionsUC
}

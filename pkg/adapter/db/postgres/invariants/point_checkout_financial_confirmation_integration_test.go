//go:build development && integration

package invariants

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func verifyPointFinancialConfirmation(
	t *testing.T,
	f *securityFixture,
	preparation repo.PointCheckoutPreparation,
	proof model.PointActivationEvidence,
	shadowID model.MerchantPaymentLinkID,
	withTx func(repo.TxHandler) error,
) model.PointCheckoutFinancialConfirmation {
	t.Helper()

	in := model.PointCheckoutFinancialConfirmation{
		ActivationRevision: preparation.PublishedActivationRevision,
		DecisionID:         model.DecisionID(uuid.New()),
		ContractID:         model.ContractID(uuid.New()),
		Destination:        proof.SettlementDestination,
		CommandID:          uuid.New(),
	}
	checkouts := checkoutsessionrp.New()
	err := withTx(func(ctx context.Context, tx repo.Tx) error {
		q := checkouts.Tx(tx).(repo.CheckoutSessionPointTxQueryer)
		var err error
		in.Source, err = q.PreparePointCheckout(ctx, preparation)
		return err
	})
	require.NoError(t, err)

	err = f.runtime.Pool.QueryRow(f.ctx, `
		SELECT external_subject_id FROM customer_profiles WHERE id = $1`, in.Source.CustomerID,
	).Scan(&in.BuyerSubjectID)
	require.NoError(t, err)

	claim := func(in model.PointCheckoutFinancialConfirmation) (model.PointCheckoutFinancialConfirmation, error) {
		var result model.PointCheckoutFinancialConfirmation
		err := withTx(func(ctx context.Context, tx repo.Tx) error {
			var err error
			result, err = checkouts.ClaimPointFinancialConfirmation(ctx, tx, in)
			return err
		})
		return result, err
	}

	_, err = claim(in)
	require.ErrorContains(t, err, "exact live published commitment", "preparation alone is not financial authority")
	seedPointFinancialCommitment(t, f, in, proof, withTx)
	verifyPointExpiryCandidate(t, in, withTx)

	for name, edit := range map[string]func(*model.PointCheckoutFinancialConfirmation){
		"wrong checkout buyer": func(in *model.PointCheckoutFinancialConfirmation) {
			in.BuyerSubjectID = model.ExternalSubjectID(uuid.New())
		},
		"wrong activation revision": func(in *model.PointCheckoutFinancialConfirmation) { in.ActivationRevision++ },
		"shadow link":               func(in *model.PointCheckoutFinancialConfirmation) { in.Source.PaymentLinkVersionID = shadowID },
		"other decision": func(in *model.PointCheckoutFinancialConfirmation) {
			in.DecisionID = model.DecisionID(uuid.New())
		},
		"other contract": func(in *model.PointCheckoutFinancialConfirmation) {
			in.ContractID = model.ContractID(uuid.New())
		},
		"other destination version": func(in *model.PointCheckoutFinancialConfirmation) { in.Destination.Version++ },
	} {
		t.Run(name, func(t *testing.T) {
			altered := in
			edit(&altered)
			_, err := claim(altered)
			require.ErrorContains(t, err, "exact live published commitment")
		})
	}

	assertExpiredPointClaimRejected(t, in, withTx)
	expected, err := claim(in)
	require.NoError(t, err)
	require.NotZero(t, expected.ClaimedAt)
	in.ClaimedAt = expected.ClaimedAt
	in.Destination.ObservedAt = in.Destination.ObservedAt.UTC().Truncate(time.Microsecond)
	require.Equal(t, in, expected)
	err = f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		recovered, err := checkouts.ReadPointFinancialConfirmationByContract(ctx, conn, in.ContractID)
		if err != nil {
			return err
		}

		require.Equal(t, expected, recovered)
		return nil
	})
	require.NoError(t, err)

	_, err = claim(in)
	require.Error(t, err, "duplicate command cannot create or replace a claim")
	another := in
	another.CommandID = uuid.New()
	_, err = claim(another)
	require.Error(t, err, "a second command cannot claim the same checkout")

	var count int
	var attempt *uuid.UUID
	var fcInvoice *string
	err = f.runtime.Pool.QueryRow(f.ctx, `
		SELECT (SELECT count(*) FROM point_checkout_financial_confirmations WHERE checkout_session_id = s.id),
			s.confirmation_attempt_id, c.financial_invoice_id
		FROM checkout_sessions s JOIN contracts c ON c.id = s.contract_id WHERE s.id = $1`, in.Source.SessionID,
	).Scan(&count, &attempt, &fcInvoice)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Nil(t, attempt)
	require.Nil(t, fcInvoice)

	_, err = f.admin.Exec(
		f.ctx,
		"UPDATE bnpl.point_checkout_financial_confirmations SET destination_version = 99 WHERE checkout_session_id = $1",
		in.Source.SessionID,
	)
	requireConstraint(t, err, "23514", "guard_point_checkout_financial_confirmation")

	err = withTx(func(ctx context.Context, tx repo.Tx) error {
		_, err := checkouts.ReadPointFinancialConfirmation(ctx, tx, in.Source, model.ExternalSubjectID(uuid.New()))
		return err
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	verifyPointExpiryBatchWithOlderClaim(t, f, preparation, proof, expected, withTx)

	return expected
}

func assertExpiredPointClaimRejected(
	t *testing.T,
	claim model.PointCheckoutFinancialConfirmation,
	withTx func(repo.TxHandler) error,
) {
	t.Helper()

	// Change only the fixture expiry. SAVEPOINT rollback restores the live
	// checkout so the same committed facts can exercise the positive path.
	err := withTx(func(ctx context.Context, tx repo.Tx) error {
		_, err := tx.Exec(ctx, "SAVEPOINT expiry_probe")
		if err != nil {
			return err
		}

		_, err = tx.Exec(
			ctx,
			"UPDATE checkout_sessions SET expires_at = clock_timestamp() WHERE id = $1",
			claim.Source.SessionID,
		)
		if err != nil {
			return err
		}

		_, err = checkoutsessionrp.New().ClaimPointFinancialConfirmation(ctx, tx, claim)
		require.ErrorContains(t, err, "exact live published commitment")
		_, err = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT expiry_probe")
		return err
	})
	require.NoError(t, err)
}

func verifySuspendedPointFinancialConfirmation(
	t *testing.T,
	expected model.PointCheckoutFinancialConfirmation,
	withTx func(repo.TxHandler) error,
) {
	t.Helper()

	checkouts := checkoutsessionrp.New()
	err := withTx(func(ctx context.Context, tx repo.Tx) error {
		read, err := checkouts.ReadPointFinancialConfirmation(ctx, tx, expected.Source, expected.BuyerSubjectID)
		if err != nil {
			return err
		}

		require.Equal(t, expected, read)
		return nil
	})
	require.NoError(t, err, "suspension cannot erase financial reconciliation history")

	expected.CommandID = uuid.New()
	err = withTx(func(ctx context.Context, tx repo.Tx) error {
		_, err := checkouts.ClaimPointFinancialConfirmation(ctx, tx, expected)
		return err
	})
	require.ErrorContains(t, err, "exact live published commitment", "a suspended Point cannot claim new work")
}

func seedPointFinancialCommitment(
	t *testing.T,
	f *securityFixture,
	claim model.PointCheckoutFinancialConfirmation,
	proof model.PointActivationEvidence,
	withTx func(repo.TxHandler) error,
) {
	t.Helper()

	accountID := uuid.New()
	_, err := f.runtime.Pool.Exec(
		f.ctx,
		`INSERT INTO credit_accounts(id,customer_id,currency,credit_kind,status,effective_from,limit_amount_minor)
		VALUES($1,$2,'IRR','pay_in_installments','active',now(),10000000)`,
		accountID,
		claim.Source.CustomerID,
	)
	require.NoError(t, err)
	seedPointFinancialCommitmentWithAccount(t, f, claim, proof, withTx, accountID)
}

func seedPointFinancialCommitmentWithAccount(
	t *testing.T, f *securityFixture, claim model.PointCheckoutFinancialConfirmation,
	proof model.PointActivationEvidence, withTx func(repo.TxHandler) error, accountID uuid.UUID,
) {
	t.Helper()
	seedPointFinancialCommitmentWithTerms(t, f, claim, proof, withTx, accountID, false)
}

func seedPointFinancialCommitmentWithTerms(
	t *testing.T,
	f *securityFixture,
	claim model.PointCheckoutFinancialConfirmation,
	proof model.PointActivationEvidence,
	withTx func(repo.TxHandler) error,
	accountID uuid.UUID,
	initialPaymentRequired bool,
	merchantFunding ...bool,
) {
	t.Helper()

	policyID := "checkout_default"
	policyVersion := "v1"
	installmentCount := 2
	var payableNow int64
	if initialPaymentRequired {
		policyID = "checkout_contract_approval"
		installmentCount = 4
		payableNow = 1_250_000
	} else if len(merchantFunding) > 0 && merchantFunding[0] {
		policyID = "checkout_contract_approval"
		policyVersion = "v2"
		installmentCount = 3
	}
	const lifetime = 45 * time.Second
	expiresAt := time.Now().UTC().Add(lifetime)
	_, err := f.runtime.Pool.Exec(
		f.ctx,
		`INSERT INTO decisions(id,type,target_type,target_id,outcome,policy_id,policy_version,jurisdiction,actor_type,expires_at,decided_at)
		VALUES($1,'contract_approval','checkout_key',$2,'approved',$4,$5,'IR','system',$3,now())`,
		claim.DecisionID,
		claim.Source.SessionID,
		expiresAt,
		policyID,
		policyVersion,
	)
	require.NoError(t, err)

	_, err = f.runtime.Pool.Exec(
		f.ctx,
		`INSERT INTO checkout_decision_allocations(
			decision_id,checkout_key,customer_id,merchant_profile_id,purchase_channel,purchase_source_id,
			requested_amount_minor,approved_financed_amount_minor,currency,installment_count,credit_kind,
			financing_plan_id,financing_plan_version_id,financing_plan_code,initial_payment_required,
			agreement_id,agreement_template_id,agreement_template_version,business_rule_id,business_rule_version,expires_at
		) SELECT $1,s.id::text,s.customer_id,s.merchant_profile_id,'payment_link',s.merchant_payment_link_id,
			s.requested_amount_minor,s.requested_amount_minor,s.currency,$6,'pay_in_installments',
			v.plan_id,v.id,p.code,$7,an.id,an.template_id,an.template_version,'checkout_full_financing_only','v1',$2
		FROM checkout_sessions s JOIN financing_plan_versions v ON v.id = $3
		JOIN financing_plans p ON p.id = v.plan_id JOIN agreements an ON an.id = $4
		WHERE s.id = $5`,
		claim.DecisionID,
		expiresAt,
		proof.Plans[0].PlanVersionID,
		proof.Plans[0].Annex.ID,
		claim.Source.SessionID,
		installmentCount,
		initialPaymentRequired,
	)
	require.NoError(t, err)

	_, err = f.runtime.Pool.Exec(
		f.ctx,
		`INSERT INTO checkout_point_decision_sources(
			decision_id,checkout_session_id,evaluation_generation,customer_id,merchant_profile_id,acceptance_point_id,
			payment_link_version_id,financing_plan_version_id,master_consent_command_id,annex_consent_command_id
		) SELECT $1,s.id,s.evaluation_generation,s.customer_id,s.merchant_profile_id,s.merchant_acceptance_point_id,
			s.merchant_payment_link_id,$2,$3,$4 FROM checkout_sessions s WHERE s.id=$5`,
		claim.DecisionID,
		proof.Plans[0].PlanVersionID,
		proof.MasterConsentCommandID,
		proof.Plans[0].AnnexConsentCommandID,
		claim.Source.SessionID,
	)
	require.NoError(t, err)

	err = withTx(func(ctx context.Context, tx repo.Tx) error {
		q := checkoutsessionrp.New().Tx(tx).(repo.CheckoutSessionPointTxQueryer)
		err := q.AttachPointCheckoutDecision(ctx, model.PointCheckoutDecisionSource{
			DecisionID: claim.DecisionID, Checkout: claim.Source, PlanVersionID: proof.Plans[0].PlanVersionID,
			MasterConsentCommandID: proof.MasterConsentCommandID, AnnexConsentCommandID: proof.Plans[0].AnnexConsentCommandID,
		})
		if err != nil {
			return err
		}

		count, err := tx.Exec(
			ctx,
			`INSERT INTO contracts(
				id,decision_id,checkout_key,customer_id,credit_account_id,merchant_profile_id,purchase_channel,
				credit_kind,financing_plan_version_id,financing_plan_code,agreement_id,agreement_template_id,agreement_template_version,
				currency,requested_amount_minor,approved_financed_amount_minor,installment_count,
				payable_now_amount_minor,remaining_principal_amount_minor,status,expires_at,point_checkout_session_id
			) SELECT $1,a.decision_id,a.checkout_key,a.customer_id,$2,a.merchant_profile_id,a.purchase_channel,
				a.credit_kind,a.financing_plan_version_id,a.financing_plan_code,a.agreement_id,a.agreement_template_id,a.agreement_template_version,
				a.currency,a.requested_amount_minor,a.approved_financed_amount_minor,a.installment_count,$5,a.approved_financed_amount_minor,
				'payment_pending',a.expires_at,$3 FROM checkout_decision_allocations a WHERE a.decision_id = $4
            ON CONFLICT DO NOTHING`,
			claim.ContractID,
			accountID,
			claim.Source.SessionID,
			claim.DecisionID,
			payableNow,
		)
		if err != nil {
			return err
		}

		if count != 1 {
			return cerr.Conflict(fmt.Errorf("another checkout occupies the credit account"))
		}

		return q.AttachPointCheckoutContract(
			ctx,
			claim.Source,
			claim.DecisionID,
			claim.ContractID,
			claim.Destination,
		)
	})
	require.NoError(t, err)
}

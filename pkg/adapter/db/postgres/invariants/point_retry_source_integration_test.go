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
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	fc "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
)

// A real FC-status consumer opens the source for retry, then the repository
// fences bind it to the original Point, contract, decision and source version.
// This is a repository test, not a financial-provider integration: the initial
// fixture is seeded and no CreateCheckoutPayment RPC is issued.
func TestPostgreSQLPointRetrySourceFenceAndReplacementIdentity(t *testing.T) {
	fx := newPointTerminalRecoveryFixtureWithPlan(t, 25, true)
	first := fx.seedNewCustomerPurchase(t, "point-retry-repo-first", false)
	second := fx.seedNewCustomerPurchase(t, "point-retry-repo-second", false)
	for _, purchase := range []pointTerminalPurchase{first, second} {
		consumer, input := fx.paymentResult(t, purchase, fc.FailedPaymentStatus)
		out, err := consumer.Process(fx.f.ctx, input)
		require.NoError(t, err)
		require.Equal(t, financialcorepaymentresultuc.ProcessResultFailureRecorded, out.Result)
		fx.requireRetryOpen(t, purchase)
	}

	// In this disposable fixture only, position the pre-contract checkout TTL
	// in the past; the live contract payment deadline is deliberately unchanged.
	_, err := fx.f.admin.Exec(fx.f.ctx, `
		UPDATE bnpl.checkout_sessions SET expires_at = created_at + interval '1 microsecond'
		WHERE id=$1`, first.claim.Source.SessionID)
	require.NoError(t, err)

	tryLock := func(claim model.PointCheckoutFinancialConfirmation) error {
		return fx.withTx(func(ctx context.Context, tx repo.Tx) error {
			q := checkoutsessionrp.New().Tx(tx).(repo.PointCheckoutRetryTxQueryer)
			return q.LockPointRetrySource(ctx, claim, false)
		})
	}
	require.NoError(t, tryLock(first.claim), "the original checkout TTL no longer governs an existing contract")
	for name, mutate := range map[string]func(*model.PointCheckoutFinancialConfirmation){
		"different customer": func(c *model.PointCheckoutFinancialConfirmation) {
			c.Source.CustomerID = second.claim.Source.CustomerID
		},
		"different link": func(c *model.PointCheckoutFinancialConfirmation) {
			c.Source.PaymentLinkVersionID = model.MerchantPaymentLinkID(uuid.New())
		},
		"different point": func(c *model.PointCheckoutFinancialConfirmation) {
			c.Source.AcceptancePointID = model.MerchantAcceptancePointID(uuid.New())
		},
		"different merchant": func(c *model.PointCheckoutFinancialConfirmation) {
			c.Source.MerchantProfileID = model.MerchantProfileID(uuid.New())
		},
		"new revision":       func(c *model.PointCheckoutFinancialConfirmation) { c.ActivationRevision++ },
		"new generation":     func(c *model.PointCheckoutFinancialConfirmation) { c.Source.EvaluationGeneration++ },
		"different contract": func(c *model.PointCheckoutFinancialConfirmation) { c.ContractID = second.claim.ContractID },
		"different decision": func(c *model.PointCheckoutFinancialConfirmation) { c.DecisionID = second.claim.DecisionID },
	} {
		t.Run(name, func(t *testing.T) {
			wrong := first.claim
			mutate(&wrong)
			err := tryLock(wrong)
			require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
		})
	}
	fx.requireRetryOpen(t, first)
	fx.requireRetryOpen(t, second)

	// The actual repository transaction stores the replacement snapshot,
	// locks the source, transitions the checkout, and retains the old attempt.
	// The use-case's fresh external evidence checks are covered separately.
	key := fmt.Sprintf("bnpl:contract:%s:checkout-payment:%s", first.claim.ContractID, uuid.New())
	var replacement model.PaymentAttempt
	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		contractQ := contractrp.New().Tx(tx)
		contract, err := contractQ.LockByID(ctx, first.claim.ContractID)
		require.NoError(t, err)
		require.True(t, contract.AllowsCheckoutPaymentInitiationAt(time.Now().UTC()))
		sessionQ := checkoutsessionrp.New().Tx(tx)
		retryQ := sessionQ.(repo.PointCheckoutRetryTxQueryer)
		require.NoError(t, retryQ.LockPointRetrySource(ctx, first.claim, false))
		attemptQ := paymentattemptrp.New().Tx(tx)
		previous, err := attemptQ.LockByIDWithItems(ctx, first.attemptID)
		require.NoError(t, err)
		require.Equal(t, model.FailedPaymentAttemptState, previous.State)
		require.True(t, previous.FinancialOutcomeResolved)
		now := time.Now().UTC()
		replacement, err = attemptQ.CreateCheckoutWithItems(
			ctx,
			contract.ID,
			previous.InstallmentID,
			previous.AmountMinor,
			previous.Currency,
			previous.Channel,
			key,
			previous.RequestFingerprint,
			"",
			"",
			previous.ProviderCode,
			*previous.SuccessReturnURL,
			*previous.FailureReturnURL,
			*previous.CancelReturnURL,
			previous.Items,
			&previous.ID,
			now,
			now,
		)
		require.NoError(t, err)
		require.NotEqual(t, previous.ID, replacement.ID)
		require.Equal(t, previous.Items[0].SourceID, replacement.Items[0].SourceID)
		require.Equal(t, previous.Items[0].AmountMinor, replacement.Items[0].AmountMinor)
		_, err = sessionQ.UpdateStatus(ctx, first.claim.Source.SessionID, model.ProcessingCheckoutSessionStatus, now)
		return err
	}))

	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		attemptQ := paymentattemptrp.New().Tx(tx)
		selected, err := attemptQ.GetByInstallmentIDAndIdempotencyKeyWithItems(ctx, first.installmentID, key)
		require.NoError(t, err)
		require.Equal(t, replacement.ID, selected.ID)
		require.Equal(t, model.CreatedPaymentAttemptState, selected.State)
		firstAttempt, err := attemptQ.GetByIDWithItems(ctx, first.attemptID)
		require.NoError(t, err)
		require.Equal(t, model.FailedPaymentAttemptState, firstAttempt.State)
		require.True(t, firstAttempt.FinancialOutcomeResolved)
		return nil
	}))
	require.True(t, cerr.IsCode(tryLock(first.claim), cerr.CodeResourceNotFound), "processing source cannot authorize a different fresh retry")
	// SEP's explicit FC admission mode can fence the same source while the
	// previous attempt is still unsettled. The repository fence itself never
	// authorizes the financial command; the owning UseCase checks lineage.
	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		q := checkoutsessionrp.New().Tx(tx).(repo.PointCheckoutRetryTxQueryer)
		return q.LockPointRetrySource(ctx, first.claim, true)
	}))

	// The second, otherwise eligible source is then revoked using the real
	// Point link lifecycle writer; the historical claim remains immutable.
	require.NoError(t, tryLock(second.claim))
	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		q := merchantpaymentlinkrp.New().Tx(tx).(repo.MerchantPointPaymentLinkTxQueryer)
		_, err := q.RevokePointRoot(ctx, fx.scope, fx.publication.Link.RootLinkID, time.Now().UTC())
		return err
	}))
	require.True(t, cerr.IsCode(tryLock(second.claim), cerr.CodeResourceNotFound), "revoked source cannot authorize another attempt")
	err = fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		q := checkoutsessionrp.New().Tx(tx).(repo.PointCheckoutRetryTxQueryer)
		return q.LockPointRetrySource(ctx, first.claim, true)
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "SEP mode must not bypass revocation")
	require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
		q := checkoutsessionrp.New().Tx(tx).(repo.CheckoutSessionPointTxQueryer)
		claim, err := q.ReadPointFinancialConfirmationByContract(ctx, second.claim.ContractID)
		require.NoError(t, err)
		require.Equal(t, second.claim.CommandID, claim.CommandID)
		require.Equal(t, second.claim.Source, claim.Source)
		require.Equal(t, second.claim.Destination, claim.Destination)
		return nil
	}))
	fx.requireRetryOpen(t, second)
	var firstAttempts, secondAttempts, claims int
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `
		SELECT count(*) FILTER (WHERE contract_id=$1), count(*) FILTER (WHERE contract_id=$2)
		FROM payment_attempts WHERE contract_id IN ($1,$2)`, first.claim.ContractID, second.claim.ContractID).Scan(&firstAttempts, &secondAttempts))
	require.Equal(t, 2, firstAttempts)
	require.Equal(t, 1, secondAttempts)
	require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `
		SELECT count(*) FROM point_checkout_financial_confirmations WHERE contract_id IN ($1,$2)`, first.claim.ContractID, second.claim.ContractID).Scan(&claims))
	require.Equal(t, 2, claims)
	require.Zero(t, fx.entitlement.calls.Load())
}

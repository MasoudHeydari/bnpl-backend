//go:build development && e2e

package e2e_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	extcollection "github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
)

// Both API entrypoints reach the same real PostgreSQL claim; neither caller
// can reserve the already accepted obligation under a second root.
func TestE2E_ConcurrentSingleAndBatchCollection(t *testing.T) {
	t.Run("single-versus-batch", func(t *testing.T) { verifyConcurrentCollectionEntry(t, false) })
	t.Run("single-versus-single", func(t *testing.T) { verifyConcurrentCollectionEntry(t, true) })
}

func verifyConcurrentCollectionEntry(t *testing.T, bothSingle bool) {
	t.Helper()
	fx := activateCollectionPurchase(t)
	var installment model.InstallmentID
	var principal, before uint64
	var account model.CreditAccountID
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT i.id,i.principal_amount_minor,c.credit_account_id,a.exposure_amount_minor FROM bnpl.installments i JOIN bnpl.contracts c ON c.id=i.contract_id JOIN bnpl.credit_accounts a ON a.id=c.credit_account_id WHERE i.contract_id=$1 AND i.status IN ('scheduled','due','overdue') ORDER BY i.installment_order LIMIT 1`, fx.contractID).Scan(&installment, &principal, &account, &before))
	auth := withHeader(fx.auth, header.AuthPermissions, strings.Join([]string{permission.PaymentsStartSelf.Code, permission.PaymentsReadSelf.Code}, ","))
	single := withHeader(auth, header.IdempotencyKey, uuid.NewString())
	batch := withHeader(auth, header.IdempotencyKey, uuid.NewString())
	singlePath := fmt.Sprintf("/api/v1/contracts/%s/installments/%s/pay", fx.contractID.String(), installment.String())
	// Extra client amount must not influence the server-owned obligation.
	calls := []fakePartnerRequest{
		{method: http.MethodPost, path: singlePath, headers: single, body: `{"payment_channel":"gateway","amount_minor":1}`},
		{method: http.MethodPost, path: "/api/v1/repayment-batches", headers: batch, body: fmt.Sprintf(`{"installment_ids":[%q],"amount_minor":1}`, installment.String())},
	}
	if bothSingle {
		calls[1].path = singlePath
		calls[1].body = calls[0].body
	}
	ctx, cancel := context.WithTimeout(fx.ctx, 30*time.Second)
	defer cancel()
	ready, goTogether := make(chan struct{}, 2), make(chan struct{})
	results := make(chan int, 2)
	for _, call := range calls {
		go func() {
			request := httptest.NewRequestWithContext(ctx, call.method, call.path, strings.NewReader(call.body))
			request.Header.Set("Content-Type", "application/json")
			for key, value := range call.headers {
				request.Header.Set(key, value)
			}
			response := httptest.NewRecorder()
			ready <- struct{}{}
			select {
			case <-goTogether:
			case <-ctx.Done():
				return
			}
			fx.engine.ServeHTTP(response, request)
			results <- response.Code
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("both HTTP commands must reach the barrier")
		}
	}
	close(goTogether)
	statuses := make([]int, 0, 2)
	for i := 0; i < 2; i++ {
		select {
		case code := <-results:
			statuses = append(statuses, code)
		case <-ctx.Done():
			t.Fatal("concurrent HTTP calls did not finish")
		}
	}
	require.ElementsMatch(t, []int{http.StatusAccepted, http.StatusConflict}, statuses)

	var roots, claims, attempts int
	var root uuid.UUID
	var remoteID, status string
	var persistedTotal uint64
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batches WHERE customer_id=$1", fx.customerID).Scan(&roots))
	require.Equal(t, 1, roots)
	require.NoError(t, fx.db.QueryRow(fx.ctx, `SELECT b.id,b.financial_collection_payment_id,b.status,b.total_amount_minor FROM bnpl.repayment_batches b JOIN bnpl.repayment_batch_installment_claims c ON c.batch_id=b.id WHERE c.installment_id=$1 AND c.released_at IS NULL`, installment).Scan(&root, &remoteID, &status, &persistedTotal))
	require.Equal(t, principal, persistedTotal, "client must not override actual payable principal")
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_installment_claims WHERE installment_id=$1 AND released_at IS NULL", installment).Scan(&claims))
	require.Equal(t, 1, claims)
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.payment_attempts WHERE installment_id=$1 AND purpose='installment_repayment'", installment).Scan(&attempts))
	require.Zero(t, attempts)
	if status == "prepared" {
		auth[header.IdempotencyKey] = uuid.NewString()
		callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: "/api/v1/repayment-batches/" + root.String() + "/start", headers: auth, status: http.StatusAccepted})
	}
	remote, err := fx.fc.GetBySource(fx.ctx, root)
	require.NoError(t, err)
	require.Equal(t, remoteID, remote.CollectionPaymentID)
	require.NotEmpty(t, remote.PaymentAttemptID)
	require.NoError(t, fx.fc.SetCollectionOutcome(remoteID, extcollection.Succeeded))
	for i := 0; i < 2; i++ {
		_, err = fx.app.UseCases.RepaymentBatch.Reconcile(fx.ctx, root)
		require.NoError(t, err)
	}
	var exposure uint64
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT exposure_amount_minor FROM bnpl.credit_accounts WHERE id=$1", account).Scan(&exposure))
	require.Equal(t, before-principal, exposure)
	var settlements int
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batch_settlements WHERE batch_id=$1", root).Scan(&settlements))
	require.Equal(t, 1, settlements)
	// Paying again after authoritative posting cannot create any new root.
	auth[header.IdempotencyKey] = uuid.NewString()
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: singlePath, headers: auth, body: `{"payment_channel":"gateway"}`, status: http.StatusConflict})
	auth[header.IdempotencyKey] = uuid.NewString()
	callFakePartnerCheckout(t, fx.engine, fakePartnerRequest{method: http.MethodPost, path: "/api/v1/repayment-batches", headers: auth, body: fmt.Sprintf(`{"installment_ids":[%q]}`, installment.String()), status: http.StatusConflict})
	require.NoError(t, fx.db.QueryRow(fx.ctx, "SELECT count(*) FROM bnpl.repayment_batches WHERE customer_id=$1", fx.customerID).Scan(&roots))
	require.Equal(t, 1, roots, "already paid debt cannot create another collection")
}

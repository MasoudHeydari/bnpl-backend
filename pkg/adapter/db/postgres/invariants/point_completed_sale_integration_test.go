//go:build development && integration

package invariants

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	fc "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financialcorepaymentresultuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantuc"
)

// Exercise both real fulfillment paths on a published outletless Point. The
// fixture prepares an exact durable claim and pending contract, not a sale.
// Successful recognition must advance the checkout that merchant sales reads.
func TestPostgreSQLPointCompletedPurchaseAppearsInMerchantSales(t *testing.T) {
	for _, initialPayment := range []bool{true, false} {
		name := "merchant funding without upfront payment"
		if initialPayment {
			name = "authoritative upfront payment result"
		}

		t.Run(name, func(t *testing.T) {
			fx := newPointTerminalRecoveryFixtureWithPlan(t, 25, initialPayment, !initialPayment)
			uc := merchantuc.New(fx.f.runtime, merchantprofilerp.New(), nil, contractrp.New())
			all := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
			selected := model.MerchantOutletScope{
				Kind:      model.SelectedMerchantOutlets,
				OutletIDs: []model.ExternalOutletID{model.ExternalOutletID(uuid.New())},
			}
			readPage := func(owner model.ExternalMerchantID, scope model.MerchantOutletScope, channel model.PurchaseChannel) merchantuc.ListSalesOutput {
				t.Helper()
				out, err := uc.ListSales(fx.f.ctx, merchantuc.ListSalesInput{
					ExternalMerchantID: owner, OutletScope: scope, PurchaseChannel: channel,
					Mode: merchantuc.PaginationModePage, Offset: pagination.OffsetRequest{Limit: 1},
				})
				require.NoError(t, err)
				return out
			}
			readCursor := func() merchantuc.ListSalesOutput {
				t.Helper()
				out, err := uc.ListSales(fx.f.ctx, merchantuc.ListSalesInput{
					ExternalMerchantID: fx.scope.ExternalMerchantID, OutletScope: all,
					PurchaseChannel: model.PaymentLinkPurchaseChannel,
					Mode:            merchantuc.PaginationModeKeyset, Keyset: pagination.KeysetRequest{Limit: 1},
				})
				require.NoError(t, err)
				return out
			}

			purchase := fx.seedNewCustomerPurchase(t, "successful-point-sale", false, !initialPayment)
			_ = fx.seedNewCustomerPurchase(t, "pending-point-sale", false, !initialPayment)

			before := readPage(fx.scope.ExternalMerchantID, all, "")
			require.Empty(t, before.Sales)
			require.Zero(t, before.Page.Total)

			if initialPayment {
				payment, input := fx.paymentResult(t, purchase, fc.SucceededPaymentStatus)
				out, err := payment.Process(fx.f.ctx, input)
				require.NoError(t, err)
				require.Equal(t, financialcorepaymentresultuc.ProcessResultPaymentApplied, out.Result)
				fx.requireInitialRaceSuccess(t, purchase, input.EventOccurredAt)
				_, err = payment.Process(fx.f.ctx, input)
				require.NoError(t, err)
			} else {
				ctx := trace.WithCorrelationID(trace.WithTraceID(fx.f.ctx, "point-sales-trace"), "point-sales-correlation")
				out, err := fx.contractUC.SubmitPointCheckoutConfirmation(ctx, purchase.claim)
				require.NoError(t, err)
				require.False(t, out.PaymentRequired)
				require.Equal(t, model.ActiveContractStatus, out.Contract.Status)
				_, err = fx.contractUC.SubmitPointCheckoutConfirmation(ctx, purchase.claim)
				require.NoError(t, err)
			}

			require.Equal(t, int64(1), fx.entitlement.calls.Load(), "successful replay must not record a second entitlement")

			var checkoutState, contractState string
			var completedAt *time.Time
			var method *string
			require.NoError(t, fx.f.runtime.Pool.QueryRow(fx.f.ctx, `
				SELECT s.status, c.status, s.completed_at, s.completion_method
				FROM checkout_sessions s JOIN contracts c ON c.id=s.contract_id
				WHERE s.id=$1 AND c.id=$2 AND s.merchant_outlet_id IS NULL AND c.merchant_outlet_id IS NULL
			`, purchase.claim.Source.SessionID, purchase.claim.ContractID).Scan(&checkoutState, &contractState, &completedAt, &method))
			require.Equal(t, "active", contractState)
			assert.Equal(t, "completed", checkoutState)
			assert.NotNil(t, completedAt)
			if assert.NotNil(t, method) {
				assert.Equal(t, "automatic", *method)
			}

			page := readPage(fx.scope.ExternalMerchantID, all, model.PaymentLinkPurchaseChannel)
			assert.EqualValues(t, 1, page.Page.Total)
			cursor := readCursor()
			assert.False(t, cursor.Keyset.HasNext)
			assert.Len(t, cursor.Sales, 1)
			assert.Equal(t, page.Sales, cursor.Sales)
			if assert.Len(t, page.Sales, 1) {
				sale := page.Sales[0]
				assert.Equal(t, purchase.claim.ContractID, sale.ID)
				assert.Nil(t, sale.MerchantOutletID)
				assert.Equal(t, model.PaymentLinkPurchaseChannel, sale.PurchaseChannel)
				assert.Equal(t, model.AutomaticCheckoutCompletionMethod, sale.CompletionMethod)
				assert.EqualValues(t, 5_000_000, sale.RequestedAmountMinor)
				require.NotNil(t, sale.PointID)
				require.NotNil(t, sale.PointPlanID)
				require.NotNil(t, sale.PointPlanVersionID)
				require.NotNil(t, sale.PointFinancedAmountMinor)
				require.NotNil(t, sale.PointUpfrontReceivedMinor)
				if initialPayment {
					require.Positive(t, *sale.PointUpfrontReceivedMinor)
				} else {
					require.Zero(t, *sale.PointUpfrontReceivedMinor)
				}
				lookup, err := uc.ListSales(fx.f.ctx, merchantuc.ListSalesInput{
					ExternalMerchantID: fx.scope.ExternalMerchantID, OutletScope: all,
					ReceiptID: &sale.ID, Mode: merchantuc.PaginationModePage,
					Offset: pagination.OffsetRequest{Limit: 1},
				})
				require.NoError(t, err)
				require.Equal(t, page, lookup)
				missing := model.ContractID(uuid.New())
				notFound, err := uc.ListSales(fx.f.ctx, merchantuc.ListSalesInput{
					ExternalMerchantID: fx.scope.ExternalMerchantID, OutletScope: all,
					ReceiptID: &missing, Mode: merchantuc.PaginationModePage,
					Offset: pagination.OffsetRequest{Limit: 1},
				})
				require.NoError(t, err)
				require.Empty(t, notFound.Sales)
				require.Zero(t, notFound.Page.Total)
				if completedAt != nil {
					assert.Equal(t, completedAt.UTC(), sale.CheckoutCompletedAt.UTC())
				}
			}

			// Capture the real repository SQL and measure its read projection on
			// the same isolated synthetic purchase data. This is not a load test.
			if initialPayment {
				explainPointSaleReads(t, fx, purchase, all)
			}

			other := insertAcceptancePointProfile(t, fx.f)
			for _, hidden := range []merchantuc.ListSalesOutput{
				readPage(fx.scope.ExternalMerchantID, selected, model.PaymentLinkPurchaseChannel),
				readPage(fx.scope.ExternalMerchantID, all, model.POSPurchaseChannel),
				readPage(other.ExternalMerchantID, all, model.PaymentLinkPurchaseChannel),
			} {
				require.Empty(t, hidden.Sales)
				require.Zero(t, hidden.Page.Total)
			}

			require.NoError(t, fx.withTx(func(ctx context.Context, tx repo.Tx) error {
				linkQ := merchantpaymentlinkrp.New().Tx(tx).(repo.MerchantPointPaymentLinkTxQueryer)
				_, err := linkQ.RevokePointRoot(ctx, fx.scope, fx.publication.Link.ID, time.Now().UTC())
				return err
			}))
			after := readPage(fx.scope.ExternalMerchantID, all, model.PaymentLinkPurchaseChannel)
			require.Equal(t, page, after, "revocation must not erase a historical sale")
		})
	}
}

// pointSaleReadTrace captures exact statements and arguments for EXPLAIN; it
// never logs token values or interpolates parameters into SQL.
type pointSaleReadTrace struct {
	mu    sync.Mutex
	reads []pgx.TraceQueryStartData
}

func (tr *pointSaleReadTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(data.SQL)), "SELECT") {
		tr.mu.Lock()
		tr.reads = append(tr.reads, pgx.TraceQueryStartData{SQL: data.SQL, Args: append([]any(nil), data.Args...)})
		tr.mu.Unlock()
	}
	return ctx
}
func (*pointSaleReadTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}
func (tr *pointSaleReadTrace) take() []pgx.TraceQueryStartData {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	out := tr.reads
	tr.reads = nil
	return out
}

func explainPointSaleReads(t *testing.T, fx *pointTerminalRecoveryFixture, purchase pointTerminalPurchase, scope model.MerchantOutletScope) {
	t.Helper()
	ctx := fx.f.ctx
	tr := &pointSaleReadTrace{}
	cfg := fx.f.runtime.Config()
	cfg.ConnConfig.Tracer = tr
	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	defer func() { require.NoError(t, pool.Close()) }()
	tr.take()
	var token string
	require.NoError(t, fx.f.admin.QueryRow(ctx, `SELECT public_token FROM bnpl.merchant_payment_links WHERE id=$1`, fx.publication.Link.ID).Scan(&token))
	now := time.Now().UTC()
	queries := []struct {
		name string
		read func(context.Context, repo.Conn) error
	}{
		{"published Point resolve", func(ctx context.Context, c repo.Conn) error {
			link, e := merchantpaymentlinkrp.New().GetPublishedPointLinkByToken(ctx, c, token, now)
			if e == nil {
				require.Equal(t, fx.publication.Link.ID, link.Link.ID)
			}
			return e
		}},
		{"authenticated Point buyer session", func(ctx context.Context, c repo.Conn) error {
			row, e := checkoutsessionrp.New().ReadPublishedPointBuyerSession(ctx, c, repo.PublishedPointBuyerSessionQuery{SessionID: purchase.claim.Source.SessionID, Subject: purchase.claim.BuyerSubjectID, At: now})
			if e == nil {
				require.NotNil(t, row.Receipt)
				require.Equal(t, purchase.claim.ContractID, row.Receipt.ID)
			}
			return e
		}},
		{"merchant sale receipt lookup", func(ctx context.Context, c repo.Conn) error {
			rows, e := contractrp.New().Conn(c).ListSalesByMerchantProfileID(ctx, fx.scope.MerchantProfileID, scope, model.PaymentLinkPurchaseChannel, &purchase.claim.ContractID, pagination.KeysetRequest{Limit: 20})
			if e == nil {
				require.Len(t, rows, 1)
				require.Equal(t, purchase.claim.ContractID, rows[0].ID)
			}
			return e
		}},
	}
	for _, q := range queries {
		require.NoError(t, pool.Conn(ctx, q.read))
		reads := tr.take()
		require.Len(t, reads, 1, q.name)
		var raw json.RawMessage
		require.NoError(t, fx.f.runtime.QueryRow(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+reads[0].SQL, reads[0].Args...).Scan(&raw))
		var plan []struct {
			PlanningTime  float64 `json:"Planning Time"`
			ExecutionTime float64 `json:"Execution Time"`
			Plan          struct {
				NodeType         string  `json:"Node Type"`
				ActualRows       float64 `json:"Actual Rows"`
				SharedHitBlocks  int     `json:"Shared Hit Blocks"`
				SharedReadBlocks int     `json:"Shared Read Blocks"`
			} `json:"Plan"`
		}
		require.NoError(t, json.Unmarshal(raw, &plan))
		require.Len(t, plan, 1)
		require.NotEmpty(t, plan[0].Plan.NodeType)
		t.Logf("POINT_QUERY_EXPLAIN name=%q queries=%d planning_ms=%.3f execution_ms=%.3f rows=%.0f shared_hits=%d shared_reads=%d root=%q", q.name, len(reads), plan[0].PlanningTime, plan[0].ExecutionTime, plan[0].Plan.ActualRows, plan[0].Plan.SharedHitBlocks, plan[0].Plan.SharedReadBlocks, plan[0].Plan.NodeType)
	}
}

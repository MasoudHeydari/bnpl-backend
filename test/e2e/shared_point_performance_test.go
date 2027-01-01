//go:build development && e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	settlement "github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
)

// The normal runtime role, real repositories and actual HTTP handlers remain
// unchanged. This tracer observes the pgx protocol boundary, not SQL text
// counts inferred from source. Arguments stay private in memory for EXPLAIN.
type sharedPointPerfSQL struct {
	Connection *pgx.Conn
	SQL        string
	Args       []any
	Elapsed    time.Duration
	Rows       int64
	Select     bool
}
type sharedPointPerfKey struct{}
type sharedPointPerfTrace struct {
	active     atomic.Bool
	mu         sync.Mutex
	statements []sharedPointPerfSQL
}

func (tr *sharedPointPerfTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if !tr.active.Load() {
		return ctx
	}

	return context.WithValue(ctx, sharedPointPerfKey{}, struct {
		SQL     string
		Args    []any
		Started time.Time
	}{data.SQL, append([]any(nil), data.Args...), time.Now()})
}
func (tr *sharedPointPerfTrace) TraceQueryEnd(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryEndData) {
	rec, ok := ctx.Value(sharedPointPerfKey{}).(struct {
		SQL     string
		Args    []any
		Started time.Time
	})
	if !ok {
		return
	}

	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.statements = append(tr.statements, sharedPointPerfSQL{Connection: conn, SQL: rec.SQL, Args: rec.Args, Elapsed: time.Since(rec.Started), Rows: data.CommandTag.RowsAffected(), Select: data.CommandTag.Select()})
}
func (tr *sharedPointPerfTrace) begin() {
	tr.mu.Lock()
	tr.statements = nil
	tr.mu.Unlock()
	tr.active.Store(true)
}
func (tr *sharedPointPerfTrace) snapshot() []sharedPointPerfSQL {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return append([]sharedPointPerfSQL(nil), tr.statements...)
}

func (tr *sharedPointPerfTrace) end() []sharedPointPerfSQL {
	tr.active.Store(false)
	return tr.snapshot()
}

// pointPrepareJournalCost isolates the two newly required committed financial
// journal transactions by their exact Prepare command identity. The old
// checkout transaction budget still applies to every other transaction.
func pointPrepareJournalCost(t *testing.T, statements []sharedPointPerfSQL) (int, int) {
	t.Helper()

	const operation = "point.checkout.prepare_collection_obligation.v1"
	var commandID uuid.UUID
	for _, statement := range statements {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(statement.SQL)), "insert into financial_command_executions") &&
			len(statement.Args) > 1 && statement.Args[1] == operation {
			require.Equal(t, uuid.Nil, commandID, "one Prepare command per confirmation")
			id, ok := statement.Args[0].(uuid.UUID)
			require.True(t, ok)
			commandID = id
		}
	}
	require.NotEqual(t, uuid.Nil, commandID, "Prepare must durably record its identity")

	type transaction struct {
		journal, dispatch, result bool
		sql, locks                int
	}
	open := make(map[*pgx.Conn]*transaction)
	journalTx, journalSQL, journalLocks := 0, 0, 0
	for _, statement := range statements {
		query := strings.ToLower(strings.TrimSpace(statement.SQL))
		switch {
		case query == "begin" || strings.HasPrefix(query, "begin ") || strings.HasPrefix(query, "start transaction"):
			require.Nil(t, open[statement.Connection])
			open[statement.Connection] = &transaction{}
		case query == "commit" || query == "rollback":
			current := open[statement.Connection]
			if current == nil {
				continue
			}
			delete(open, statement.Connection)
			if !current.journal {
				continue
			}
			require.Equal(t, "commit", query, "successful Prepare journal must commit")
			journalTx++
			if journalTx == 1 {
				require.True(t, current.dispatch && !current.result, "authorization commit precedes result commit")
			} else {
				require.True(t, current.result && !current.dispatch, "authoritative result commits separately")
			}
			journalSQL += current.sql
			journalLocks += current.locks
		default:
			current := open[statement.Connection]
			if current == nil {
				continue
			}
			current.sql++
			if strings.Contains(query, "for update") || strings.Contains(query, "for no key update") || strings.Contains(query, "for share") {
				current.locks++
			}
			if len(statement.Args) == 0 || !strings.Contains(query, "financial_command_executions") {
				continue
			}
			id, ok := statement.Args[0].(uuid.UUID)
			if !ok || id != commandID {
				continue
			}
			current.journal = true
			current.dispatch = current.dispatch || strings.Contains(query, "dispatch_tokens = dispatch_tokens ||")
			current.result = current.result || strings.Contains(query, "set status = $2, result = $3")
		}
	}
	require.Empty(t, open, "all measured transactions must close")
	require.Equal(t, 2, journalTx, "exactly one authorization and one authoritative result transaction")
	require.LessOrEqual(t, journalSQL, 14, "bounded Prepare journal SQL")
	require.LessOrEqual(t, journalLocks, 7, "bounded Prepare journal locks")
	t.Logf("POINT_PREPARE_JOURNAL tx=%d sql=%d locks=%d", journalTx, journalSQL, journalLocks)

	return journalTx, journalLocks
}

type sharedPointPerfCustomer struct {
	extcustomer.ReferenceResolver
	calls *atomic.Int64
}

func (c sharedPointPerfCustomer) ResolveBySubject(ctx context.Context, in extcustomer.ResolveBySubjectInput) (extcustomer.ResolveBySubjectOutput, error) {
	c.calls.Add(1)
	return c.ReferenceResolver.ResolveBySubject(ctx, in)
}
func (c sharedPointPerfCustomer) ResolveByMobile(ctx context.Context, in extcustomer.ResolveByMobileInput) (extcustomer.ResolveByMobileOutput, error) {
	c.calls.Add(1)
	return c.ReferenceResolver.ResolveByMobile(ctx, in)
}

type sharedPointPerfMerchant struct {
	extmerchant.ReferenceClient
	extmerchant.SalesChannelReferenceClient
	calls *atomic.Int64
}

func (c sharedPointPerfMerchant) GetMerchant(ctx context.Context, id model.ExternalMerchantID) (extmerchant.MerchantRef, error) {
	c.calls.Add(1)
	return c.ReferenceClient.GetMerchant(ctx, id)
}
func (c sharedPointPerfMerchant) GetOutlet(ctx context.Context, id model.ExternalMerchantID, outlet model.ExternalOutletID) (extmerchant.OutletRef, error) {
	c.calls.Add(1)
	return c.ReferenceClient.GetOutlet(ctx, id, outlet)
}
func (c sharedPointPerfMerchant) ListMerchantOutlets(ctx context.Context, id model.ExternalMerchantID, n uint32, token string) (extmerchant.ListOutletsResult, error) {
	c.calls.Add(1)
	return c.ReferenceClient.ListMerchantOutlets(ctx, id, n, token)
}

func (c sharedPointPerfMerchant) GetSalesChannel(ctx context.Context, id model.ExternalMerchantID, channel model.ExternalSalesChannelID) (extmerchant.SalesChannelReference, error) {
	c.calls.Add(1)
	return c.SalesChannelReferenceClient.GetSalesChannel(ctx, id, channel)
}

type sharedPointPerfChannels struct {
	extmerchant.SalesChannelReferenceClient
	calls *atomic.Int64
}

func (c sharedPointPerfChannels) GetSalesChannel(ctx context.Context, id model.ExternalMerchantID, channel model.ExternalSalesChannelID) (extmerchant.SalesChannelReference, error) {
	c.calls.Add(1)
	return c.SalesChannelReferenceClient.GetSalesChannel(ctx, id, channel)
}
func (c sharedPointPerfChannels) ListSalesChannels(ctx context.Context, id model.ExternalMerchantID, n uint32, token string) (extmerchant.ListSalesChannelsResult, error) {
	c.calls.Add(1)
	return c.SalesChannelReferenceClient.ListSalesChannels(ctx, id, n, token)
}

type sharedPointPerfLegal struct {
	extmerchant.LegalReferenceClient
	calls *atomic.Int64
}

func (c sharedPointPerfLegal) GetMerchantLegalReference(ctx context.Context, id model.ExternalMerchantID, subject model.ExternalSubjectID) (extmerchant.LegalReference, error) {
	c.calls.Add(1)
	return c.LegalReferenceClient.GetMerchantLegalReference(ctx, id, subject)
}

type sharedPointPerfFC struct {
	checkoutpayment.Client
	settlement.BusinessSettlementClient
	calls             *atomic.Int64
	onDestinationRead func()
}

func (c sharedPointPerfFC) ReadSettlementDestination(ctx context.Context, id model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
	c.calls.Add(1)
	result, err := c.Client.ReadSettlementDestination(ctx, id)
	if c.onDestinationRead != nil {
		c.onDestinationRead()
	}
	return result, err
}
func (c sharedPointPerfFC) PrepareCollectionObligation(ctx context.Context, in checkoutpayment.PrepareCollectionObligationInput) (checkoutpayment.PrepareCollectionObligationResult, error) {
	c.calls.Add(1)
	return c.Client.PrepareCollectionObligation(ctx, in)
}
func (c sharedPointPerfFC) CreateCheckoutPayment(ctx context.Context, in checkoutpayment.CreateCheckoutPaymentInput) (checkoutpayment.CreateCheckoutPaymentResult, error) {
	c.calls.Add(1)
	return c.Client.CreateCheckoutPayment(ctx, in)
}
func (c sharedPointPerfFC) GetPaymentStatus(ctx context.Context, in checkoutpayment.GetPaymentStatusInput) (checkoutpayment.GetPaymentStatusResult, error) {
	c.calls.Add(1)
	return c.Client.GetPaymentStatus(ctx, in)
}
func (c sharedPointPerfFC) RecordMerchantEntitlement(ctx context.Context, in checkoutpayment.RecordMerchantEntitlementInput) (checkoutpayment.RecordMerchantEntitlementResult, error) {
	c.calls.Add(1)
	return c.Client.RecordMerchantEntitlement(ctx, in)
}

// TestE2E_SharedPointReadPerformanceMatrix incrementally grows actual governed
// catalog and accepted Annex state on a disposable PostgreSQL instance. Setup
// uses the existing fixture for one initial Point and then real HTTP commands;
// measured operations never use fixture SQL or a substitute policy engine.
// "first" means first sample at the current cardinality, not guaranteed cold
// PostgreSQL/OS cache. Later samples use the same live pool.
func TestE2E_SharedPointReadPerformanceMatrix(t *testing.T) {
	fx := activatePublishedPointLinkFixture(t, "pay_in_4_upfront")
	ctx := fakeProviderCheckoutContext(t)
	app := fx.app
	db := fx.db
	originalPool, ok := app.Pool.(*postgres.Pool)
	require.True(t, ok)
	cfg := originalPool.Pool.Config().Copy()
	tr := &sharedPointPerfTrace{}
	cfg.ConnConfig.Tracer = tr
	normal, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	originalUseCases, originalExternal := app.UseCases, app.External
	t.Cleanup(func() {
		app.Pool = originalPool
		app.UseCases = originalUseCases
		app.External = originalExternal
		normal.Close()
	})
	var customerRPC, merchantRPC, channelRPC, legalRPC, financialRPC atomic.Int64
	var preflightObservation func()
	app.Pool = &postgres.Pool{Pool: normal}
	app.External.CustomerResolver = sharedPointPerfCustomer{app.External.CustomerResolver, &customerRPC}
	app.External.MerchantReferenceClient = sharedPointPerfMerchant{ReferenceClient: app.External.MerchantReferenceClient, SalesChannelReferenceClient: app.External.MerchantSalesChannels, calls: &merchantRPC}
	app.External.MerchantSalesChannels = sharedPointPerfChannels{app.External.MerchantSalesChannels, &channelRPC}
	app.External.MerchantLegalReferenceClient = sharedPointPerfLegal{app.External.MerchantLegalReferenceClient, &legalRPC}
	app.External.CheckoutPaymentClient = sharedPointPerfFC{Client: app.External.CheckoutPaymentClient, BusinessSettlementClient: fx.fc, calls: &financialRPC, onDestinationRead: func() {
		if preflightObservation != nil {
			preflightObservation()
		}
	}}
	app.UseCases, err = app.NewUseCases()
	require.NoError(t, err)
	router := newFakeProviderEngine(t, app)
	client := onboardingHTTP{t: t, router: router}
	manager := localFakeProviderActor(permission.MerchantParticipationsSubmitMerchant, permission.MerchantParticipationsReadMerchant, permission.AgreementsReadMerchant, permission.MerchantPaymentLinksManageMerchant, permission.ContractsReadMerchant)
	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	mh := onboardingWorkspaceHeaders(manager, fx.merchant, scope)
	admin := onboardingCommand(localFakeProviderActor(permission.FinancingPlansManageAny))
	var draft model.MerchantOnboardingDraftID
	require.NoError(t, db.QueryRow(ctx, `SELECT id FROM bnpl.merchant_onboarding_drafts WHERE external_merchant_id=$1 ORDER BY updated_at DESC LIMIT 1`, fx.merchant).Scan(&draft))
	applicationPath := "/merchant/onboarding/applications/" + draft.String()
	reference, err := app.External.MerchantReferenceClient.GetMerchant(ctx, fx.merchant)
	require.NoError(t, err)
	signer := localFakeProviderActor(permission.AgreementsAcceptMerchant)
	signer.SubjectID = model.SubjectID(reference.ContractingSubjectID.UUID())
	sh := onboardingWorkspaceHeaders(signer, fx.merchant, scope)
	codes := []string{"pay_in_4_upfront"}
	for i := 1; i < 50; i++ {
		codes = append(codes, fmt.Sprintf("perf_shared_%02d", i))
	}
	codeJSON, err := json.Marshal(codes)
	require.NoError(t, err)
	seedAnnexPolicy(t, ctx, app, "global", "*", configuredcheckout.FamilyCode, strings.Replace(fakeProviderCheckoutPolicyJSON, `["pay_in_4_upfront"]`, string(codeJSON), 1))
	buyer := prepareFakeProviderCheckoutCreditWithPolicy(ctx, t, app, db, fx.profile, false)
	auth := authHeaders(buyer.subjectID, permission.CheckoutSessionsReadSelf.Code, permission.CheckoutSessionsStartSelf.Code)
	base := "/api/v1/payment-links/"
	activeCount := 1
	var receipt model.ContractID
	type measurement struct {
		statements []sharedPointPerfSQL
		elapsed    time.Duration
		poolAfter  *pgxpool.Stat
		counts     [5]int64
	}
	report := func(catalog, active, sample int, label string, poolBefore *pgxpool.Stat, measured measurement) {
		t.Helper()
		statements, elapsed, poolAfter, counts := measured.statements, measured.elapsed, measured.poolAfter, measured.counts
		begin, commit, rollback, locks, sqlCount := 0, 0, 0, 0, 0
		var sqlTime time.Duration
		var returnedRows int64
		frequencies := map[string]int{}
		for _, q := range statements {
			text := strings.ToLower(strings.TrimSpace(q.SQL))
			switch {
			case text == "begin" || strings.HasPrefix(text, "begin ") || strings.HasPrefix(text, "start transaction"):
				begin++
			case text == "commit":
				commit++
			case text == "rollback":
				rollback++
			default:
				sqlCount++
				frequencies[strings.Join(strings.Fields(text), " ")]++
				if q.Select {
					returnedRows += q.Rows
				}
			}
			if strings.Contains(text, "for update") || strings.Contains(text, "for no key update") || strings.Contains(text, "for share") {
				locks++
			}
			sqlTime += q.Elapsed
		}
		require.NotEmpty(t, statements, label)
		totalRPC := counts[0] + counts[1] + counts[2] + counts[3] + counts[4]
		t.Logf("POINT_PERF catalog=%d active=%d sample=%d op=%q sql=%d begin=%d commit=%d rollback=%d lock_statements=%d select_command_rows=%d rpc=%d customer_rpc=%d merchant_rpc=%d channel_rpc=%d legal_rpc=%d financial_rpc=%d elapsed_ms=%.3f sum_sql_ms=%.3f acquire_count=%d acquire_ms=%.3f empty_acquire_wait_ms=%.3f", catalog, active, sample, label, sqlCount, begin, commit, rollback, locks, returnedRows, totalRPC, counts[0], counts[1], counts[2], counts[3], counts[4], float64(elapsed)/float64(time.Millisecond), float64(sqlTime)/float64(time.Millisecond), poolAfter.AcquireCount()-poolBefore.AcquireCount(), float64(poolAfter.AcquireDuration()-poolBefore.AcquireDuration())/float64(time.Millisecond), float64(poolAfter.EmptyAcquireWaitTime()-poolBefore.EmptyAcquireWaitTime())/float64(time.Millisecond))
		// Bound query and provider fanout independently of catalog cardinality.
		// Timing is recorded, not asserted, because host scheduling varies.
		type budget struct {
			sql, transactions, locks int
			rpc                      int64
		}
		limits := map[string]budget{
			"selectable_catalog":    {36, 1, 4, 0},
			"wizard":                {100, 5, 22, 5},
			"public_resolve":        {4, 0, 0, 0},
			"checkout_create":       {12, 1, 4, 1},
			"checkout_get_before":   {66, 1, 14, 1},
			"checkout_select":       {120, 1, 20, 1},
			"checkout_get_after":    {72, 1, 14, 1},
			"confirm_preflight":     {66, 5, 16, 6},
			"confirm":               {265, 12, 64, 8},
			"merchant_sale_receipt": {3, 0, 0, 0},
		}
		limit, exists := limits[label]
		require.True(t, exists, "missing performance budget for %s", label)
		require.LessOrEqual(t, sqlCount, limit.sql, "%s SQL budget", label)
		journalTx, journalLocks := 0, 0
		if label == "confirm" {
			journalTx, journalLocks = pointPrepareJournalCost(t, statements)
		}
		require.LessOrEqual(t, begin-journalTx, limit.transactions, "%s non-journal transaction budget", label)
		require.LessOrEqual(t, locks-journalLocks, limit.locks, "%s non-journal lock statement budget", label)
		require.LessOrEqual(t, totalRPC, limit.rpc, "%s provider RPC budget", label)
		// Report repeated statement templates without parameter values. The
		// measured pgx command rows are not PostgreSQL planner rows scanned.
		if sample == 0 {
			ordered := make([]string, 0, len(frequencies))
			for query := range frequencies {
				ordered = append(ordered, query)
			}
			sort.Slice(ordered, func(i, j int) bool {
				if frequencies[ordered[i]] == frequencies[ordered[j]] {
					return ordered[i] < ordered[j]
				}
				return frequencies[ordered[i]] > frequencies[ordered[j]]
			})
			for _, query := range ordered[:min(5, len(ordered))] {
				t.Logf("POINT_PERF_HOT catalog=%d active=%d op=%q count=%d sql_template=%q", catalog, active, label, frequencies[query], query)
			}
		}
	}
	measure := func(catalog, active, sample int, label string, fn func()) []sharedPointPerfSQL {
		t.Helper()
		for _, calls := range []*atomic.Int64{&customerRPC, &merchantRPC, &channelRPC, &legalRPC, &financialRPC} {
			calls.Store(0)
		}
		poolBefore := normal.Stat()
		tr.begin()
		started := time.Now()
		capture := func(statements []sharedPointPerfSQL) measurement {
			return measurement{statements: statements, elapsed: time.Since(started), poolAfter: normal.Stat(),
				counts: [5]int64{customerRPC.Load(), merchantRPC.Load(), channelRPC.Load(), legalRPC.Load(), financialRPC.Load()}}
		}
		var preflight *measurement
		if label == "confirm" {
			// First successful readiness observation is the explicit boundary
			// before the final local admission transaction. No sleeps or
			// alternate implementation change the real request.
			preflightObservation = func() {
				if preflight == nil {
					observed := capture(tr.snapshot())
					preflight = &observed
				}
			}
		}
		fn()
		finished := capture(tr.end())
		preflightObservation = nil
		if label == "confirm" {
			require.NotNil(t, preflight, "Confirm must reach the real FC destination observation")
			report(catalog, active, sample, "confirm_preflight", poolBefore, *preflight)
		}
		report(catalog, active, sample, label, poolBefore, finished)
		return finished.statements
	}
	catalogCount := func() int {
		var n int
		require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.financing_plans WHERE status='active' AND catalog_visible AND catalog_requestable`).Scan(&n))
		return n
	}
	explain := func(label string, catalog, active int, statements []sharedPointPerfSQL) {
		t.Helper()
		var chosen *sharedPointPerfSQL
		for i := range statements {
			q := &statements[i]
			lower := strings.ToLower(strings.TrimSpace(q.SQL))
			if !(strings.HasPrefix(lower, "select") || strings.HasPrefix(lower, "with")) || strings.Contains(lower, "for update") || strings.Contains(lower, "for no key update") || strings.Contains(lower, "insert ") || strings.Contains(lower, "update ") || strings.Contains(lower, "delete ") {
				continue
			}
			if chosen == nil || q.Elapsed > chosen.Elapsed {
				chosen = q
			}
		}
		if chosen == nil {
			t.Logf("POINT_PERF_EXPLAIN op=%q no read-only candidate", label)
			return
		}
		var raw []byte
		err := normal.QueryRow(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+chosen.SQL, chosen.Args...).Scan(&raw)
		require.NoError(t, err, label)
		var rows []struct {
			Plan      map[string]any `json:"Plan"`
			Planning  float64        `json:"Planning Time"`
			Execution float64        `json:"Execution Time"`
		}
		require.NoError(t, json.Unmarshal(raw, &rows))
		require.Len(t, rows, 1)
		row := rows[0]
		t.Logf("POINT_PERF_EXPLAIN catalog=%d active=%d op=%q root=%v rows=%v shared_hit=%v shared_read=%v planning_ms=%.3f execution_ms=%.3f", catalog, active, label, row.Plan["Node Type"], row.Plan["Actual Rows"], row.Plan["Shared Hit Blocks"], row.Plan["Shared Read Blocks"], row.Planning, row.Execution)
	}
	for _, target := range []int{1, 5, 10, 50} {
		var added []model.FinancingPlanVersionID
		for i := activeCount; i < target; i++ {
			var plan struct {
				Data struct {
					ID model.FinancingPlanID `json:"id"`
				}
			}
			client.decode(client.post("/admin/financing-plans", withNewCommand(admin), map[string]any{"code": codes[i], "name": codes[i], "credit_kind": model.PayInInstallmentsCreditKind, "catalog_visible": true, "catalog_requestable": true}, http.StatusCreated), &plan)
			path := "/admin/financing-plans/" + plan.Data.ID.String()
			var version struct {
				Data struct {
					ID model.FinancingPlanVersionID `json:"id"`
				}
			}
			client.decode(client.post(path+"/versions", withNewCommand(admin), map[string]any{"installment_count": 4, "initial_payment_required": true}, http.StatusCreated), &version)
			vp := path + "/versions/" + version.Data.ID.String()
			client.post(vp+"/publish", withNewCommand(admin), nil, http.StatusOK)
			client.post(vp+"/activate", withNewCommand(admin), nil, http.StatusOK)
			added = append(added, version.Data.ID)
		}
		n := catalogCount()
		// Catalog size is measured before adding the new plans to the Point.
		for sample := 0; sample < 3; sample++ {
			measure(n, activeCount, sample, "selectable_catalog", func() {
				client.post(applicationPath+"/financing-plans", withNewCommand(mh), map[string]any{"financing_plan_version_ids": []model.FinancingPlanVersionID{fx.planVersion}}, http.StatusOK)
			})
		}
		if len(added) > 0 {
			client.post(applicationPath+"/financing-plans", withNewCommand(mh), map[string]any{"financing_plan_version_ids": added}, http.StatusOK)
			var issued struct {
				Data struct {
					Wizard     wireOnboardingStatus `json:"onboarding_status"`
					WaitingFor string               `json:"waiting_for"`
				}
			}
			client.decode(client.post(applicationPath+"/advance", mh, nil, http.StatusOK), &issued)
			require.Equal(t, "annex_consent", issued.Data.WaitingFor)
			remaining := map[model.FinancingPlanVersionID]bool{}
			for _, id := range added {
				remaining[id] = true
			}
			for _, doc := range issued.Data.Wizard.Points[0].Annexes {
				if doc.PlanVersionID == nil || !remaining[*doc.PlanVersionID] {
					continue
				}
				client.post("/merchant/acceptance-point-annexes/"+doc.ID.String()+"/accept", withNewCommand(sh), map[string]any{"accepted": true, "template_id": doc.TemplateID, "template_version": doc.TemplateVersion, "document_sha256": doc.Digest}, http.StatusOK)
				delete(remaining, *doc.PlanVersionID)
			}
			require.Empty(t, remaining)
			client.post(applicationPath+"/advance", mh, nil, http.StatusOK)
			activeCount = target
		}
		var live int
		require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.point_live_plan_evidence($1,$2,now())`, fx.point, fx.revision).Scan(&live))
		require.Equal(t, target, live)
		for sample := 0; sample < 3; sample++ {
			reads := measure(n, live, sample, "wizard", func() {
				callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodGet, path: "/api/v1/merchant/onboarding/status", headers: mh, status: http.StatusOK})
			})
			if sample == 0 {
				explain("wizard", n, live, reads)
			}
			reads = measure(n, live, sample, "public_resolve", func() {
				callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: base + fx.publicToken, status: http.StatusOK})
			})
			if sample == 0 {
				explain("public_resolve", n, live, reads)
			}
			var session, selected paymentLinkAcceptanceData
			key := withNewCommand(auth)
			measure(n, live, sample, "checkout_create", func() {
				session = callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPost, path: base + fx.publicToken + "/checkout-sessions", auth: key, status: http.StatusCreated, body: `{"requested_amount_minor":10000000,"currency":"IRR"}`})
			})
			path := base + "checkout-sessions/" + session.Token
			reads = measure(n, live, sample, "checkout_get_before", func() {
				out := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, auth: auth, status: http.StatusOK})
				require.Len(t, out.CreditOptions, live)
			})
			if sample == 0 {
				explain("checkout_get_before", n, live, reads)
			}
			measure(n, live, sample, "checkout_select", func() {
				selected = callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodPut, path: path + "/selection", auth: auth, status: http.StatusOK, body: fmt.Sprintf(`{"financing_plan_version_id":%q,"expected_evaluation_generation":%d}`, fx.planVersion.String(), session.EvaluationGeneration)})
				require.NotNil(t, selected.Offer)
			})
			measure(n, live, sample, "checkout_get_after", func() {
				out := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, auth: auth, status: http.StatusOK})
				require.NotNil(t, out.Offer)
			})
			if sample == 0 {
				measure(n, live, sample, "confirm", func() {
					confirmed := confirmFakeProviderCheckout(t, router, db, withNewCommand(auth), session.Token, path, selected.EvaluationGeneration)
					require.True(t, confirmed.PaymentRequired)
				})
				var intent string
				require.NoError(t, db.QueryRow(ctx, `SELECT p.financial_payment_intent_id FROM bnpl.checkout_sessions s JOIN bnpl.payment_attempts p ON p.contract_id=s.contract_id WHERE s.public_token=$1`, session.Token).Scan(&intent))
				require.NoError(t, fx.fc.SetCheckoutOutcome(intent, checkoutpayment.SucceededPaymentStatus))
				registry, err := app.RegisterConsumers()
				require.NoError(t, err)
				topic := app.Config.PaymentResultsTopic()
				publisher := fakeProviderPaymentPublisher(func(c context.Context, d string, msg messaging.Message) error { return registry.Handle(c, msg) })
				require.NoError(t, fx.fc.PublishPaymentResult(ctx, publisher, topic, intent))
				result := callPaymentLinkAcceptance(t, router, paymentLinkAcceptanceRequest{method: http.MethodGet, path: path, auth: auth, status: http.StatusOK})
				require.NotNil(t, result.Receipt)
				receipt = result.Receipt.ID
			}
			reads = measure(n, live, sample, "merchant_sale_receipt", func() {
				callFakePartnerCheckout(t, router, fakePartnerRequest{method: http.MethodGet, path: "/api/v1/merchant/sales?receipt_id=" + receipt.String(), headers: mh, status: http.StatusOK})
			})
			if sample == 0 {
				explain("merchant_sale_receipt", n, live, reads)
			}
		}
	}
}

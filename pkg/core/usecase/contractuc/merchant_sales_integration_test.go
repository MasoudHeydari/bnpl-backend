//go:build development && integration

package contractuc

import (
	"crypto/rand"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantuc"
)

type merchantSalesFixture struct {
	*activationFixture
	merchant model.MerchantProfileID
	external model.ExternalMerchantID
	outlet   model.MerchantOutletID
	selected model.ExternalOutletID
	pos      model.MerchantOutletID
	onlineID model.MerchantTerminalID
	posID    model.MerchantTerminalID
	presence model.MerchantPresenceID
	remote   model.ExternalMerchantPresenceID
	link     model.MerchantPaymentLinkID
}

func newMerchantSalesFixture(t *testing.T) merchantSalesFixture {
	t.Helper()

	f := merchantSalesFixture{
		activationFixture: newActivationFixture(t, true),
		outlet:            model.MerchantOutletID(uuid.New()),
		selected:          model.ExternalOutletID(uuid.New()),
		pos:               model.MerchantOutletID(uuid.New()),
		onlineID:          model.MerchantTerminalID(uuid.New()),
		posID:             model.MerchantTerminalID(uuid.New()),
		presence:          model.MerchantPresenceID(uuid.New()),
		remote:            model.ExternalMerchantPresenceID(uuid.New()),
		link:              model.MerchantPaymentLinkID(uuid.New()),
	}

	err := f.pool.Pool.QueryRow(f.ctx, `
SELECT m.id, m.external_merchant_id FROM merchant_profiles m
JOIN contracts c ON c.merchant_profile_id = m.id WHERE c.id = $1`, f.contract).Scan(&f.merchant, &f.external)
	require.NoError(t, err)
	f.exec(
		t,
		`
INSERT INTO merchant_outlets(id, merchant_profile_id, external_merchant_id, external_outlet_id, status, presences, jurisdiction)
VALUES ($1, $2, $3, $4, 'active', '["VIRTUAL"]', 'IR'),
       ($5, $2, $3, $6, 'active', '["PHYSICAL"]', 'IR')`,
		f.outlet,
		f.merchant,
		f.external,
		f.selected,
		f.pos,
		model.ExternalOutletID(uuid.New()),
	)
	f.exec(
		t,
		`
INSERT INTO merchant_terminals(id, merchant_outlet_id, external_merchant_id, terminal_id, channel, status)
VALUES ($1, $2, $3, 1, 'online', 'active'), ($4, $5, $3, 2, 'pos', 'active')`,
		f.onlineID,
		f.outlet,
		f.external,
		f.posID,
		f.pos,
	)
	f.exec(
		t,
		`
INSERT INTO merchant_presences(id, merchant_profile_id, merchant_outlet_id, external_merchant_id, external_outlet_id,
                               external_presence_id, kind, status, aggregate_version)
VALUES ($1, $2, $3, $4, $5, $6, 'VIRTUAL', 'ACTIVE', 1)`,
		f.presence,
		f.merchant,
		f.outlet,
		f.external,
		f.selected,
		f.remote,
	)

	f.insertLinkVersion(t, f.link, nil, 1)
	return f
}

func (f merchantSalesFixture) insertLinkVersion(t *testing.T, id model.MerchantPaymentLinkID, previous *model.MerchantPaymentLinkID, version int) {
	t.Helper()

	token, err := merchantpaymentlink.GeneratePublicToken(rand.Reader)
	require.NoError(t, err)
	f.exec(
		t,
		`
INSERT INTO merchant_payment_links(id, merchant_profile_id, merchant_outlet_id, merchant_presence_id, external_merchant_id,
                                  external_outlet_id, external_presence_id, public_token, root_link_id, previous_link_id,
                                  version, status, valid_from)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'active', now())`,
		id,
		f.merchant,
		f.outlet,
		f.presence,
		f.external,
		f.selected,
		f.remote,
		token,
		f.link,
		previous,
		version,
	)
}

type merchantSaleFixtureInput struct {
	channel    model.PurchaseChannel
	contract   model.ContractStatus
	checkout   model.CheckoutSessionStatus
	remaining  int
	completion model.CheckoutCompletionMethod
}

func (f merchantSalesFixture) insertSaleContract(t *testing.T, input merchantSaleFixtureInput, createdAt time.Time) model.ContractID {
	t.Helper()

	customerID := model.CustomerID(uuid.New())
	accountID := model.CreditAccountID(uuid.New())
	decisionID := model.DecisionID(uuid.New())
	f.exec(
		t,
		`
WITH owner AS (INSERT INTO credit_owners(national_code)
    VALUES (lpad((floor(random()*10000000000)::bigint)::text,10,'0')) RETURNING id)
INSERT INTO customer_profiles(id,external_subject_id,external_customer_id,credit_owner_id,jurisdiction,status)
SELECT $1,$2,$3,id,'IR','active' FROM owner`,
		customerID,
		uuid.New(),
		uuid.New(),
	)
	f.exec(t, `INSERT INTO credit_accounts(id,customer_id,currency,status,effective_from)
VALUES($1,$2,'IRR','active',now())`, accountID, customerID)
	f.exec(
		t,
		`
INSERT INTO decisions(id, type, target_type, target_id, outcome, reason_codes, policy_id, policy_version, jurisdiction, actor_type,
                      decided_at,idempotency_key,idempotency_fingerprint)
SELECT $1, type, target_type, $4, outcome, reason_codes, policy_id, policy_version, jurisdiction, actor_type,
       decided_at,$2,idempotency_fingerprint FROM decisions WHERE id = $3`,
		decisionID,
		uuid.NewString(),
		f.decision,
		customerID.UUID(),
	)

	outlet := f.outlet
	if input.channel == model.POSPurchaseChannel {
		outlet = f.pos
	}

	id := model.ContractID(uuid.New())
	f.exec(
		t,
		`
INSERT INTO contracts(id, decision_id, checkout_key, customer_id, credit_account_id, merchant_profile_id, merchant_outlet_id,
                      purchase_channel, credit_kind, financing_plan_version_id, financing_plan_code, agreement_id,
                      agreement_template_id, agreement_template_version, currency, requested_amount_minor,
                      approved_financed_amount_minor, installment_count, payable_now_amount_minor, remaining_principal_amount_minor,
                      status, expires_at, activated_at, completed_at, canceled_at, created_at, updated_at)
SELECT $1,$2,$3,$10,$11,merchant_profile_id,$4,$5,credit_kind,financing_plan_version_id,
       financing_plan_code,agreement_id,agreement_template_id,agreement_template_version,currency,
       100,100,2,0,$6,$7,$8::timestamptz+interval '1 day',
       CASE WHEN $7 NOT IN ('payment_pending','canceled','expired') THEN $8::timestamptz + interval '1 minute' END,
       CASE WHEN $7 = 'completed' THEN $8::timestamptz + interval '1 day' END,
       CASE WHEN $7 = 'canceled' THEN $8::timestamptz + interval '2 minutes' END,$8,$8
FROM contracts WHERE id = $9`,
		id,
		decisionID,
		uuid.NewString(),
		outlet,
		input.channel,
		input.remaining,
		input.contract,
		createdAt,
		f.contract,
		customerID,
		accountID,
	)

	return id
}

func (f merchantSalesFixture) insertSaleCheckout(t *testing.T, id model.ContractID, input merchantSaleFixtureInput, createdAt time.Time) {
	t.Helper()

	var terminal *model.MerchantTerminalID
	var link *model.MerchantPaymentLinkID
	origin := "external_partner"
	switch input.channel {
	case model.PaymentLinkPurchaseChannel:
		link = &f.link
		origin = "internal"

	case model.POSPurchaseChannel:
		terminal = &f.posID

	default:
		terminal = &f.onlineID
	}

	f.exec(
		t,
		`
INSERT INTO checkout_sessions(merchant_profile_id, merchant_outlet_id, customer_id, purchase_channel, merchant_terminal_id,
                              merchant_payment_link_id, idempotency_key, merchant_order_id, customer_reference, public_token,
                              origin, return_destination, return_url, merchant_state, requested_amount_minor, currency,
                              status, expires_at, decision_id, contract_id, verification_pending_at, verification_deadline_at,
                              verification_policy_version, completion_method, merchant_verified_at, merchant_verified_terminal_id,
                              cancellation_pending_at, completed_at, canceled_at, cancellation_reason, created_at, updated_at)
SELECT merchant_profile_id,merchant_outlet_id,customer_id,purchase_channel,$1,$2,$3,$4,'',
       'cs_' || md5(random()::text) || md5(random()::text),$5,'default','https://merchant.example/return','',
       requested_amount_minor,currency,$6,$7::timestamptz+interval '1 day',decision_id,
       CASE WHEN $6='unavailable' THEN NULL ELSE id END,
       CASE WHEN $6 IN ('verify_pending','cancellation_pending') OR $8 = 'merchant_verified' THEN $7::timestamptz+interval '1 minute' END,
       CASE WHEN $6 IN ('verify_pending','cancellation_pending') OR $8 = 'merchant_verified' THEN $7::timestamptz+interval '5 minutes' END,
       CASE WHEN $6 IN ('verify_pending','cancellation_pending') OR $8 = 'merchant_verified' THEN 'fixture-policy' END,
       NULLIF($8,''),
       CASE WHEN $8 = 'merchant_verified' THEN $7::timestamptz+interval '2 minutes' END,
       CASE WHEN $8 = 'merchant_verified' THEN $1::uuid END,
       CASE WHEN $6 = 'cancellation_pending' THEN $7::timestamptz+interval '5 minutes' END,
       CASE WHEN $6 = 'completed' THEN $7::timestamptz+interval '2 minutes' END,
       CASE WHEN $6 = 'canceled' THEN $7::timestamptz+interval '2 minutes' END,
       CASE WHEN $6 = 'canceled' THEN 'technical_failure' END,
       $7,$7
FROM contracts WHERE id = $9`,
		terminal,
		link,
		uuid.NewString(),
		uuid.NewString(),
		origin,
		input.checkout,
		createdAt,
		input.completion,
		id,
	)
}

func TestPostgreSQLMerchantSalesUsesHistoricalCheckoutEvidence(t *testing.T) {
	f := newMerchantSalesFixture(t)
	createdAt := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	all := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	selected := model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets, OutletIDs: []model.ExternalOutletID{f.selected}}
	none := model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets}

	tcs := []struct {
		name  string
		input merchantSaleFixtureInput
		sold  bool
	}{
		{"payment link", merchantSaleFixtureInput{model.PaymentLinkPurchaseChannel, model.ActiveContractStatus, model.CompletedCheckoutSessionStatus, 100, model.AutomaticCheckoutCompletionMethod}, true},
		{"online partially repaid", merchantSaleFixtureInput{model.OnlinePurchaseChannel, model.ActiveContractStatus, model.CompletedCheckoutSessionStatus, 65, model.MerchantVerifiedCheckoutCompletionMethod}, true},
		{"pos fully repaid", merchantSaleFixtureInput{model.POSPurchaseChannel, model.CompletedContractStatus, model.CompletedCheckoutSessionStatus, 0, model.MerchantVerifiedCheckoutCompletionMethod}, true},
		{"defaulted", merchantSaleFixtureInput{model.PaymentLinkPurchaseChannel, model.DefaultedContractStatus, model.CompletedCheckoutSessionStatus, 50, model.AutomaticCheckoutCompletionMethod}, true},
		{"pending payment", merchantSaleFixtureInput{model.POSPurchaseChannel, model.PaymentPendingContractStatus, model.ProcessingCheckoutSessionStatus, 100, ""}, false},
		{"failed payment", merchantSaleFixtureInput{model.OnlinePurchaseChannel, model.CanceledContractStatus, model.CanceledCheckoutSessionStatus, 100, ""}, false},
		{"expired", merchantSaleFixtureInput{model.OnlinePurchaseChannel, model.ExpiredContractStatus, model.ExpiredCheckoutSessionStatus, 100, ""}, false},
		{"unavailable", merchantSaleFixtureInput{model.OnlinePurchaseChannel, model.ActiveContractStatus, model.UnavailableCheckoutSessionStatus, 100, ""}, false},
		{"verify pending", merchantSaleFixtureInput{model.OnlinePurchaseChannel, model.ActiveContractStatus, model.VerifyPendingCheckoutSessionStatus, 100, ""}, false},
		{"accepted verify timeout", merchantSaleFixtureInput{model.POSPurchaseChannel, model.ActiveContractStatus, model.CancellationPendingCheckoutSessionStatus, 100, ""}, false},
	}
	expected := make(map[model.ContractID]merchantSaleFixtureInput)
	for i, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			// Give successful rows tied creation timestamps to exercise ID as
			// the keyset tiebreaker and relative order of both pagination modes.
			at := createdAt.Add(time.Duration(i/2) * time.Minute)
			id := f.insertSaleContract(t, tc.input, at)
			f.insertSaleCheckout(t, id, tc.input, at)
			if !tc.sold {
				return
			}

			if tc.input.channel == model.POSPurchaseChannel {
				f.insertSaleCheckout(t, id, tc.input, at.Add(time.Second))
			}

			expected[id] = tc.input
		})
	}

	uc := merchantuc.New(f.pool, merchantprofilerp.New(), nil, contractrp.New())
	read := func(t *testing.T, input merchantuc.ListSalesInput) merchantuc.ListSalesOutput {
		t.Helper()
		input.ExternalMerchantID = f.external
		out, err := uc.ListSales(f.ctx, input)
		require.NoError(t, err)

		return out
	}
	readPage := func(t *testing.T, scope model.MerchantOutletScope, channel model.PurchaseChannel, page pagination.OffsetRequest) merchantuc.ListSalesOutput {
		t.Helper()

		return read(t, merchantuc.ListSalesInput{
			OutletScope: scope, PurchaseChannel: channel, Mode: merchantuc.PaginationModePage, Offset: page,
		})
	}
	readCursor := func(t *testing.T, cursor pagination.KeysetRequest) merchantuc.ListSalesOutput {
		t.Helper()

		return read(t, merchantuc.ListSalesInput{
			OutletScope: all, Mode: merchantuc.PaginationModeKeyset, Keyset: cursor,
		})
	}
	allRows := readPage(t, all, "", pagination.OffsetRequest{Limit: 20})
	require.EqualValues(t, len(expected), allRows.Page.Total)
	require.Len(t, allRows.Sales, len(expected))

	seen := make(map[model.ContractID]bool)
	for _, row := range allRows.Sales {
		want, ok := expected[row.ID]
		require.True(t, ok, "unsuccessful or checkout-less contract was reported")
		require.False(t, seen[row.ID], "duplicate sale")
		seen[row.ID] = true
		require.Equal(t, want.channel, row.PurchaseChannel)
		require.Equal(t, want.contract, row.Status)
		require.EqualValues(t, 100, row.RequestedAmountMinor)
		require.EqualValues(t, want.remaining, row.RemainingPrincipalAmountMinor)
		require.Equal(t, want.completion, row.CompletionMethod)
		require.Equal(t, row.CreatedAt.Add(2*time.Minute), row.CheckoutCompletedAt)
	}

	t.Run("filter scope channel and page totals", func(t *testing.T) {
		filters := []struct {
			scope   model.MerchantOutletScope
			channel model.PurchaseChannel
			total   int64
		}{
			{all, model.PaymentLinkPurchaseChannel, 2},
			{all, model.OnlinePurchaseChannel, 1},
			{all, model.POSPurchaseChannel, 1},
			{selected, "", 3},
			{selected, model.POSPurchaseChannel, 0},
			{none, "", 0},
		}
		for _, filter := range filters {
			out := readPage(t, filter.scope, filter.channel, pagination.OffsetRequest{Limit: 20})
			require.Equal(t, filter.total, out.Page.Total)
			require.Len(t, out.Sales, int(filter.total))
		}
	})

	t.Run("offset and stable keyset order", func(t *testing.T) {
		first := readCursor(t, pagination.KeysetRequest{Limit: 2})
		require.True(t, first.Keyset.HasNext)
		require.Equal(t, allRows.Sales[:2], first.Sales)
		second := readCursor(t, pagination.KeysetRequest{
			Limit:          2,
			AfterID:        *first.Keyset.NextAfterID,
			AfterCreatedAt: *first.Keyset.NextAfterCreatedAt,
		})
		require.False(t, second.Keyset.HasNext)
		require.Equal(t, allRows.Sales[2:], second.Sales)
		offset := readPage(t, all, "", pagination.OffsetRequest{Page: 2, Limit: 2})
		require.Equal(t, second.Sales, offset.Sales)
		require.Equal(t, allRows.Page.Total, offset.Page.Total)
	})

	t.Run("link lifecycle does not rewrite completed sales", func(t *testing.T) {
		next := model.MerchantPaymentLinkID(uuid.New())
		f.exec(t, "UPDATE merchant_payment_links SET status='retiring', valid_until=now()+interval '1 hour' WHERE id=$1", f.link)
		f.insertLinkVersion(t, next, &f.link, 2)
		f.exec(t, "UPDATE merchant_payment_links SET status='revoked' WHERE root_link_id=$1", f.link)
		after := readPage(t, all, "", pagination.OffsetRequest{Limit: 20})
		require.Equal(t, allRows, after)
	})

	t.Run("lookahead at the public maximum", func(t *testing.T) {
		input := merchantSaleFixtureInput{
			channel: model.OnlinePurchaseChannel, contract: model.ActiveContractStatus,
			checkout: model.CompletedCheckoutSessionStatus, remaining: 100,
			completion: model.MerchantVerifiedCheckoutCompletionMethod,
		}
		for range pagination.MaxLimit {
			id := f.insertSaleContract(t, input, createdAt)
			f.insertSaleCheckout(t, id, input, createdAt)
		}

		first := readCursor(t, pagination.KeysetRequest{Limit: pagination.MaxLimit})
		require.True(t, first.Keyset.HasNext)
		require.Len(t, first.Sales, pagination.MaxLimit)
		second := readCursor(t, pagination.KeysetRequest{
			Limit:          pagination.MaxLimit,
			AfterID:        *first.Keyset.NextAfterID,
			AfterCreatedAt: *first.Keyset.NextAfterCreatedAt,
		})
		require.False(t, second.Keyset.HasNext)
		require.Len(t, second.Sales, len(expected))
	})
	t.Run("current agreement and credit state do not erase completed sales", func(t *testing.T) {
		before := readPage(t, all, "", pagination.OffsetRequest{Limit: 10})
		f.exec(t, "UPDATE agreements SET status='expired' WHERE merchant_profile_id=$1 AND status='active'", f.merchant)
		f.exec(t, `
UPDATE credit_accounts SET status='revoked' WHERE id IN (
    SELECT credit_account_id FROM contracts WHERE merchant_profile_id=$1 AND status IN ('completed','defaulted')
)`, f.merchant)
		require.Equal(t, before, readPage(t, all, "", pagination.OffsetRequest{Limit: 10}))
	})

	t.Run("merchant ownership remains isolated", func(t *testing.T) {
		other := model.ExternalMerchantID(uuid.New())
		f.exec(t, `
INSERT INTO merchant_profiles(external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction)
VALUES($1,'a different merchant','active','low',12,'IR')`, other)

		out, err := uc.ListSales(f.ctx, merchantuc.ListSalesInput{
			ExternalMerchantID: other,
			OutletScope:        all,
			Mode:               merchantuc.PaginationModePage,
		})
		require.NoError(t, err)
		require.Empty(t, out.Sales)
		require.Zero(t, out.Page.Total)
	})

}

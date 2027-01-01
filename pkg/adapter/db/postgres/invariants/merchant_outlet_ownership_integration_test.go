//go:build development && integration

package invariants

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

// ownershipFixture holds two independent merchants, each with one outlet, so
// tests can build valid and deliberately crossed Merchant/Outlet combinations.
type ownershipFixture struct {
	*fixture

	merchantA, merchantB                 uuid.UUID // merchant_profiles.id
	externalMerchantA, externalMerchantB uuid.UUID // merchant_profiles.external_merchant_id
	outletA, outletB                     uuid.UUID // merchant_outlets.id
}

func newOwnershipFixture(t *testing.T) *ownershipFixture {
	t.Helper()

	o := &ownershipFixture{
		fixture:           newFixture(t, true),
		merchantA:         uuid.New(),
		merchantB:         uuid.New(),
		externalMerchantA: uuid.New(),
		externalMerchantB: uuid.New(),
		outletA:           uuid.New(),
		outletB:           uuid.New(),
	}

	for _, m := range []struct {
		profile, external, outlet uuid.UUID
	}{
		{o.merchantA, o.externalMerchantA, o.outletA},
		{o.merchantB, o.externalMerchantB, o.outletB},
	} {
		o.exec(
			t,
			`INSERT INTO merchant_profiles(id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction)
VALUES($1,$2,'ownership','active','low',12,'IR')`,
			m.profile,
			m.external,
		)
		o.exec(
			t,
			`INSERT INTO merchant_outlets(id,merchant_profile_id,external_merchant_id,external_outlet_id,status,presences,jurisdiction)
VALUES($1,$2,$3,$4,'active','["PHYSICAL","VIRTUAL"]','IR')`,
			m.outlet,
			m.profile,
			m.external,
			uuid.New(),
		)
	}

	return o
}

func (o *ownershipFixture) tryExec(sql string, args ...any) error {
	_, err := o.pool.Pool.Exec(o.ctx, sql, args...)

	return err
}

func (o *ownershipFixture) insertCheckout(
	token, order string,
	merchantProfileID, outletID uuid.UUID,
	status string,
) error {
	return o.tryExec(
		`INSERT INTO checkout_sessions (
 public_token,origin,merchant_profile_id,merchant_outlet_id,purchase_channel,
 idempotency_key,merchant_order_id,
 return_destination,return_url,requested_amount_minor,currency,status,expires_at
) VALUES($1,'external_partner',$2,$3,'online',$4,$5,'merchant','https://example.test/return',
 1000000,'IRR',$6,now()+interval '30 minutes')`,
		"cs_"+strings.Repeat(token, 64),
		merchantProfileID,
		outletID,
		"idem-"+token,
		order,
		status,
	)
}

func requireConstraint(t *testing.T, err error, code, constraint string) {
	t.Helper()

	require.Error(t, err)

	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, code, pgErr.Code, pgErr.Message)
	require.Equal(t, constraint, pgErr.ConstraintName)
}

func TestMerchantOutletOwnership_CompositeConstraintsInstalled(t *testing.T) {
	o := newOwnershipFixture(t)

	defs := map[string]string{}

	rows, err := o.pool.Pool.Query(o.ctx, `
SELECT conname, pg_get_constraintdef(oid)
FROM pg_constraint
WHERE connamespace = current_schema()::regnamespace
  AND conname = ANY($1)`,
		[]string{
			"uq_merchant_outlets_id_merchant_profile",
			"uq_merchant_outlets_id_external_merchant",
			"fk_merchant_terminals_outlet_merchant",
			"fk_merchant_return_destinations_outlet_merchant",
			"fk_checkout_sessions_outlet_merchant",
			"fk_contracts_outlet_merchant",
			"fk_installments_outlet_merchant",
			"fk_checkout_decision_allocations_outlet_merchant",
			"uq_merchant_terminals_outlet_id",
		},
	)
	require.NoError(t, err)
	defer rows.Close()

	for rows.Next() {
		var name, def string
		require.NoError(t, rows.Scan(&name, &def))
		defs[name] = def
	}

	require.NoError(t, rows.Err())

	require.Contains(t, defs["uq_merchant_outlets_id_merchant_profile"], "UNIQUE (id, merchant_profile_id)")
	require.Contains(t, defs["uq_merchant_outlets_id_external_merchant"], "UNIQUE (id, external_merchant_id)")
	require.Contains(t, defs["uq_merchant_terminals_outlet_id"], "UNIQUE (merchant_outlet_id)")
	require.Contains(t, defs["fk_merchant_terminals_outlet_merchant"], "FOREIGN KEY (merchant_outlet_id, external_merchant_id)")
	require.Contains(t, defs["fk_merchant_return_destinations_outlet_merchant"], "FOREIGN KEY (merchant_outlet_id, external_merchant_id)")

	for _, name := range []string{
		"fk_checkout_sessions_outlet_merchant",
		"fk_contracts_outlet_merchant",
		"fk_installments_outlet_merchant",
		"fk_checkout_decision_allocations_outlet_merchant",
	} {
		require.Contains(t, defs[name], "FOREIGN KEY (merchant_outlet_id, merchant_profile_id)", name)
		require.Contains(t, defs[name], "merchant_outlets(id, merchant_profile_id)", name)
	}

	require.Len(t, defs, 9)

	// POS terminals carry no merchant column: ownership is derived only through
	// the outlet, so a mismatched pair is structurally impossible.
	var merchantColumns int

	err = o.pool.Pool.QueryRow(o.ctx, `
SELECT count(*) FROM information_schema.columns
WHERE table_schema = current_schema()
  AND table_name = 'merchant_pos_terminals'
  AND column_name IN ('merchant_profile_id', 'external_merchant_id')`).Scan(&merchantColumns)
	require.NoError(t, err)
	require.Zero(t, merchantColumns)

	// Obsolete branch / online-store objects must not exist.
	var obsolete int

	err = o.pool.Pool.QueryRow(o.ctx, `
SELECT count(*) FROM information_schema.tables
WHERE table_schema = current_schema()
  AND (table_name LIKE '%branch%' OR table_name LIKE '%online_store%')`).Scan(&obsolete)
	require.NoError(t, err)
	require.Zero(t, obsolete)
}

func TestMerchantOutletOwnership_MerchantTerminalRejectsCrossedMerchant(t *testing.T) {
	o := newOwnershipFixture(t)

	// Outlet A with merchant B's external id.
	err := o.tryExec(
		`INSERT INTO merchant_terminals(external_merchant_id,merchant_outlet_id,terminal_id,status,channel) VALUES($1,$2,880001,'active','online')`,
		o.externalMerchantB,
		o.outletA,
	)
	requireConstraint(t, err, "23503", "fk_merchant_terminals_outlet_merchant")

	// Unknown merchant with a real outlet.
	err = o.tryExec(
		`INSERT INTO merchant_terminals(external_merchant_id,merchant_outlet_id,terminal_id,status,channel) VALUES($1,$2,880002,'active','online')`,
		uuid.New(),
		o.outletA,
	)
	requireConstraint(t, err, "23503", "fk_merchant_terminals_outlet_merchant")

	o.exec(
		t,
		`INSERT INTO merchant_terminals(external_merchant_id,merchant_outlet_id,terminal_id,status,channel) VALUES($1,$2,880003,'active','online')`,
		o.externalMerchantA,
		o.outletA,
	)

	// One effective Partner Terminal per Outlet is preserved.
	err = o.tryExec(
		`INSERT INTO merchant_terminals(external_merchant_id,merchant_outlet_id,terminal_id,status,channel) VALUES($1,$2,880004,'active','online')`,
		o.externalMerchantA,
		o.outletA,
	)
	requireConstraint(t, err, "23505", "uq_merchant_terminals_outlet_id")

	// Re-pointing an existing terminal at another merchant's outlet is rejected.
	err = o.tryExec(
		`UPDATE merchant_terminals SET merchant_outlet_id=$1 WHERE terminal_id=880003`,
		o.outletB,
	)
	requireConstraint(t, err, "23503", "fk_merchant_terminals_outlet_merchant")

	// A second merchant's own outlet still works.
	o.exec(
		t,
		`INSERT INTO merchant_terminals(external_merchant_id,merchant_outlet_id,terminal_id,status,channel) VALUES($1,$2,880005,'active','online')`,
		o.externalMerchantB,
		o.outletB,
	)
}

func TestMerchantOutletOwnership_ReturnDestinationRejectsCrossedMerchant(t *testing.T) {
	o := newOwnershipFixture(t)

	err := o.tryExec(
		`INSERT INTO merchant_return_destinations(merchant_outlet_id,external_merchant_id,destination_name,return_url) VALUES($1,$2,'shop','https://a.example.test/return')`,
		o.outletA,
		o.externalMerchantB,
	)
	requireConstraint(t, err, "23503", "fk_merchant_return_destinations_outlet_merchant")

	o.exec(
		t,
		`INSERT INTO merchant_return_destinations(merchant_outlet_id,external_merchant_id,destination_name,return_url) VALUES($1,$2,'shop','https://a.example.test/return')`,
		o.outletA,
		o.externalMerchantA,
	)

	// Return destination uniqueness stays scoped to the outlet.
	err = o.tryExec(
		`INSERT INTO merchant_return_destinations(merchant_outlet_id,external_merchant_id,destination_name,return_url) VALUES($1,$2,'shop','https://a2.example.test/return')`,
		o.outletA,
		o.externalMerchantA,
	)
	requireConstraint(t, err, "23505", "uq_merchant_return_destinations_name")

	// The same name on another outlet is allowed.
	o.exec(
		t,
		`INSERT INTO merchant_return_destinations(merchant_outlet_id,external_merchant_id,destination_name,return_url) VALUES($1,$2,'shop','https://b.example.test/return')`,
		o.outletB,
		o.externalMerchantB,
	)

	o.exec(
		t,
		`INSERT INTO merchant_return_destinations(merchant_outlet_id,external_merchant_id,destination_name,return_url) VALUES($1,$2,'other','https://a.example.test/other')`,
		o.outletA,
		o.externalMerchantA,
	)

	// Re-pointing a destination at another merchant's outlet is rejected.
	err = o.tryExec(
		`UPDATE merchant_return_destinations SET merchant_outlet_id=$1 WHERE merchant_outlet_id=$2 AND destination_name='other'`,
		o.outletB,
		o.outletA,
	)
	requireConstraint(t, err, "23503", "fk_merchant_return_destinations_outlet_merchant")
}

func TestMerchantOutletOwnership_CheckoutSessionRejectsCrossedMerchant(t *testing.T) {
	o := newOwnershipFixture(t)

	// Outlet B does not belong to merchant A (and vice versa).
	err := o.insertCheckout("a", "order-cross-1", o.merchantA, o.outletB, "open")
	requireConstraint(t, err, "23503", "fk_checkout_sessions_outlet_merchant")

	err = o.insertCheckout("b", "order-cross-2", o.merchantB, o.outletA, "open")
	requireConstraint(t, err, "23503", "fk_checkout_sessions_outlet_merchant")

	require.NoError(t, o.insertCheckout("c", "order-ok", o.merchantA, o.outletA, "open"))

	// An existing session cannot be re-pointed at another merchant's outlet.
	err = o.tryExec(
		`UPDATE checkout_sessions SET merchant_outlet_id=$1 WHERE public_token=$2`,
		o.outletB,
		"cs_"+strings.Repeat("c", 64),
	)
	requireConstraint(t, err, "23503", "fk_checkout_sessions_outlet_merchant")
}

// A second outlet owned by the same merchant must not allow the same
// merchant_order_id to be financed twice concurrently: order identity stays
// (merchant_profile_id, merchant_order_id), independent of the outlet.
func TestMerchantOutletOwnership_MerchantOrderUniquenessSpansOutlets(t *testing.T) {
	o := newOwnershipFixture(t)

	secondOutlet := uuid.New()
	o.exec(
		t,
		`INSERT INTO merchant_outlets(id,merchant_profile_id,external_merchant_id,external_outlet_id,status,presences,jurisdiction)
VALUES($1,$2,$3,$4,'active','["VIRTUAL"]','IR')`,
		secondOutlet,
		o.merchantA,
		o.externalMerchantA,
		uuid.New(),
	)

	require.NoError(t, o.insertCheckout("d", "order-shared", o.merchantA, o.outletA, "open"))

	err := o.insertCheckout("e", "order-shared", o.merchantA, secondOutlet, "open")
	requireConstraint(t, err, "23505", "uq_checkout_sessions_active_merchant_order")

	// A different merchant may reuse the order id.
	require.NoError(t, o.insertCheckout("f", "order-shared", o.merchantB, o.outletB, "open"))
}

func TestMerchantOutletOwnership_ContractAndInstallmentRejectCrossedMerchant(t *testing.T) {
	o := newOwnershipFixture(t)

	// The fixture contract/installment belong to the fixture's own merchant,
	// which owns neither outlet; pointing them at either outlet must fail.
	err := o.tryExec(`UPDATE contracts SET merchant_outlet_id=$1 WHERE id=$2`, o.outletA, o.contract)
	requireConstraint(t, err, "23503", "fk_contracts_outlet_merchant")

	err = o.tryExec(`UPDATE installments SET merchant_outlet_id=$1 WHERE id=$2`, o.outletA, o.installment)
	requireConstraint(t, err, "23503", "fk_installments_outlet_merchant")
}

func TestMerchantOutletOwnership_OutletRejectsCrossedMerchantProfile(t *testing.T) {
	o := newOwnershipFixture(t)

	// An outlet row can never claim a merchant pair that disagrees with the
	// merchant profile (pre-existing composite FK, kept as the root of trust).
	err := o.tryExec(
		`INSERT INTO merchant_outlets(id,merchant_profile_id,external_merchant_id,external_outlet_id,status,presences,jurisdiction)
VALUES($1,$2,$3,$4,'active','["VIRTUAL"]','IR')`,
		uuid.New(),
		o.merchantA,
		o.externalMerchantB,
		uuid.New(),
	)
	requireConstraint(t, err, "23503", "fk_merchant_outlets_merchant_profile")
}

//go:build development && integration

package merchantadmission_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantfinancingeligibilityrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantoutletrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpurchasechanneleligibilityrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/merchantadmission"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
	"github.com/parstis/bnpl-backend/test/support/merchanttermsfixture"
)

type referenceStub struct {
	merchant extmerchant.MerchantRef
	outlet   extmerchant.OutletRef
}

func (r referenceStub) GetMerchant(context.Context, model.ExternalMerchantID) (extmerchant.MerchantRef, error) {
	return r.merchant, nil
}

func (r referenceStub) GetOutlet(context.Context, model.ExternalMerchantID, model.ExternalOutletID) (extmerchant.OutletRef, error) {
	return r.outlet, nil
}

func (referenceStub) ListMerchantOutlets(context.Context, model.ExternalMerchantID, uint32, string) (extmerchant.ListOutletsResult, error) {
	return extmerchant.ListOutletsResult{}, errors.New("unexpected list request")
}

type signedTerms struct{}

func (signedTerms) RequireMerchantAgreementTerms(
	_ context.Context,
	_ repo.Tx,
	agreement model.Agreement,
	channel model.PurchaseChannel,
	currency model.Currency,
	version model.FinancingPlanVersion,
) error {
	_, err := agreement.RequireMerchantPlan(channel, currency, version)
	return err
}

type fixture struct {
	ctx           context.Context
	pool          *postgres.Pool
	guard         *merchantadmission.Guard
	allocation    model.CheckoutDecisionAllocation
	evidence      extmerchant.AdmissionEvidence
	at            time.Time
	terms         []byte
	partySnapshot string
}

func setup(t testing.TB, channel model.PurchaseChannel) *fixture {
	t.Helper()

	return setupWithPartySnapshot(t, channel, nil)
}

func setupWithPartySnapshot(
	t testing.TB,
	channel model.PurchaseChannel,
	alterSnapshot func(*model.AgreementPartySnapshot) string,
) *fixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	dsn := os.Getenv("COLLECTIONS_TEST_DATABASE_URL")
	require.NotEmpty(t, dsn, "needs disposable PostgreSQL fixture")
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	schema := "merchant_admission_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := postgres.NewPool(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	f := &fixture{ctx: ctx, pool: pool, at: time.Now().UTC().Add(time.Minute)}
	f.exec(t, "CREATE SCHEMA "+schema)
	t.Cleanup(func() {
		if _, err := pool.Exec(context.WithoutCancel(ctx), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("cleanup merchant admission fixture: %v", err)
		}
	})
	ddl, err := os.ReadFile("../../adapter/db/postgres/migrationsrp/000_schema.sql")
	require.NoError(t, err)
	body := strings.SplitN(string(ddl), "-- MANAGED DATABASE PERMISSIONS: canonical initial grants (pre-release)", 2)[0]
	body = strings.NewReplacer(
		"SET search_path TO bnpl;",
		"SET search_path TO "+schema+";",
		"bnpl.",
		schema+".",
		"pg_catalog, bnpl",
		"pg_catalog, "+schema,
		"SET search_path = bnpl, pg_temp",
		"SET search_path = "+schema+", pg_temp",
	).Replace(body)
	f.exec(t, body)
	f.exec(t, financingplanfixture.SeedSQL)
	f.exec(t, agreementfixture.SeedTemplateSQL)
	merchant := model.MerchantProfileID(uuid.New())
	externalMerchant := model.ExternalMerchantID(uuid.New())
	subject := model.ExternalSubjectID(uuid.New())
	party, err := agreementfixture.MerchantPartySnapshot(externalMerchant, subject, 1, f.at.Add(-time.Hour))
	require.NoError(t, err)
	f.partySnapshot = string(party)
	if alterSnapshot != nil {
		var snapshot model.AgreementPartySnapshot
		require.NoError(t, json.Unmarshal(party, &snapshot))
		f.partySnapshot = alterSnapshot(&snapshot)
	}

	outlet := model.MerchantOutletID(uuid.New())
	externalOutlet := model.ExternalOutletID(uuid.New())
	plan := model.FinancingPlanID(uuid.MustParse("9541afe7-57ba-4ef0-96f7-3839f05c8441"))
	version := model.FinancingPlanVersionID(uuid.MustParse("07cbd6bd-3c49-4b1f-bb3e-d421860e900e"))
	doc := model.AgreementID(uuid.New())
	f.allocation = model.CheckoutDecisionAllocation{
		MerchantProfileID: merchant, MerchantOutletID: &outlet, PurchaseChannel: channel,
		Currency: model.IRRCurrency, CreditKind: model.PayInInstallmentsCreditKind, InstallmentCount: 3,
		FinancingPlanID: plan, FinancingPlanVersionID: version, FinancingPlanCode: "pay_in_3",
		AgreementID: doc, AgreementTemplateID: model.AgreementTemplateID(agreementfixture.MerchantCooperationTemplateID), AgreementTemplateVersion: 1,
	}
	f.terms = merchanttermsfixture.TermsJSON(model.IRRCurrency, merchanttermsfixture.Row(model.FinancingPlan{
		ID: plan, Code: "pay_in_3",
	}, model.FinancingPlanVersion{
		Version: 1, PlanID: plan, ID: version, InstallmentCount: 3,
		ScheduleJSON: merchanttermsfixture.ScheduleJSON(model.PayInInstallmentsCreditKind, 3, false),
	}, channel))
	f.exec(
		t,
		`INSERT INTO merchant_profiles(id,external_merchant_id,external_subject_id,display_name,status,risk_tier,max_tenure_months,jurisdiction,aggregate_version)
        VALUES($1,$2,$3,'test','active','low',12,'IR',1)`,
		merchant.UUID(),
		externalMerchant.UUID(),
		subject.UUID(),
	)
	f.exec(
		t,
		`INSERT INTO merchant_outlets(id,merchant_profile_id,external_merchant_id,external_outlet_id,status,presences,jurisdiction)
        VALUES($1,$2,$3,$4,'active','["VIRTUAL","PHYSICAL"]','IR')`,
		outlet.UUID(),
		merchant.UUID(),
		externalMerchant.UUID(),
		externalOutlet.UUID(),
	)
	f.exec(
		t,
		`INSERT INTO merchant_financing_eligibilities(merchant_profile_id,financing_plan_id,financing_plan_version_id,status,decided_at)
	    VALUES($1,$2,$3,'approved',now())`,
		merchant.UUID(),
		plan.UUID(),
		version.UUID(),
	)
	f.exec(t, `INSERT INTO merchant_purchase_channel_eligibilities(merchant_profile_id,channel,status,decided_at)
	    VALUES($1,$2,'approved',now())`, merchant.UUID(), string(channel))
	f.seedSignedAgreement(
		t,
		pool.Pool,
		doc,
		nil,
		time.Now().UTC().Add(-time.Minute),
	)
	f.exec(t, `UPDATE agreements SET status='active', governing_since=now() WHERE id=$1`, doc.UUID())
	ref := referenceStub{
		merchant: extmerchant.MerchantRef{
			MerchantID: externalMerchant, ContractingSubjectID: subject,
			AggregateVersion: 1, CommercialStatus: extmerchant.OperationalStatusActive,
		},
		outlet: extmerchant.OutletRef{
			MerchantID: externalMerchant, OutletID: externalOutlet, AggregateVersion: 1,
			Versions: extmerchant.ReferenceVersions{MerchantAggregateVersion: 1, OutletAggregateVersion: 1},
			Status:   extmerchant.OperationalStatusActive, Presences: []model.OutletPresence{model.OutletPresencePhysical, model.OutletPresenceVirtual},
		},
	}
	f.guard, err = merchantadmission.New(
		merchantprofilerp.New(),
		merchantoutletrp.New(),
		financingplanrp.New(),
		merchantfinancingeligibilityrp.New(),
		merchantpurchasechanneleligibilityrp.New(),
		agreementrp.New(),
		merchantreferenceversionrp.New(),
		ref,
		adapterclock.NewFixed(f.at, time.UTC),
		signedTerms{},
	)
	require.NoError(t, err)
	err = pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		_, err := f.guard.OutletForPreflight(ctx, conn, f.allocation)
		return err
	})
	require.NoError(t, err)
	f.evidence, err = f.guard.Preflight(ctx, model.MerchantOutlet{
		ExternalMerchantID: externalMerchant, ExternalOutletID: externalOutlet,
	}, channel)
	require.NoError(t, err)

	return f
}

func (f *fixture) exec(t testing.TB, query string, args ...any) {
	t.Helper()
	_, err := f.pool.Exec(f.ctx, query, args...)
	require.NoError(t, err)
}

type sqlExecutor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func (f *fixture) seedSignedAgreement(t testing.TB, e sqlExecutor, id model.AgreementID, predecessor *model.AgreementID, issued time.Time) {
	t.Helper()
	kind := "initial"
	var prior *uuid.UUID
	if predecessor != nil {
		kind = "replacement"
		v := predecessor.UUID()
		prior = &v
	}

	actor := agreementfixture.SeedActorSubjectID
	digest := strings.Repeat("a", 64)
	_, err := e.Exec(
		f.ctx,
		`INSERT INTO agreements(id,agreement_type,template_id,template_version,party_type,merchant_profile_id,
      status,change_kind,predecessor_id,party_snapshot,terms_snapshot,created_by,valid_from,document_storage_key,document_sha256)
	    VALUES($1,'merchant_cooperation',$2,1,'merchant',$3,'pending_acceptance',$4,$5,$6::jsonb,$7::jsonb,$8,$9,$10,$11)`,
		id.UUID(),
		agreementfixture.MerchantCooperationTemplateID,
		f.allocation.MerchantProfileID.UUID(),
		kind,
		prior,
		f.partySnapshot,
		string(f.terms),
		actor,
		issued,
		"test/"+id.String()+".pdf",
		digest,
	)
	require.NoError(t, err)
	_, err = e.Exec(
		f.ctx,
		`WITH authority AS (
	  SELECT seed_test_signing_authority($1,$2,'merchant','merchant_cooperation',NULL,$3::timestamptz - interval '1 minute') AS id)
	  INSERT INTO agreement_acceptances(agreement_id,signer_subject_id,signing_authority_id,document_sha256,template_version,accepted_at)
	  SELECT $4,$2,id,$5,1,$3 FROM authority`,
		f.allocation.MerchantProfileID.UUID(),
		actor,
		issued,
		id.UUID(),
		digest,
	)
	require.NoError(t, err)
}

func (f *fixture) check() error {
	return f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, err := f.guard.RequireCurrent(ctx, tx, f.allocation, f.evidence)
			return err
		})
	})
}

func TestPostgreSQLMerchantAdmissionObservedFence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		channel model.PurchaseChannel
		mutate  func(*testing.T, *fixture, pgx.Tx)
	}{
		{
			name: "participation_suspension", channel: model.OnlinePurchaseChannel,
			mutate: func(t *testing.T, f *fixture, tx pgx.Tx) {
				_, err := tx.Exec(f.ctx, "UPDATE merchant_profiles SET status='suspended' WHERE id=$1", f.allocation.MerchantProfileID.UUID())
				require.NoError(t, err)
			},
		},
		{
			name: "financing_revocation", channel: model.POSPurchaseChannel,
			mutate: func(t *testing.T, f *fixture, tx pgx.Tx) {
				_, err := tx.Exec(f.ctx, `UPDATE merchant_financing_eligibilities SET status='revoked'
                   WHERE merchant_profile_id=$1 AND financing_plan_version_id=$2`,
					f.allocation.MerchantProfileID.UUID(), f.allocation.FinancingPlanVersionID.UUID())
				require.NoError(t, err)
			},
		},
		{
			name: "payment_link_channel_suspension", channel: model.PaymentLinkPurchaseChannel,
			mutate: func(t *testing.T, f *fixture, tx pgx.Tx) {
				_, err := tx.Exec(f.ctx, `UPDATE merchant_purchase_channel_eligibilities SET status='suspended'
                   WHERE merchant_profile_id=$1 AND channel='payment_link'`, f.allocation.MerchantProfileID.UUID())
				require.NoError(t, err)
			},
		},
		{
			name: "replacement_using_same_template", channel: model.OnlinePurchaseChannel,
			mutate: func(t *testing.T, f *fixture, tx pgx.Tx) {
				old := f.allocation.AgreementID
				successor := model.AgreementID(uuid.New())
				at := time.Now().UTC().Truncate(time.Microsecond)
				f.seedSignedAgreement(
					t,
					tx,
					successor,
					&old,
					at,
				)
				_, err := tx.Exec(f.ctx, `UPDATE agreements SET status='superseded',superseded_at=$2 WHERE id=$1`, old.UUID(), at)
				require.NoError(t, err)
				_, err = tx.Exec(f.ctx, `UPDATE agreements SET status='active',governing_since=$2 WHERE id=$1`, successor.UUID(), at)
				require.NoError(t, err)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t, tc.channel)
			require.NoError(t, f.check(), "initial frozen offer is honored")
			writer, err := f.pool.Begin(f.ctx)
			require.NoError(t, err)
			defer rollbackWriter(t, f.ctx, writer)
			merchant := f.allocation.MerchantProfileID.UUID()
			_, err = writer.Exec(f.ctx, "SELECT id FROM merchant_profiles WHERE id=$1 FOR UPDATE", merchant)
			require.NoError(t, err)

			var writerPID int
			require.NoError(t, writer.QueryRow(f.ctx, "SELECT pg_backend_pid()").Scan(&writerPID))
			tc.mutate(t, f, writer)
			done := make(chan error, 1)
			go func() { done <- f.check() }()
			require.Eventually(
				t,
				func() bool {
					var waiting bool
					err := f.pool.QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
                    WHERE $1 = ANY(pg_blocking_pids(pid)) AND query LIKE '%merchant_profiles%FOR UPDATE%')`, writerPID).Scan(&waiting)
					return err == nil && waiting
				},
				2*time.Second,
				20*time.Millisecond,
				"checkout must wait for the actual PostgreSQL merchant lock",
			)
			require.NoError(t, writer.Commit(f.ctx))
			err = <-done
			require.ErrorIs(t, err, merchantadmission.ErrDenied)
			require.True(t, cerr.IsCode(err, cerr.CodeConflict))
		})
	}
}

func TestPostgreSQLMerchantAdmissionFencesFinancingPlanActivation(t *testing.T) {
	f := setup(t, model.OnlinePurchaseChannel)
	require.NoError(t, f.check())
	writer, err := f.pool.Begin(f.ctx)
	require.NoError(t, err)
	defer rollbackWriter(t, f.ctx, writer)
	planID := f.allocation.FinancingPlanID.UUID()
	_, err = writer.Exec(f.ctx, "SELECT id FROM financing_plans WHERE id=$1 FOR UPDATE", planID)
	require.NoError(t, err)
	_, err = writer.Exec(f.ctx, `INSERT INTO financing_plan_versions(plan_id,version,installment_count,initial_payment_required,
         schedule,created_by,created_at,published_at,published_by)
         SELECT plan_id,2,installment_count,initial_payment_required,schedule,created_by,now(),now(),published_by
         FROM financing_plan_versions WHERE plan_id=$1 AND version=1`, planID)
	require.NoError(t, err)
	_, err = writer.Exec(f.ctx, "UPDATE financing_plans SET current_version=2 WHERE id=$1", planID)
	require.NoError(t, err)

	var writerPID int
	require.NoError(t, writer.QueryRow(f.ctx, "SELECT pg_backend_pid()").Scan(&writerPID))
	done := make(chan error, 1)
	go func() { done <- f.check() }()
	require.Eventually(
		t,
		func() bool {
			var waiting bool
			err := f.pool.QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
          WHERE $1 = ANY(pg_blocking_pids(pid)) AND query LIKE '%financing_plans%FOR SHARE%')`, writerPID).Scan(&waiting)
			return err == nil && waiting
		},
		2*time.Second,
		20*time.Millisecond,
		"the merchant fence does not substitute for the plan lifecycle fence",
	)
	require.NoError(t, writer.Commit(f.ctx))
	require.ErrorIs(t, <-done, merchantadmission.ErrDenied)
}

// The Merchant version floor can move before the asynchronously projected
// status row. Durable preflight evidence may not authorize this gap.
func TestPostgreSQLMerchantAdmissionRejectsStaleExternalEvidence(t *testing.T) {
	f := setup(t, model.OnlinePurchaseChannel)
	require.NoError(t, f.check())
	err := f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := merchantreferenceversionrp.New().Tx(tx)
			_, err := q.Observe(ctx, repo.MerchantReferenceVersion{
				MerchantID: f.evidence.MerchantID, Version: f.evidence.Versions.MerchantAggregateVersion + 1,
			})

			return err
		})
	})
	require.NoError(t, err)
	err = f.check()
	require.ErrorIs(t, err, repo.ErrStaleMerchantReference)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
}

// BenchmarkPostgreSQLMerchantAdmission exercises the transactional database
// guard for a single (deliberately contended) merchant with cached synthetic
// Reference evidence. It is not a checkout HTTP or production SLA benchmark.
func BenchmarkPostgreSQLMerchantAdmission(b *testing.B) {
	f := setup(b, model.OnlinePurchaseChannel)
	if err := f.check(); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if err := f.check(); err != nil {
				b.Error(err)
				return
			}
		}
	})
}

func rollbackWriter(t *testing.T, ctx context.Context, writer pgx.Tx) {
	t.Helper()

	if err := writer.Rollback(context.WithoutCancel(ctx)); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		t.Errorf("rollback admission writer: %v", err)
	}
}

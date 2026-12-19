//go:build development && integration

package invariants

import (
	"context"
	"errors"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"

	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/signingauthorityrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	storagenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/objectstorage/noop"
	pdfnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartneruc"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
)

func newAgreementLineageUseCase(t *testing.T, f *fixture, at time.Time) *agreementuc.UseCase {
	t.Helper()
	uc, err := agreementuc.New(
		f.pool,
		agreementrp.New(),
		creditaccountrp.NewGuaranteeRepo(),
		signingauthorityrp.New(),
		decisionrp.New(),
		storagenoop.New(),
		pdfnoop.New(),
		uuidgen.New(),
		sha256fingerprint.New(),
		adapterclock.NewFixed(at, time.UTC),
		model.DevelopmentRuntimeEnvironment,
		merchantprofilerp.New(),
		commandreceiptrp.New(),
		generationDisabled{},
		merchantAgreementTestReference{},
		merchantreferenceversionrp.New(),
	)
	require.NoError(t, err)
	return uc
}

func (f *guaranteeFixture) pendingSuccessor(t *testing.T, from, to *time.Time, kind string, predecessor model.AgreementID, limit uint64) model.AgreementID {
	t.Helper()
	id := model.AgreementID(uuid.New())
	f.exec(
		t,
		`INSERT INTO agreements(id,agreement_type,template_id,template_version,party_type,business_partner_id,status,
	   guaranteed_limit_minor,guaranteed_limit_currency,document_storage_key,document_sha256,created_by,created_at,updated_at,change_kind,predecessor_id,valid_from,valid_to)
	 SELECT $1,agreement_type,template_id,template_version,party_type,business_partner_id,'pending_acceptance',$2,
	  guaranteed_limit_currency,'successors/' || ($1::uuid)::text || '.pdf',document_sha256,created_by,$3,$3,$4,id,$6,$7
	  FROM agreements WHERE id=$5`,
		id,
		limit,
		f.now,
		kind,
		predecessor,
		from,
		to,
	)
	return id
}

func (f *guaranteeFixture) sign(t *testing.T, at *agreementuc.UseCase, id model.AgreementID) (agreementuc.Output, error) {
	t.Helper()
	var signer model.SubjectID
	require.NoError(t, f.pool.Pool.QueryRow(f.ctx, `SELECT signer_subject_id FROM agreement_acceptances WHERE agreement_id=$1`,
		f.guarantee).Scan(&signer))
	ctx := permission.WithAuthContext(f.ctx, permission.AuthContext{
		SubjectID: signer, TenantID: model.TenantID(uuid.New()), ContextID: model.ContextID(uuid.New()),
		Permissions: []string{permission.AgreementsAcceptBusinessPartner.Code},
	})
	return at.AcceptForPartner(ctx, f.partner, agreementuc.AcceptInput{
		CommandID: uuid.New(), AgreementID: id, Signer: signer,
		DocumentSHA256: strings.Repeat("a", 64), TemplateVersion: 1,
	})
}

func (f *guaranteeFixture) effective(t *testing.T, at time.Time) []model.Agreement {
	t.Helper()
	var rows []model.Agreement
	require.NoError(t, f.transaction(func(ctx context.Context, tx repo.Tx) error {
		var err error
		rows, err = agreementrp.New().Tx(tx).ListEffectiveForBusinessPartner(ctx, f.partner, model.OrganizationalCreditGuaranteeAgreementType, at)
		return err
	}))
	return rows
}

func TestPostgreSQLAgreementExplicitCutoverDoesNotResurrect(t *testing.T) {
	f := makeGuaranteeFixture(t, model.IRRCurrency, 100)
	start, end := f.now.Add(time.Hour), f.now.Add(2*time.Hour)
	next := f.pendingSuccessor(
		t,
		&start,
		&end,
		"addendum",
		f.guarantee,
		90,
	)
	old, err := f.sign(t, f.agreements, next)
	require.NoError(t, err)
	require.Equal(t, model.PendingAcceptanceAgreementStatus, old.Agreement.Status)
	require.NotNil(t, old.Acceptance)
	require.Equal(t, f.guarantee, f.effective(t, f.now)[0].ID)

	activate := agreementuc.LifecycleInput{CommandID: uuid.New(), AgreementID: next, Actor: model.SubjectID(uuid.New())}
	_, err = f.agreements.Activate(f.ctx, activate)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	atStart := newAgreementLineageUseCase(t, f.fixture, start)
	result, err := atStart.Activate(f.ctx, activate)
	require.NoError(t, err)
	require.NotNil(t, result.Agreement.PredecessorID)
	require.Equal(t, f.guarantee, *result.Agreement.PredecessorID)
	require.Equal(t, model.AddendumAgreementChange, result.Agreement.ChangeKind)
	require.Equal(t, next, f.effective(t, start)[0].ID)
	require.Empty(t, f.effective(t, end), "closed upper bound cannot fall back")
	atEnd := newAgreementLineageUseCase(t, f.fixture, end)
	_, err = atEnd.Expire(f.ctx, agreementuc.LifecycleInput{CommandID: uuid.New(), AgreementID: next, Actor: activate.Actor})
	require.NoError(t, err)
	require.Empty(t, f.effective(t, end))
	replayed, err := atEnd.Activate(f.ctx, activate)
	require.NoError(t, err)
	require.True(t, replayed.Replayed)
	require.Equal(t, model.ActiveAgreementStatus, replayed.Agreement.Status, "receipt returns the original response")
	require.Empty(t, f.effective(t, end), "idempotent replay never changes governing state")

	// Historical PDF and acceptance remain accessible after severing governance.
	detail, err := atEnd.GetAgreement(f.ctx, f.guarantee)
	require.NoError(t, err)
	require.Equal(t, model.SupersededAgreementStatus, detail.Agreement.Status)
	require.Len(t, detail.Acceptances, 1)
	require.NotNil(t, detail.Agreement.SupersededAt)
	require.True(t, detail.Agreement.SupersededAt.Equal(start))

	err = f.transaction(func(ctx context.Context, tx repo.Tx) error {
		_, err := f.checker.ResolveForOwner(ctx, tx, f.ownerA, model.IRRCurrency)
		return err
	})
	require.ErrorIs(t, err, businesspartneruc.ErrGuaranteeRequired)
}

func TestPostgreSQLAgreementHeadRejectsUnrelatedSuccessorAndOrphanHandoff(t *testing.T) {
	f := makeGuaranteeFixture(t, model.IRRCurrency, 100)
	asPGError := func(err error, code string) {
		t.Helper()
		var pg *pgconn.PgError
		require.True(t, errors.As(err, &pg), "%v", err)
		require.Equal(t, code, pg.Code, err.Error())
	}

	// Standalone supersession cannot commit: replacement is atomic.
	_, err := f.pool.Exec(f.ctx, `UPDATE agreements SET superseded_at=$2,status='superseded' WHERE id=$1`, f.guarantee, f.now)
	asPGError(err, "23514")
	require.Equal(t, f.guarantee, f.effective(t, f.now)[0].ID)

	// A successor cannot link a different currency or an overlapping renewal.
	for _, variant := range []struct{ cause, currency, kind string }{
		{"wrong currency", "USD", "replacement"},
		{"overlapping renewal", "IRR", "renewal"},
	} {
		t.Run(variant.cause, func(t *testing.T) {
			_, err := f.pool.Exec(
				f.ctx,
				`INSERT INTO agreements(agreement_type,template_id,template_version,party_type,business_partner_id,
			   status,guaranteed_limit_minor,guaranteed_limit_currency,created_by,change_kind,predecessor_id,valid_from)
			  SELECT agreement_type,template_id,template_version,party_type,business_partner_id,'draft',100,$2,created_by,$3,id,$4
			  FROM agreements WHERE id=$1`,
				f.guarantee,
				variant.currency,
				variant.kind,
				f.now,
			)
			asPGError(err, "23514")
		})
	}

	// Two pending replacements can be drafted; only one accepted lineage can
	// become authoritative. Retry on the loser does not switch the winner.
	a := f.pendingSuccessor(
		t,
		nil,
		nil,
		"replacement",
		f.guarantee,
		100,
	)
	b := f.pendingSuccessor(
		t,
		nil,
		nil,
		"replacement",
		f.guarantee,
		120,
	)
	first, err := f.sign(t, f.agreements, a)
	require.NoError(t, err)
	require.Equal(t, model.ActiveAgreementStatus, first.Agreement.Status)
	_, err = f.sign(t, f.agreements, b)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	require.Equal(t, a, f.effective(t, f.now)[0].ID)

	_, err = f.agreements.Terminate(f.ctx, agreementuc.LifecycleInput{CommandID: uuid.New(), AgreementID: a, Actor: model.SubjectID(uuid.New())})
	require.NoError(t, err)
	require.Empty(t, f.effective(t, f.now), "termination never restores the earlier head")
}

func TestPostgreSQLAgreementMerchantRenewalHasOneGoverningHead(t *testing.T) {
	f := newFixture(t, true)
	merchant, signingSubject, first, renewal := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	digest := strings.Repeat("a", 64)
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
	cutover := now.Add(time.Hour)
	external := model.ExternalMerchantID(uuid.New())
	snapshot, err := agreementfixture.MerchantPartySnapshot(external, testAgreementContractingSubject, 1, now)
	require.NoError(t, err)
	f.exec(t, `INSERT INTO merchant_profiles(id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction,external_subject_id)
	  VALUES($1,$2,'Renewal fixture','active','low',12,'IR',$3)`, merchant, external, testAgreementContractingSubject)
	var authority uuid.UUID
	require.NoError(t, f.pool.Pool.QueryRow(
		f.ctx,
		`SELECT seed_test_signing_authority($1,$2,'merchant','merchant_cooperation',NULL,$3)`,
		merchant,
		signingSubject,
		now.Add(-time.Hour),
	).Scan(&authority))
	f.exec(
		t,
		`INSERT INTO agreements(id,agreement_type,template_id,template_version,party_type,merchant_profile_id,status,
	   document_storage_key,document_sha256,created_by,created_at,updated_at,valid_from,valid_to,party_snapshot)
	   VALUES($1,'merchant_cooperation','a1111111-1111-4111-8111-111111111101',1,'merchant',$2,'pending_acceptance',
	   'merchant-original.pdf',$3,$4,$5,$5,$5,$6,$7::jsonb)`,
		first,
		merchant,
		digest,
		signingSubject,
		now,
		cutover,
		snapshot,
	)
	f.exec(
		t,
		`INSERT INTO agreement_acceptances(agreement_id,signer_subject_id,signing_authority_id,document_sha256,template_version,accepted_at)
	  VALUES($1,$2,$3,$4,1,$5)`,
		first,
		signingSubject,
		authority,
		digest,
		now,
	)
	f.exec(t, `UPDATE agreements SET status='active',governing_since=$2,updated_at=$2 WHERE id=$1`, first, now)
	f.exec(
		t,
		`INSERT INTO agreements(id,agreement_type,template_id,template_version,party_type,merchant_profile_id,status,
	   document_storage_key,document_sha256,created_by,created_at,updated_at,valid_from,change_kind,predecessor_id,party_snapshot)
	   VALUES($1,'merchant_cooperation','a1111111-1111-4111-8111-111111111101',1,'merchant',$2,'pending_acceptance',
	   'merchant-renewal.pdf',$3,$4,$5,$5,$6,'renewal',$7,$8::jsonb)`,
		renewal,
		merchant,
		digest,
		signingSubject,
		now,
		cutover,
		first,
		snapshot,
	)
	f.exec(
		t,
		`INSERT INTO agreement_acceptances(agreement_id,signer_subject_id,signing_authority_id,document_sha256,template_version,accepted_at)
	  VALUES($1,$2,$3,$4,1,$5)`,
		renewal,
		signingSubject,
		authority,
		digest,
		now,
	)

	find := func(at time.Time) (found model.Agreement, err error) {
		err = f.pool.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			found, err = agreementrp.New().Conn(conn).FindEffectiveForMerchant(ctx, model.MerchantProfileID(merchant), model.MerchantCooperationAgreementType, at)
			return err
		})
		return found, err
	}
	before, err := find(cutover.Add(-time.Microsecond))
	require.NoError(t, err)
	require.Equal(t, model.AgreementID(first), before.ID)
	_, err = find(cutover)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

	uc := newAgreementLineageUseCase(t, f, cutover)
	actor := model.SubjectID(uuid.New())
	out, err := uc.Activate(f.ctx, agreementuc.LifecycleInput{CommandID: uuid.New(), AgreementID: model.AgreementID(renewal), Actor: actor})
	require.NoError(t, err)
	require.Equal(t, model.RenewalAgreementChange, out.Agreement.ChangeKind)
	current, err := find(cutover)
	require.NoError(t, err)
	require.Equal(t, model.AgreementID(renewal), current.ID)
	_, err = uc.Terminate(f.ctx, agreementuc.LifecycleInput{CommandID: uuid.New(), AgreementID: out.Agreement.ID, Actor: actor})
	require.NoError(t, err)
	_, err = find(cutover)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
}

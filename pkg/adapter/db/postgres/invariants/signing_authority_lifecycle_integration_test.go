//go:build development && integration

package invariants

import (
	"context"
	"encoding/json"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"

	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/signingauthorityrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/objectstorage/filesystem"
	pdfnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/pdf/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
)

type pauseAuthorityRepo struct {
	repo.SigningAuthority
	paused  chan struct{}
	proceed chan struct{}
}
type pauseAuthorityTx struct {
	repo.SigningAuthorityTxQueryer
	paused  chan struct{}
	proceed chan struct{}
}

func (r pauseAuthorityRepo) Tx(tx repo.Tx) repo.SigningAuthorityTxQueryer {
	return pauseAuthorityTx{r.SigningAuthority.Tx(tx), r.paused, r.proceed}
}

func (q pauseAuthorityTx) UpdateReview(ctx context.Context, in repo.UpdateSigningAuthorityReviewParams) (model.SigningAuthority, error) {
	out, err := q.SigningAuthorityTxQueryer.UpdateReview(ctx, in)
	if err == nil && in.Status == model.RevokedSigningAuthorityStatus {
		close(q.paused)
		select {
		case <-q.proceed:

		case <-ctx.Done():
			return out, ctx.Err()
		}
	}

	return out, err
}

type pauseAgreementRepo struct {
	repo.Agreement
	paused  chan struct{}
	proceed chan struct{}
}
type pauseAgreementTx struct {
	repo.AgreementTxQueryer
	paused  chan struct{}
	proceed chan struct{}
}

func (r pauseAgreementRepo) Tx(tx repo.Tx) repo.AgreementTxQueryer {
	return pauseAgreementTx{r.Agreement.Tx(tx), r.paused, r.proceed}
}

func (q pauseAgreementTx) CreateAcceptance(ctx context.Context, in model.AgreementAcceptance) (model.AgreementAcceptance, error) {
	out, err := q.AgreementTxQueryer.CreateAcceptance(ctx, in)
	if err == nil {
		close(q.paused)
		select {
		case <-q.proceed:

		case <-ctx.Done():
			return out, ctx.Err()
		}
	}

	return out, err
}

// TestSigningAuthorityLifecycleAndAcceptanceFence uses separate concurrent client contexts.
//
//nolint:contextcheck // Each synthetic client derives its own authenticated context from the same deadline-bound fixture.
func TestSigningAuthorityLifecycleAndAcceptanceFence(t *testing.T) {
	f := newSecurityFixture(t)
	f.init(t)
	_, err := f.admin.Exec(f.ctx, "SET search_path TO bnpl")
	require.NoError(t, err)
	_, err = f.admin.Exec(f.ctx, agreementfixture.SeedTemplateSQL)
	require.NoError(t, err)
	store, err := filesystem.New(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	merchants := merchantprofilerp.New()
	authorities := signingauthorityrp.New()
	agreements := agreementrp.New()
	useCase := func(authRepo repo.SigningAuthority, agreementRepo repo.Agreement) *agreementuc.UseCase {
		uc, err := agreementuc.New(
			f.runtime,
			agreementRepo,
			creditaccountrp.NewGuaranteeRepo(),
			authRepo,
			decisionrp.New(),
			store,
			pdfnoop.New(),
			uuidgen.New(),
			fingerprint.New(),
			adapterclock.NewSystem(time.UTC, time.UTC),
			model.DevelopmentRuntimeEnvironment,
			merchants,
			commandreceiptrp.New(),
			generationDisabled{},
			merchantAgreementTestReference{},
			merchantreferenceversionrp.New(),
		)
		require.NoError(t, err)
		return uc
	}
	uc := useCase(authorities, agreements)
	merchantAccess, err := agreementuc.NewMerchantAccess(uc, f.runtime, merchants)
	require.NoError(t, err)
	ctxFor := func(parent context.Context, actor model.SubjectID, perms ...permission.Permission) context.Context {
		values := make([]string, 0, len(perms))
		for _, p := range perms {
			values = append(values, p.Code)
		}

		return permission.WithAuthContext(parent, permission.AuthContext{SubjectID: actor, Permissions: values})
	}
	maker := model.SubjectID(uuid.New())
	reviewer := model.SubjectID(uuid.New())
	makerCtx := ctxFor(f.ctx, maker, permission.SigningAuthoritiesManageAny, permission.SigningAuthoritiesReviewAny)
	reviewCtx := ctxFor(f.ctx, reviewer, permission.SigningAuthoritiesReviewAny, permission.SigningAuthoritiesReadAny)
	pdf := []byte("%PDF-1.7\nSynthetic, private signing authority test evidence\n%%EOF\n")
	createMerchant := func(t *testing.T) (model.MerchantProfileID, model.ExternalMerchantID) {
		t.Helper()
		profile, external := model.MerchantProfileID(uuid.New()), model.ExternalMerchantID(uuid.New())
		_, err := f.admin.Exec(f.ctx, `INSERT INTO merchant_profiles(id,external_merchant_id,display_name,status,risk_tier,max_tenure_months,jurisdiction,external_subject_id)
   VALUES($1,$2,'Synthetic merchant','active','low',12,'IR',$3)`, profile, external, testAgreementContractingSubject)
		require.NoError(t, err)
		return profile, external
	}
	issue := func(t *testing.T, profile model.MerchantProfileID, external model.ExternalMerchantID, required int) agreementuc.AcceptInput {
		t.Helper()
		id := model.AgreementID(uuid.New())
		digest := strings.Repeat("a", 64)
		snapshot, err := agreementfixture.MerchantPartySnapshot(external, testAgreementContractingSubject, 1, time.Now().UTC())
		require.NoError(t, err)
		_, err = f.admin.Exec(
			f.ctx,
			`INSERT INTO agreements(id,agreement_type,template_id,template_version,party_type,
    merchant_profile_id,status,document_storage_key,document_sha256,created_by,valid_from,required_acceptance_count,party_snapshot)
    VALUES($1,'merchant_cooperation',$2,1,'merchant',$3,'pending_acceptance','fixture/document.pdf',$4,$5,now()-interval '10 second',$6,$7::jsonb)`,
			id,
			agreementfixture.MerchantCooperationTemplateID,
			profile,
			digest,
			maker,
			required,
			snapshot,
		)
		require.NoError(t, err)
		return agreementuc.AcceptInput{CommandID: uuid.New(), AgreementID: id, DocumentSHA256: digest, TemplateVersion: 1,
			Evidence: json.RawMessage(`{"actor_id":"untrusted-local-test","user_agent":"ignored"}`)}
	}
	onboard := func(t *testing.T, profile model.MerchantProfileID, signer model.SubjectID, prior *model.SigningAuthorityID) model.SigningAuthority {
		t.Helper()
		in := agreementuc.SubmitAuthorityInput{
			CommandID: uuid.New(), Signer: signer, PartyType: model.MerchantAgreementPartyType, PartyID: profile.UUID(),
			Scope: model.SigningScope{Version: 1, AgreementType: model.MerchantCooperationAgreementType},
			Title: "Director", ValidFrom: time.Now().UTC().Add(-time.Hour), EvidenceSource: "Registry record",
			EvidenceReference: "Synthetic registry reference", EvidenceDocument: pdf, SupersedesID: prior,
		}
		pending, err := uc.SubmitSigningAuthority(makerCtx, in)
		require.NoError(t, err)
		require.Equal(t, model.PendingReviewSigningAuthorityStatus, pending.Status)
		require.NotEmpty(t, pending.EvidenceSHA256)
		underReview := agreementuc.ReviewAuthorityInput{CommandID: uuid.New(), AuthorityID: pending.ID, Action: agreementuc.ValidateSigningAuthority}
		checked, err := uc.ReviewSigningAuthority(makerCtx, underReview)
		require.NoError(t, err)
		require.Equal(t, maker, *checked.ValidatedBy)
		approval := agreementuc.ReviewAuthorityInput{CommandID: uuid.New(), AuthorityID: pending.ID, Action: agreementuc.ApproveSigningAuthority}
		_, err = uc.ReviewSigningAuthority(makerCtx, approval)
		require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
		approved, err := uc.ReviewSigningAuthority(reviewCtx, approval)
		require.NoError(t, err)
		require.True(t, approved.HasVerifiedEvidence())
		require.NotNil(t, approved.LastDecisionID)
		return approved
	}
	waitBlocked := func(t *testing.T) {
		t.Helper()
		require.Eventually(
			t,
			func() bool {
				var blocked bool
				err := f.admin.QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE usename='bnpl'
     AND datname=current_database() AND wait_event_type='Lock' AND cardinality(pg_blocking_pids(pid))>0
     AND query LIKE '%signing_authorities WHERE id = $1 FOR UPDATE%')`).Scan(&blocked)
				return err == nil && blocked
			},
			5*time.Second,
			10*time.Millisecond,
			"application transaction should wait for the other signing authority row lock",
		)
	}
	waitPause := func(t *testing.T, paused <-chan struct{}) {
		t.Helper()
		select {
		case <-paused:

		case <-time.After(5 * time.Second):
			t.Fatal("application transaction did not reach transaction fence")
		}
	}
	assertCount := func(t *testing.T, id model.AgreementID, want int) {
		t.Helper()
		var count int
		require.NoError(t, f.admin.QueryRow(f.ctx, `SELECT count(*) FROM agreement_acceptances WHERE agreement_id=$1`, id).Scan(&count))
		require.Equal(t, want, count)
	}
	t.Run("authoritative floor advances while acceptance waits for party", func(t *testing.T) {
		profile, external := createMerchant(t)
		in := issue(t, profile, external, 1)
		in.Signer = model.SubjectID(uuid.New())
		onboard(t, profile, in.Signer, nil)
		acceptCtx := permission.WithMerchantWorkspace(ctxFor(f.ctx, in.Signer, permission.AgreementsAcceptMerchant), permission.MerchantWorkspace{
			MerchantID: external, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		})
		lock, err := f.admin.Begin(f.ctx)
		require.NoError(t, err)
		t.Cleanup(func() { _ = lock.Rollback(context.WithoutCancel(f.ctx)) })
		observer, err := pgx.ConnectConfig(f.ctx, f.admin.Config().Copy())
		require.NoError(t, err)
		t.Cleanup(func() { _ = observer.Close(context.WithoutCancel(f.ctx)) })
		var holderPID int32
		require.NoError(t, lock.QueryRow(f.ctx, "SELECT pg_backend_pid() FROM bnpl.merchant_profiles WHERE id=$1 FOR UPDATE", profile).Scan(&holderPID))

		result := make(chan error, 1)
		go func() {
			_, acceptErr := merchantAccess.Accept(acceptCtx, external, in)
			result <- acceptErr
		}()
		var premature error
		var waiting bool
		require.Eventually(t, func() bool {
			select {
			case premature = <-result:
				return true

			default:
			}

			err := observer.QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
				WHERE $1=ANY(pg_blocking_pids(pid)) AND query LIKE '%merchant_profiles%FOR UPDATE%')`, holderPID).Scan(&waiting)
			return err == nil && waiting
		}, 5*time.Second, 10*time.Millisecond, "acceptance must pass remote preparation and wait on the party fence")
		require.True(t, waiting, "acceptance returned before acquiring party lock: %v", premature)

		newFact := merchant.MerchantRef{
			MerchantID: external, ContractingSubjectID: model.ExternalSubjectID(uuid.New()),
			AggregateVersion: 2, CommercialStatus: merchant.OperationalStatusActive, ObservedAt: time.Now().UTC(),
		}
		err = f.runtime.Conn(f.ctx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				q := merchantreferenceversionrp.New().Tx(tx)
				_, err := q.Observe(ctx, newFact.VersionObservation())
				return err
			})
		})
		require.NoError(t, err)
		require.NoError(t, lock.Commit(f.ctx))
		err = <-result
		require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable), "%v", err)
		assertCount(t, in.AgreementID, 0)
		var status model.AgreementStatus
		require.NoError(t, f.admin.QueryRow(f.ctx, "SELECT status FROM agreements WHERE id=$1", in.AgreementID).Scan(&status))
		require.Equal(t, model.PendingAcceptanceAgreementStatus, status)
		var receipts int
		require.NoError(t, f.admin.QueryRow(f.ctx, "SELECT count(*) FROM admin_command_receipts WHERE command_id=$1", in.CommandID).Scan(&receipts))
		require.Zero(t, receipts)
	})
	t.Run("concurrent exact acceptance persists one signature and receipt", func(t *testing.T) {
		profile, external := createMerchant(t)
		in := issue(t, profile, external, 1)
		in.Signer = model.SubjectID(uuid.New())
		onboard(t, profile, in.Signer, nil)
		acceptCtx := permission.WithMerchantWorkspace(ctxFor(f.ctx, in.Signer, permission.AgreementsAcceptMerchant), permission.MerchantWorkspace{
			MerchantID: external, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		})
		type result struct {
			out agreementuc.Output
			err error
		}
		start := make(chan struct{})
		results := make(chan result, 2)
		for range 2 {
			go func() {
				<-start
				out, err := merchantAccess.Accept(acceptCtx, external, in)
				results <- result{out: out, err: err}
			}()
		}

		close(start)
		a, b := <-results, <-results
		require.NoError(t, a.err)
		require.NoError(t, b.err)
		require.NotNil(t, a.out.Acceptance)
		require.NotNil(t, b.out.Acceptance)
		require.Equal(t, a.out.Acceptance.ID, b.out.Acceptance.ID)
		require.NotEqual(t, a.out.Replayed, b.out.Replayed)
		assertCount(t, in.AgreementID, 1)

		var receipts int
		receiptRow := f.admin.QueryRow(f.ctx, "SELECT count(*) FROM admin_command_receipts WHERE command_id=$1", in.CommandID)
		require.NoError(t, receiptRow.Scan(&receipts))
		require.Equal(t, 1, receipts)
	})
	t.Run("revocation commits first", func(t *testing.T) {
		profile, external := createMerchant(t)
		in := issue(t, profile, external, 1)
		in.Signer = model.SubjectID(uuid.New())
		approved := onboard(t, profile, in.Signer, nil)
		paused, proceed := make(chan struct{}), make(chan struct{})
		stop := func() {
			select {
			case <-proceed:

			default:
				close(proceed)
			}
		}
		defer stop()
		writer := useCase(pauseAuthorityRepo{authorities, paused, proceed}, agreements)
		revErr := make(chan error, 1)
		go func() {
			_, err := writer.ReviewSigningAuthority(reviewCtx, agreementuc.ReviewAuthorityInput{
				CommandID: uuid.New(), AuthorityID: approved.ID, Action: agreementuc.RevokeSigningAuthority,
			})
			revErr <- err
		}()
		waitPause(t, paused)
		acceptCtx := permission.WithMerchantWorkspace(ctxFor(f.ctx, in.Signer, permission.AgreementsAcceptMerchant), permission.MerchantWorkspace{
			MerchantID: external, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		})
		accepted := make(chan error, 1)
		go func() { _, err := merchantAccess.Accept(acceptCtx, external, in); accepted <- err }()
		waitBlocked(t)
		stop()
		require.NoError(t, <-revErr)
		err := <-accepted
		require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
		assertCount(t, in.AgreementID, 0)
		revoked, err := uc.GetSigningAuthority(reviewCtx, approved.ID)
		require.NoError(t, err)
		require.Equal(t, model.RevokedSigningAuthorityStatus, revoked.Status)
		require.Equal(t, approved.ReviewedAt, revoked.ReviewedAt)
		fresh := onboard(t, profile, in.Signer, &approved.ID)
		require.Equal(t, approved.ID, *fresh.SupersedesID)
		out, err := merchantAccess.Accept(acceptCtx, external, in)
		require.NoError(t, err)
		require.Equal(t, fresh.ID, out.Acceptance.SigningAuthorityID)
	})
	t.Run("acceptance commits first and exact historical receipt survives", func(t *testing.T) {
		profile, external := createMerchant(t)
		in := issue(t, profile, external, 1)
		in.Signer = model.SubjectID(uuid.New())
		approved := onboard(t, profile, in.Signer, nil)
		paused, proceed := make(chan struct{}), make(chan struct{})
		stop := func() {
			select {
			case <-proceed:

			default:
				close(proceed)
			}
		}
		defer stop()
		writer := useCase(authorities, pauseAgreementRepo{agreements, paused, proceed})
		acceptedAccess, err := agreementuc.NewMerchantAccess(writer, f.runtime, merchants)
		require.NoError(t, err)
		acceptCtx := permission.WithMerchantWorkspace(ctxFor(f.ctx, in.Signer, permission.AgreementsAcceptMerchant), permission.MerchantWorkspace{
			MerchantID: external, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		})
		accepted := make(chan agreementuc.Output, 1)
		acceptErr := make(chan error, 1)
		go func() { out, err := acceptedAccess.Accept(acceptCtx, external, in); accepted <- out; acceptErr <- err }()
		waitPause(t, paused)
		revErr := make(chan error, 1)
		go func() {
			_, err := uc.ReviewSigningAuthority(reviewCtx, agreementuc.ReviewAuthorityInput{
				CommandID: uuid.New(), AuthorityID: approved.ID, Action: agreementuc.RevokeSigningAuthority,
			})
			revErr <- err
		}()
		waitBlocked(t)
		stop()
		require.NoError(t, <-acceptErr)
		require.NoError(t, <-revErr)
		original := <-accepted
		require.Equal(t, model.ActiveAgreementStatus, original.Agreement.Status)
		_, err = uc.Terminate(ctxFor(f.ctx, maker, permission.AgreementsManageAny), agreementuc.LifecycleInput{
			CommandID: uuid.New(), AgreementID: in.AgreementID, Actor: maker,
		})
		require.NoError(t, err)
		readCtx := permission.WithMerchantWorkspace(ctxFor(f.ctx, in.Signer, permission.AgreementsReadMerchant), permission.MerchantWorkspace{
			MerchantID: external, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		})
		current, err := merchantAccess.Get(readCtx, external, in.AgreementID)
		require.NoError(t, err)
		require.Equal(t, model.TerminatedAgreementStatus, current.Agreement.Status)
		_, otherExternal := createMerchant(t)
		otherCtx := permission.WithMerchantWorkspace(ctxFor(f.ctx, in.Signer, permission.AgreementsReadMerchant, permission.AgreementsAcceptMerchant), permission.MerchantWorkspace{
			MerchantID: otherExternal, Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		})
		_, err = merchantAccess.GetDocument(otherCtx, otherExternal, in.AgreementID)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)
		_, err = merchantAccess.Accept(otherCtx, otherExternal, in)
		require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "%v", err)

		replayed, err := merchantAccess.Accept(acceptCtx, external, in)
		require.NoError(t, err)
		require.True(t, replayed.Replayed)
		require.Equal(t, original.Agreement.Status, replayed.Agreement.Status)
		require.Equal(t, original.Acceptance.ID, replayed.Acceptance.ID)
		require.Equal(t, original.Decision.ID, replayed.Decision.ID)
		require.Equal(t, approved.ID, replayed.Acceptance.SigningAuthorityID)
		var evidence map[string]any
		require.NoError(t, json.Unmarshal(replayed.Acceptance.Evidence, &evidence))
		require.Equal(t, in.Signer.String(), evidence["actor_id"])
		require.Equal(t, approved.EvidenceSHA256, evidence["signing_authority_evidence_sha256"])
		require.Equal(t, approved.LastDecisionID.String(), evidence["signing_authority_approval_decision_id"])
		require.NotEmpty(t, evidence["correlation_id"])
		require.NotContains(t, evidence, "user_agent")
		assertCount(t, in.AgreementID, 1)
		document, digest, err := uc.GetSigningAuthorityDocument(reviewCtx, approved.ID)
		require.NoError(t, err)
		require.Equal(t, pdf, document)
		require.Equal(t, approved.EvidenceSHA256, digest)
		_, _, err = uc.GetSigningAuthorityDocument(acceptCtx, approved.ID)
		require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
	})
}

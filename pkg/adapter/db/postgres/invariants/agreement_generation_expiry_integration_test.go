//go:build development && integration

package invariants

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/businesspartnerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/signingauthorityrp"
	identitynoop "github.com/parstis/bnpl-backend/pkg/adapter/external/services/identityorg/noop"
	merchantnoop "github.com/parstis/bnpl-backend/pkg/adapter/external/services/merchant/noop"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/test/support/financingplanfixture"
)

type issuanceTestClock struct {
	adapterclock.Fixed
	elapsed atomic.Int64
}

func (c *issuanceTestClock) Now() time.Time {
	return c.Fixed.Now().Add(time.Duration(c.elapsed.Load()))
}

type unusedIssuanceExpiryPolicies struct{ agreementuc.AgreementPolicies }

type issuanceExpirySource struct {
	*agreementuc.AuthoritativeGenerationSource // use the actual transactional Merchant/profile version fence
	parties                                    model.AgreementPartySnapshot
	clock                                      *issuanceTestClock
}

func (s issuanceExpirySource) ResolveParties(context.Context, agreementuc.GenerateInput) (model.AgreementPartySnapshot, error) {
	return s.parties, nil
}

func (s issuanceExpirySource) RevalidateMerchantLegalEvidence(context.Context, agreementuc.GenerateInput, model.AgreementPartySnapshot) (int64, error) {
	evidence := s.parties.Counterparty.MerchantLegal
	if evidence.ValidUntil != nil && !s.clock.Now().Before(*evidence.ValidUntil) {
		return 0, cerr.Conflict(errors.New("synthetic provider evidence expired"))
	}

	return s.parties.Counterparty.MerchantVersion, nil
}

func (issuanceExpirySource) MerchantCommercialTerms(context.Context, repo.Tx, agreementuc.GenerateInput, model.AgreementPartySnapshot) (model.MerchantAgreementTerms, error) {
	return model.MerchantAgreementTerms{
		Schema:   model.AgreementSnapshotVersion,
		Currency: model.IRRCurrency,
		Rows: []model.MerchantAgreementCommercialRow{{
			PlanID:           model.FinancingPlanID(financingplanfixture.PayIn3PlanID),
			PlanVersionID:    model.FinancingPlanVersionID(financingplanfixture.PayIn3VersionID),
			PlanVersion:      1,
			PlanCode:         "pay_in_3",
			InstallmentCount: 3,
			Schedule: model.FinancingSchedule{Installments: []model.FinancingScheduleEntry{
				{Sequence: 1, DueKind: model.MonthsAfterPurchaseFinancingDue, Months: 1},
				{Sequence: 2, DueKind: model.MonthsAfterPurchaseFinancingDue, Months: 2},
				{Sequence: 3, DueKind: model.MonthsAfterPurchaseFinancingDue, Months: 3},
			}},
			Channel:            model.OnlinePurchaseChannel,
			CommissionPolicy:   model.AgreementPolicyRef{ID: "test-commission", Version: "1"},
			SettlementPolicy:   model.AgreementPolicyRef{ID: "test-settlement", Version: "1"},
			SettlementSchedule: []model.AgreementSettlementTerm{{MonthOffset: 1, DayOfMonth: 5, ShareBPS: 10000}},
		}},
	}, nil
}

func TestPostgreSQLAgreementIssuanceRechecksLegalExpiryAfterLocks(t *testing.T) {
	const waitWindow = time.Minute
	testCases := []struct {
		name      string
		lockTable string
		elapsed   time.Duration
		noExpiry  bool
		wantIssue bool
	}{
		{name: "valid through profile lock wait", lockTable: "merchant_profiles", elapsed: waitWindow - time.Second, wantIssue: true},
		{name: "expires at exact boundary behind profile lock", lockTable: "merchant_profiles", elapsed: waitWindow},
		{name: "expires behind draft lock", lockTable: "agreements", elapsed: waitWindow + time.Second},
		{name: "no expiry behind draft lock", lockTable: "agreements", elapsed: waitWindow + time.Second, noExpiry: true, wantIssue: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, true)
			profile := model.MerchantProfileID(uuid.New())
			merchant := model.ExternalMerchantID(uuid.New())
			subject := model.ExternalSubjectID(uuid.New())
			f.exec(
				t,
				`INSERT INTO merchant_profiles(id,external_merchant_id,external_subject_id,display_name,status,risk_tier,max_tenure_months,jurisdiction)
				VALUES($1,$2,$3,'Synthetic merchant','active','low',12,'IR')`,
				profile,
				merchant,
				subject,
			)
			start := time.Date(
				2026,
				time.December,
				13,
				12,
				0,
				0,
				0,
				time.UTC,
			)
			clock := &issuanceTestClock{Fixed: adapterclock.NewFixed(start, time.UTC)}
			expires := start.Add(waitWindow)
			legal := &model.MerchantAgreementLegalFacts{
				MerchantID:        merchant,
				SubjectID:         subject,
				Kind:              "individual",
				NationalCode:      "0012345678",
				LegalDataVersion:  "legal-1",
				EvidenceReference: "test-legal-evidence",
				VerifiedAt:        start.Add(-time.Hour),
				ValidUntil:        &expires,
			}
			if tc.noExpiry {
				legal.ValidUntil = nil
			}

			issuer := model.AgreementPartyFacts{
				LegalName: "Issuer fixture", RegistrationID: "legal-fixture-2", ExternalID: "test-issuer",
				Source: "bnpl_issuer_configuration", SourceRevision: 1,
			}
			profiles := merchantprofilerp.New()
			versions := merchantreferenceversionrp.New()
			refs := merchantnoop.NewReferenceClient()
			authoritative, err := agreementuc.NewAuthoritativeGenerationSource(
				f.pool,
				profiles,
				versions,
				businesspartnerrp.New(),
				financingplanrp.New(),
				refs,
				merchantnoop.NewLegalReferenceClient(),
				identitynoop.New(),
				unusedIssuanceExpiryPolicies{}, // commercial terms are the explicit fixture override above
				issuer,
				clock,
			)
			require.NoError(t, err)
			source := issuanceExpirySource{
				AuthoritativeGenerationSource: authoritative, clock: clock,
				parties: model.AgreementPartySnapshot{
					Schema: model.AgreementSnapshotVersion, Name: "Synthetic merchant", Issuer: issuer,
					Counterparty: model.AgreementPartyFacts{
						LegalName: "Synthetic merchant", Source: "merchant_legal_reference_v1",
						MerchantVersion: 1, MerchantLegal: legal,
					},
				},
			}

			ready, release := make(chan struct{}, 1), make(chan struct{})
			renderer := &generationFixtureRenderer{ready: ready, release: release}
			store := &generationFixtureStorage{values: make(map[string]generationBlob)}
			use, err := agreementuc.New(
				f.pool,
				agreementrp.New(),
				creditaccountrp.NewGuaranteeRepo(),
				signingauthorityrp.New(),
				decisionrp.New(),
				store,
				renderer,
				uuidgen.New(),
				sha256fingerprint.New(),
				clock,
				model.DevelopmentRuntimeEnvironment,
				profiles,
				commandreceiptrp.New(),
				source,
				refs,
				versions,
			)
			require.NoError(t, err)
			in := agreementuc.GenerateInput{
				CommandID: uuid.New(), TemplateCode: "merchant_cooperation_fixture",
				AgreementType: model.MerchantCooperationAgreementType, MerchantProfileID: &profile,
				GuaranteedLimitCurrency: model.IRRCurrency, RequiredAcceptanceCount: 1,
				Actor: model.SubjectID(uuid.New()),
				MerchantTerms: agreementuc.MerchantTermsProposal{
					PlanIDs:  []model.FinancingPlanID{model.FinancingPlanID(financingplanfixture.PayIn3PlanID)},
					Channels: []model.PurchaseChannel{model.OnlinePurchaseChannel},
				},
			}

			ctx, cancel := context.WithCancel(f.ctx)
			defer cancel()
			type result struct {
				out agreementuc.Output
				err error
			}
			done := make(chan result, 1)
			go func() {
				out, err := use.GenerateAgreement(ctx, in)
				done <- result{out: out, err: err}
			}()
			select {
			case <-ready:

			case got := <-done:
				t.Fatalf("generation exited before the render checkpoint: %v", got.err)

			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}

			var draftID uuid.UUID
			var frozen []byte
			var draftContentType string
			draftRow := f.pool.Pool.QueryRow(
				ctx,
				`SELECT id, party_snapshot, document_content_type FROM agreements WHERE generation_command_id=$1`,
				in.CommandID,
			)
			require.NoError(t, draftRow.Scan(&draftID, &frozen, &draftContentType))
			holder, err := f.pool.Pool.Begin(ctx)
			require.NoError(t, err)
			defer func() { _ = holder.Rollback(f.ctx) }()
			var holderPID int32
			require.NoError(t, holder.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&holderPID))
			if tc.lockTable == "merchant_profiles" {
				_, err = holder.Exec(ctx, "SELECT id FROM merchant_profiles WHERE id=$1 FOR UPDATE", profile)
			} else {
				_, err = holder.Exec(ctx, "SELECT id FROM agreements WHERE id=$1 FOR UPDATE", draftID)
			}

			require.NoError(t, err)
			close(release)
			require.Eventually(t, func() bool {
				var blocked bool
				err := f.pool.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
					WHERE $1=ANY(pg_blocking_pids(pid)) AND query LIKE $2)`, holderPID, "%"+tc.lockTable+"%FOR UPDATE%").Scan(&blocked)
				return err == nil && blocked
			}, time.Second, 5*time.Millisecond, "finalization never reached the specified PostgreSQL row lock")

			clock.elapsed.Store(int64(tc.elapsed))
			require.NoError(t, holder.Commit(ctx))
			var got result
			select {
			case got = <-done:

			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}

			var status, key, digest, contentType string
			var persisted []byte
			agreementRow := f.pool.Pool.QueryRow(
				ctx,
				`SELECT status, document_storage_key, document_sha256,
				document_content_type, party_snapshot FROM agreements WHERE id=$1`,
				draftID,
			)
			require.NoError(t, agreementRow.Scan(
				&status,
				&key,
				&digest,
				&contentType,
				&persisted,
			))
			var receipts int
			require.NoError(t, f.pool.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_command_receipts WHERE command_id=$1`, in.CommandID).Scan(&receipts))

			require.Equal(t, frozen, persisted, "issuance must not rewrite legal evidence")
			require.Len(t, store.values, 1, "the reserved artifact remains available")
			if tc.wantIssue {
				require.NoError(t, got.err)
				require.Equal(t, "pending_acceptance", status)
				require.Equal(t, got.out.Agreement.DocumentStorageKey, key)
				require.NotEmpty(t, key)
				require.NotEmpty(t, digest)
				require.Equal(t, "application/pdf", contentType)
				require.Equal(t, 1, receipts)
				clock.elapsed.Store(int64(waitWindow + time.Hour))
				replay, err := use.GenerateAgreement(ctx, in)
				require.NoError(t, err)
				require.True(t, replay.Replayed)
				require.Equal(t, got.out.Agreement.ID, replay.Agreement.ID)
				requireMalformedGeneratedMerchantEvidenceRejected(t, f, draftID)
			} else {
				require.True(t, cerr.IsCode(got.err, cerr.CodeConflict), "%+v", got.err)
				require.ErrorContains(t, got.err, "reserved legal evidence expired before issuance")
				require.Equal(t, "draft", status)
				require.Empty(t, key)
				require.Empty(t, digest)
				require.Equal(t, draftContentType, contentType)
				require.Zero(t, receipts)
			}
		})
	}
}

// A protected official snapshot may omit legacy registration, but must carry
// its own typed evidence. Check the exact database constraint on a new draft.
func requireMalformedGeneratedMerchantEvidenceRejected(t *testing.T, f *fixture, draft uuid.UUID) {
	t.Helper()
	_, err := f.pool.Pool.Exec(
		f.ctx,
		`INSERT INTO agreements (
			agreement_type, template_id, template_version, party_type, merchant_profile_id, status,
			generation_command_id, generation_fingerprint, party_snapshot, terms_snapshot, created_by
		)
		SELECT agreement_type, template_id, template_version, party_type, merchant_profile_id, 'draft',
			$2, generation_fingerprint, party_snapshot #- '{counterparty,merchant_legal,legal_data_version}',
			terms_snapshot, created_by
		FROM agreements WHERE id=$1`,
		draft,
		uuid.New(),
	)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "23514", pgErr.Code)
	require.Equal(t, "chk_agreements_generated_snapshot", pgErr.ConstraintName)
}

//go:build development && e2e

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// TestE2E_AnnexConsentResumesIssuingApplication exercises actual HTTP,
// durable PostgreSQL consent, Gotenberg and the production continuation worker.
func TestE2E_AnnexConsentResumesIssuingApplication(t *testing.T) {
	f := newOnboardingConsentFixture(t)
	db, ctx, app := f.db, f.ctx, f.app
	// Genuine Master consent is sufficient to produce a singleton Annex.
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
	issued := f.readWizard()
	require.Len(t, issued.Points, 1)
	point := issued.Points[0].ID
	require.Len(t, issued.Points[0].Annexes, 1)
	original := f.draftID
	annex := issued.Points[0].Annexes[0]

	// A second seal can also have the same timestamp as its sibling. The
	// immutable origin must not depend on any ordering of those applications.
	second := sealLaterSamePointApplication(t, f)
	third := sealOnboardingBinding(t, f, f.merchantHeaders, "synthetic-social-channel")
	var sameTime bool
	require.NoError(t, db.QueryRow(ctx, `SELECT a.sealed_at=b.sealed_at FROM bnpl.merchant_onboarding_drafts a CROSS JOIN bnpl.merchant_onboarding_drafts b WHERE a.id=$1 AND b.id=$2`, second, third.ID).Scan(&sameTime))
	require.True(t, sameTime)
	assertAnnexOrigin(t, f, annex.ID, original, f.draftRevision)
	assertAnnexOriginDBGuard(t, f, annex.ID, second)

	// Exact command replay is accepted once; a new command cannot add another
	// immutable consent to the same issued document.
	path := "/merchant/acceptance-point-annexes/" + annex.ID.String() + "/accept"
	ack := map[string]any{"accepted": true, "template_id": annex.TemplateID, "template_version": annex.TemplateVersion, "document_sha256": annex.Digest}
	pdf := callFakePartnerCheckout(t, f.router, fakePartnerRequest{method: http.MethodGet, path: "/api/v1/merchant/agreements/" + annex.ID.String() + "/document", headers: f.merchantHeaders, status: http.StatusOK})
	require.True(t, bytes.HasPrefix(pdf.Body.Bytes(), []byte("%PDF-")))
	require.Equal(t, annex.Digest, fmt.Sprintf("%x", sha256.Sum256(pdf.Body.Bytes())))
	command := withNewCommand(f.signerHeaders)
	payload, err := json.Marshal(ack)
	require.NoError(t, err)
	start := make(chan struct{})
	statuses := make(chan int, 2)
	for range 2 {
		go func() {
			<-start
			req := httptest.NewRequest(http.MethodPost, "/api/v1"+path, strings.NewReader(string(payload)))
			req.Header.Set("Content-Type", "application/json")
			for key, value := range command {
				req.Header.Set(key, value)
			}
			rec := httptest.NewRecorder()
			f.router.ServeHTTP(rec, req)
			statuses <- rec.Code
		}()
	}
	close(start)
	for range 2 {
		select {
		case status := <-statuses:
			require.Equal(t, http.StatusOK, status)
		case <-time.After(30 * time.Second):
			t.Fatal("concurrent Annex replay did not finish")
		}
	}
	f.client.post(path, withNewCommand(f.signerHeaders), ack, http.StatusConflict)
	var count int
	var scheduled model.MerchantOnboardingDraftID
	require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.merchant_onboarding_continuations c JOIN bnpl.merchant_onboarding_consents consent ON consent.command_id=c.consent_command_id WHERE consent.agreement_id=$1`, annex.ID).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, db.QueryRow(ctx, `SELECT c.draft_id FROM bnpl.merchant_onboarding_continuations c JOIN bnpl.merchant_onboarding_consents consent ON consent.command_id=c.consent_command_id WHERE consent.agreement_id=$1`, annex.ID).Scan(&scheduled))
	require.Equal(t, original, scheduled, "Annex acceptance must resume its actual issuing application, not a later unadvanced same-Point draft")

	// The ordinary scheduler applies the existing legal, review and financial
	// gates; a second draft must not gain its own continuation as a side effect.
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
	var completed, active, sibling int
	require.NoError(t, db.QueryRow(ctx, `SELECT (SELECT count(*) FROM bnpl.merchant_onboarding_continuations c JOIN bnpl.merchant_onboarding_consents consent ON consent.command_id=c.consent_command_id WHERE consent.agreement_id=$1 AND c.draft_id=$2 AND c.disposition='completed'), (SELECT count(*) FROM bnpl.merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$3 AND to_status='active'), (SELECT count(*) FROM bnpl.merchant_onboarding_continuations WHERE draft_id IN ($4,$5))`, annex.ID, original, point, second, third.ID).Scan(&completed, &active, &sibling))
	require.Equal(t, 1, completed)
	require.Equal(t, 1, active)
	require.Zero(t, sibling)
}

// TestE2E_DirectPointActivationCannotSelectLaterUnreviewedApplication proves
// that the Point-scoped direct endpoint cannot use a new seal to bypass the
// issuing application's real Admin rejection.
func TestE2E_DirectPointActivationCannotSelectLaterUnreviewedApplication(t *testing.T) {
	f := newOnboardingConsentFixture(t)
	require.NoError(t, f.app.ProcessMerchantOnboardingContinuations(f.ctx))
	issued := f.readWizard()
	require.Len(t, issued.Points, 1)
	point := issued.Points[0].ID
	require.Len(t, issued.Points[0].Annexes, 1)
	f.accept("/merchant/acceptance-point-annexes/", issued.Points[0].Annexes[0])

	// Generate the application review through the real worker's authoritative
	// readiness failure, rather than inserting a synthetic rejected state.
	healthy := f.app.External.CheckoutPaymentClient
	f.app.External.CheckoutPaymentClient = pointCheckoutFCFixture{Client: healthy, read: func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
		return model.SettlementDestinationReference{}, cerr.Conflict(checkoutpayment.ErrSettlementDestinationNotReady)
	}}
	if err := f.app.ProcessMerchantOnboardingContinuations(f.ctx); err != nil {
		require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	}

	held := f.readWizard()
	require.NotNil(t, held.Review)
	require.Equal(t, model.RequiredOnboardingReviewStatus, held.Review.Status)
	require.Equal(t, "point_activation_pending", held.Review.Stage)
	body := map[string]any{"external_merchant_id": f.merchant, "expected_review_revision": held.Review.Revision, "action": "reject", "reason": "Invalid settlement destination"}
	f.client.post("/admin/merchant/onboarding/applications/"+f.draftID.String()+"/review", withNewCommand(f.adminHeaders), body, http.StatusOK)
	require.Equal(t, model.RejectedOnboardingReviewStatus, f.readWizard().Review.Status)

	second := sealLaterSamePointApplication(t, f)
	f.app.External.CheckoutPaymentClient = healthy
	f.client.post("/merchant/acceptance-points/"+point.String()+"/activate", withNewCommand(f.merchantHeaders), map[string]any{"expected_revision": held.Points[0].LifecycleRevision}, http.StatusConflict)
	var active, siblingReviews int
	require.NoError(t, f.db.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM bnpl.merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$1 AND to_status='active'), (SELECT count(*) FROM bnpl.merchant_onboarding_reviews WHERE draft_id=$2)`, point, second).Scan(&active, &siblingReviews))
	require.Zero(t, active)
	require.Zero(t, siblingReviews)
	require.Equal(t, model.RejectedOnboardingReviewStatus, f.readWizard().Review.Status)

	// The rejected application stays rejected, but an independent explicit
	// Advance of the other sealed application may reuse the valid Point Annex.
	var advanced struct {
		Data struct {
			Wizard     merchantparticipationuc.OnboardingWizardStatus `json:"wizard"`
			WaitingFor string                                         `json:"waiting_for"`
		} `json:"data"`
	}
	f.client.decode(f.client.post("/merchant/onboarding/applications/"+second.String()+"/advance", f.merchantHeaders, nil, http.StatusOK), &advanced)
	require.Equal(t, "complete", advanced.Data.WaitingFor)
	require.True(t, advanced.Data.Wizard.OnboardingComplete)
	require.Equal(t, model.RejectedOnboardingReviewStatus, f.readWizard().Review.Status)
	require.NoError(t, f.db.QueryRow(f.ctx, `SELECT count(*) FROM bnpl.merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$1 AND to_status='active'`, point).Scan(&active))
	require.Equal(t, 1, active)
}

func sealLaterSamePointApplication(t *testing.T, f onboardingConsentFixture) model.MerchantOnboardingDraftID {
	t.Helper()
	// Make the baseline timestamp-based selector choose the later application.
	f.clk.Time = f.clk.Time.Add(time.Second)
	second := sealOnboardingBinding(t, f, f.merchantHeaders, "synthetic-social-channel")
	require.NotEqual(t, f.draftID, second.ID)
	var sameBinding, later bool
	require.NoError(t, f.db.QueryRow(f.ctx, `SELECT a.external_merchant_id=b.external_merchant_id AND a.selected_channel_id=b.selected_channel_id AND a.submission_snapshot #>> '{Channel,DestinationRevision}'=b.submission_snapshot #>> '{Channel,DestinationRevision}', b.sealed_at>a.sealed_at FROM bnpl.merchant_onboarding_drafts a CROSS JOIN bnpl.merchant_onboarding_drafts b WHERE a.id=$1 AND b.id=$2`, f.draftID, second.ID).Scan(&sameBinding, &later))
	require.True(t, sameBinding)
	require.True(t, later)
	return second.ID
}

type sealedOnboardingBinding struct {
	ID       model.MerchantOnboardingDraftID `json:"id"`
	Revision int64                           `json:"revision"`
	Sealed   bool                            `json:"sealed"`
}

func sealOnboardingBinding(t *testing.T, f onboardingConsentFixture, headers map[string]string, channel string) sealedOnboardingBinding {
	t.Helper()
	const path = "/merchant/onboarding/draft"
	var draft struct {
		Data sealedOnboardingBinding `json:"data"`
	}
	f.client.decode(f.client.post(path+"?start_new=true", withNewCommand(headers), nil, http.StatusOK), &draft)
	require.False(t, draft.Data.Sealed)
	selection, err := json.Marshal(map[string]any{"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision, "sales_channel_id": channel})
	require.NoError(t, err)
	f.client.decode(callFakePartnerCheckout(t, f.router, fakePartnerRequest{method: http.MethodPut, path: "/api/v1" + path + "/sales-channel", headers: withNewCommand(headers), body: string(selection), status: http.StatusOK}), &draft)
	f.client.decode(f.client.post(path+"/seal", withNewCommand(headers), map[string]any{"draft_id": draft.Data.ID, "expected_revision": draft.Data.Revision}, http.StatusOK), &draft)
	require.True(t, draft.Data.Sealed)
	return draft.Data
}

func assertAnnexOrigin(t *testing.T, f onboardingConsentFixture, annex model.AgreementID, draft model.MerchantOnboardingDraftID, revision int64) {
	t.Helper()
	var gotDraft model.MerchantOnboardingDraftID
	var gotRevision int64
	require.NoError(t, f.db.QueryRow(f.ctx, `SELECT onboarding_origin_draft_id,onboarding_origin_draft_revision FROM bnpl.agreements WHERE id=$1`, annex).Scan(&gotDraft, &gotRevision))
	require.Equal(t, draft, gotDraft)
	require.Equal(t, revision, gotRevision)
}

func assertAnnexOriginDBGuard(t *testing.T, f onboardingConsentFixture, annex model.AgreementID, samePoint model.MerchantOnboardingDraftID) {
	t.Helper()
	// This is an isolated administrative connection: attempt mutation against
	// the trigger itself, not a fabricated production issuance path.
	_, err := f.db.Exec(f.ctx, `UPDATE bnpl.agreements SET onboarding_origin_draft_id=$2 WHERE id=$1`, annex, samePoint)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "23514", pgErr.Code)
	assertAnnexOrigin(t, f, annex, f.draftID, f.draftRevision)

	// The default Merchant Fake exposes a second active website channel; the
	// second social channel belongs to the separate mixed fixture.
	otherChannel := sealOnboardingBinding(t, f, f.merchantHeaders, "synthetic-website-channel-active")
	scope := model.MerchantOutletScope{Kind: model.AllMerchantOutlets}
	otherOwner := model.ExternalMerchantID(uuid.MustParse("11111111-1111-4111-8111-111111111111"))
	otherHeaders := onboardingWorkspaceHeaders(localFakeProviderActor(permission.MerchantParticipationsSubmitMerchant), otherOwner, scope)
	otherMerchant := sealOnboardingBinding(t, f, otherHeaders, "synthetic-annex-channel")
	for _, mismatch := range []struct {
		name     string
		draft    model.MerchantOnboardingDraftID
		revision int64
	}{
		{"revision", f.draftID, f.draftRevision + 1},
		{"channel", otherChannel.ID, otherChannel.Revision},
		{"merchant", otherMerchant.ID, otherMerchant.Revision},
	} {
		t.Run(mismatch.name, func(t *testing.T) {
			// Copy only real reservation material, with a new ID and the invalid
			// origin. Each INSERT must fail at the specific provenance guard.
			_, err := f.db.Exec(f.ctx, `INSERT INTO bnpl.agreements (id, agreement_type, template_id, template_version, party_type, merchant_profile_id, acceptance_point_id, master_agreement_id, status, change_kind, predecessor_id, party_snapshot, terms_snapshot, guaranteed_limit_minor, guaranteed_limit_currency, valid_from, valid_to, required_acceptance_count, created_by, created_at, updated_at, onboarding_origin_draft_id, onboarding_origin_draft_revision)
SELECT $2, agreement_type, template_id, template_version, party_type, merchant_profile_id, acceptance_point_id, master_agreement_id, 'draft', change_kind, predecessor_id, party_snapshot, terms_snapshot, guaranteed_limit_minor, guaranteed_limit_currency, valid_from, valid_to, required_acceptance_count, created_by, created_at, created_at, $3, $4 FROM bnpl.agreements WHERE id=$1`, annex, uuid.New(), mismatch.draft, mismatch.revision)
			var pgErr *pgconn.PgError
			require.ErrorAs(t, err, &pgErr)
			require.Equal(t, "23514", pgErr.Code)
			require.Contains(t, pgErr.Message, "Annex origin requires the exact sealed application and Point")
		})
	}
}

// TestE2E_ManualAnnexConsentWithoutOriginPreservesLegalReuse proves that
// ambiguity restricts only automatic scheduling, not valid Point-level consent.
func TestE2E_ManualAnnexConsentWithoutOriginPreservesLegalReuse(t *testing.T) {
	f := newOnboardingConsentFixture(t)
	second := sealLaterSamePointApplication(t, f)
	var masterConsent uuid.UUID
	require.NoError(t, f.db.QueryRow(f.ctx, `SELECT command_id FROM bnpl.merchant_onboarding_consents WHERE agreement_id=$1`, f.master.ID).Scan(&masterConsent))
	f.client.post("/admin/master-agreements/"+f.master.ID.String()+"/activate", withNewCommand(f.adminHeaders), map[string]any{"consent_command_id": masterConsent}, http.StatusOK)
	var bound struct {
		Data struct {
			ID model.MerchantAcceptancePointID `json:"id"`
		} `json:"data"`
	}
	f.client.decode(f.client.post("/admin/merchant/onboarding/acceptance-points/bind", withNewCommand(f.adminHeaders), map[string]any{"merchant_id": f.merchant, "draft_id": f.draftID, "draft_revision": f.draftRevision}, http.StatusOK), &bound)
	require.False(t, bound.Data.ID.IsZero())
	var plan model.FinancingPlanID
	var version model.FinancingPlanVersionID
	var profile model.MerchantProfileID
	require.NoError(t, f.db.QueryRow(f.ctx, `SELECT p.id,v.id FROM bnpl.financing_plans p JOIN bnpl.financing_plan_versions v ON v.plan_id=p.id AND v.version=p.current_version WHERE p.code='pay_in_4_upfront'`).Scan(&plan, &version))
	require.NoError(t, f.db.QueryRow(f.ctx, `SELECT merchant_profile_id FROM bnpl.merchant_acceptance_points WHERE id=$1`, bound.Data.ID).Scan(&profile))
	grant := localFakeProviderActor(permission.MerchantFinancingEligibilitiesManageAny, permission.MerchantPurchaseChannelEligibilitiesManageAny)
	f.client.post("/admin/merchant/onboarding/acceptance-points/eligibility", onboardingCommand(grant), map[string]any{"merchant_id": f.merchant, "point_id": bound.Data.ID, "plan_id": plan, "plan_version_id": version, "status": "approved"}, http.StatusOK)
	const reservePath = "/admin/acceptance-point-annexes"
	var annex struct {
		Data merchantparticipationuc.OnboardingWizardDocument `json:"data"`
	}
	request := map[string]any{"merchant_profile_id": profile, "point_id": bound.Data.ID, "master_id": f.master.ID, "plan_id": plan, "plan_version_id": version, "expected_approval_revision": 1, "template_code": "fresh_purchase_acceptance_point_commercial_annex"}
	f.client.decode(f.client.post(reservePath, withNewCommand(f.adminHeaders), request, http.StatusOK), &annex)
	require.False(t, annex.Data.ID.IsZero())
	path := reservePath + "/" + annex.Data.ID.String()
	f.client.decode(f.client.post(path+"/issue", withNewCommand(f.adminHeaders), nil, http.StatusOK), &annex)
	var originless bool
	require.NoError(t, f.db.QueryRow(f.ctx, `SELECT onboarding_origin_draft_id IS NULL AND onboarding_origin_draft_revision IS NULL FROM bnpl.agreements WHERE id=$1`, annex.Data.ID).Scan(&originless))
	require.True(t, originless)
	f.accept("/merchant/acceptance-point-annexes/", annex.Data)
	var consent uuid.UUID
	var queued int
	require.NoError(t, f.db.QueryRow(f.ctx, `SELECT command_id FROM bnpl.merchant_onboarding_consents WHERE agreement_id=$1`, annex.Data.ID).Scan(&consent))
	require.NoError(t, f.db.QueryRow(f.ctx, `SELECT count(*) FROM bnpl.merchant_onboarding_continuations WHERE consent_command_id=$1`, consent).Scan(&queued))
	require.Zero(t, queued)
	f.client.post(path+"/activate", withNewCommand(f.adminHeaders), map[string]any{"consent_command_id": consent}, http.StatusOK)
	f.client.post("/merchant/acceptance-points/"+bound.Data.ID.String()+"/activate", withNewCommand(f.merchantHeaders), map[string]any{"expected_revision": 0}, http.StatusConflict)
	var advanced struct {
		Data struct {
			Wizard     merchantparticipationuc.OnboardingWizardStatus `json:"wizard"`
			WaitingFor string                                         `json:"waiting_for"`
		} `json:"data"`
	}
	f.client.decode(f.client.post("/merchant/onboarding/applications/"+second.String()+"/advance", f.merchantHeaders, nil, http.StatusOK), &advanced)
	require.Equal(t, "complete", advanced.Data.WaitingFor)
	require.True(t, advanced.Data.Wizard.OnboardingComplete)
}

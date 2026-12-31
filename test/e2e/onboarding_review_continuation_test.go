//go:build development && e2e

package e2e_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// TestE2E_ReviewDecisionResumesAcceptedPointWithoutMerchantAdvance verifies
// real persisted consent, a domain-blocked worker, and a durable Admin wake.
func TestE2E_ReviewDecisionResumesAcceptedPointWithoutMerchantAdvance(t *testing.T) {
	for _, action := range []string{"approve", "retry", "reject"} {
		t.Run(action, func(t *testing.T) {
			verifyReviewDecisionContinuation(t, action)
		})
	}
}

func verifyReviewDecisionContinuation(t *testing.T, action string) {
	t.Helper()
	f := newOnboardingConsentFixture(t)
	db, ctx, app, clk := f.db, f.ctx, f.app, f.clk
	client, merchant, adminHeaders := f.client, f.merchant, f.adminHeaders
	draftID, readWizard, accept := f.draftID, f.readWizard, f.accept

	// Genuine master consent is sufficient to produce a singleton Annex.
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
	// Read only: no additional browser Advance or implicit acceptance.
	issued := readWizard()
	require.Len(t, issued.Points, 1)
	point := issued.Points[0].ID
	require.Len(t, issued.Points[0].Annexes, 1)
	accept("/merchant/acceptance-point-annexes/", issued.Points[0].Annexes[0])
	// An authoritative NOT_READY result from the FC read-only dependency.
	// This is a real domain failure, not a fabricated review or consent.
	healthy := app.External.CheckoutPaymentClient
	app.External.CheckoutPaymentClient = pointCheckoutFCFixture{Client: healthy, read: func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error) {
		return model.SettlementDestinationReference{}, cerr.Conflict(checkoutpayment.ErrSettlementDestinationNotReady)
	}}
	if err := app.ProcessMerchantOnboardingContinuations(ctx); err != nil {
		require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	}
	state := readWizard()
	require.NotNil(t, state.Review)
	require.Equal(t, model.RequiredOnboardingReviewStatus, state.Review.Status)
	require.Equal(t, "point_activation_pending", state.Review.Stage)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, state.Points[0].Status)
	// Allow prior infra lease backoff to elapse, then run the worker while the
	// application is still held. The buggy implementation completes the row.
	clk.Time = clk.Time.Add(11 * time.Second)
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
	var consentsBefore int
	require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.merchant_onboarding_consents WHERE merchant_profile_id=$1`, state.Profile.ID).Scan(&consentsBefore))
	require.Equal(t, 2, consentsBefore)
	var queuedBefore int
	require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.merchant_onboarding_continuations WHERE completed_at IS NULL AND disposition IN ('ready','waiting_prerequisites') AND next_attempt_at <= $1`, clk.Now()).Scan(&queuedBefore))
	require.Zero(t, queuedBefore, "a held application must not hot-loop")
	// Admin approves retry through actual HTTP and never signs for merchant.
	body := map[string]any{"external_merchant_id": merchant, "expected_review_revision": state.Review.Revision, "action": action, "reason": "FC corrected verified destination"}
	reviewPath := "/admin/merchant/onboarding/applications/" + draftID.String() + "/review"
	command := withNewCommand(adminHeaders)
	client.post(reviewPath, command, body, http.StatusOK)
	client.post(reviewPath, command, body, http.StatusOK)
	var queuedAfter int
	require.NoError(t, db.QueryRow(ctx, `SELECT count(*) FROM bnpl.merchant_onboarding_continuations WHERE completed_at IS NULL AND disposition IN ('ready','waiting_prerequisites') AND next_attempt_at <= $1`, clk.Now()).Scan(&queuedAfter))
	if action == "reject" {
		require.Zero(t, queuedAfter, "reject cannot wake financial or agreement activation")
	} else {
		require.Positive(t, queuedAfter, "approve/retry must enqueue immediately in its transaction")
	}
	app.External.CheckoutPaymentClient = healthy
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
	var active, links, consentsAfter int
	require.NoError(t, db.QueryRow(ctx, `SELECT (SELECT count(*) FROM bnpl.merchant_acceptance_point_lifecycle WHERE acceptance_point_id=$1 AND to_status='active'),(SELECT count(*) FROM bnpl.merchant_payment_links WHERE merchant_acceptance_point_id=$1),(SELECT count(*) FROM bnpl.merchant_onboarding_consents WHERE merchant_profile_id=$2)`, point, state.Profile.ID).Scan(&active, &links, &consentsAfter))
	if action == "reject" {
		require.Zero(t, active)
	} else {
		require.Equal(t, 1, active, "admin retry must wake persisted merchant consent without browser Advance")
	}
	require.Zero(t, links)
	require.Equal(t, consentsBefore, consentsAfter)
	require.NoError(t, app.ProcessMerchantOnboardingContinuations(ctx))
	final := readWizard()
	require.NotNil(t, final.Review)
	if action == "reject" {
		require.False(t, final.OnboardingComplete)
		require.Equal(t, model.RejectedOnboardingReviewStatus, final.Review.Status)
	} else {
		require.True(t, final.OnboardingComplete)
		require.Equal(t, model.ResolvedOnboardingReviewStatus, final.Review.Status)
	}
}

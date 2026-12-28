//go:build development && e2e

package e2e_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/cmd/bnpl/bootstrap"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantacceptancepointrp"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

// verifyFreshPointLifecycle exercises the real internal lifecycle commands on
// the clean Merchant that has just published a link. No new HTTP route is
// assumed; the existing wizard and publication API are the external boundary.
func verifyFreshPointLifecycle(t *testing.T, ctx context.Context, app *bootstrap.App, client onboardingHTTP, headers map[string]string, actor permission.AuthContext, firstDraft, secondDraft model.MerchantOnboardingDraftID, point model.MerchantAcceptancePointID) {
	t.Helper()
	transition := func(expected int64, to model.MerchantAcceptancePointStatus) (merchantparticipationuc.PointLifecycleOutput, error) {
		return app.UseCases.DevelopmentOnboardingDrafts.TransitionPoint(ctx, app.Repos.MerchantProfile, merchantacceptancepointrp.New(), merchantparticipationuc.PointLifecycleInput{CommandID: uuid.New(), PointID: point, ExpectedRevision: expected, To: to, Reason: "Synthetic merchant lifecycle verification", Auth: actor})
	}
	suspended, err := transition(1, model.SuspendedAcceptancePointStatus)
	require.NoError(t, err)
	require.EqualValues(t, 2, suspended.Revision)
	stopped, err := app.AdvanceMerchantOnboardingApplication(ctx, firstDraft)
	require.NoError(t, err)
	require.Equal(t, "review_required", stopped.WaitingFor)
	require.Equal(t, "acceptance_point_blocked", stopped.Wizard.CurrentStage)
	require.False(t, stopped.Wizard.PurchaseAvailable)
	require.False(t, stopped.Wizard.CanIssuePaymentLink)
	require.True(t, stopped.Wizard.OnboardingComplete, "historical completion is not current sales authority")
	resumed, err := transition(2, model.PendingReadinessAcceptancePointStatus)
	require.NoError(t, err)
	require.EqualValues(t, 3, resumed.Revision)
	require.Equal(t, model.PendingReadinessAcceptancePointStatus, resumed.To, "resume cannot directly authorize a sale")
	reactivated, err := app.AdvanceMerchantOnboardingApplication(ctx, firstDraft)
	require.NoError(t, err)
	require.Equal(t, []string{"point_activation_pending"}, reactivated.PerformedStages)
	require.False(t, reactivated.Wizard.PurchaseAvailable, "link bound to the old activation revision must not silently reactivate")
	require.True(t, reactivated.Wizard.CanIssuePaymentLink)
	client.post("/merchant/payment/links", withNewCommand(headers), map[string]any{"point_id": point, "expected_activation_revision": 4}, http.StatusCreated)
	published, err := app.AdvanceMerchantOnboardingApplication(ctx, firstDraft)
	require.NoError(t, err)
	require.Equal(t, "complete", published.WaitingFor)
	require.True(t, published.Wizard.PurchaseAvailable, "new publication has a fresh activation and destination observation; buyer eligibility is still separately checked")
	sibling, err := app.AdvanceMerchantOnboardingApplication(ctx, secondDraft)
	require.NoError(t, err)
	require.Equal(t, "rejected", sibling.WaitingFor)
	terminated, err := transition(4, model.TerminatedAcceptancePointStatus)
	require.NoError(t, err)
	require.EqualValues(t, 5, terminated.Revision)
	_, err = transition(5, model.PendingReadinessAcceptancePointStatus)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	final, err := app.AdvanceMerchantOnboardingApplication(ctx, firstDraft)
	require.NoError(t, err)
	require.False(t, final.Wizard.PurchaseAvailable)
}

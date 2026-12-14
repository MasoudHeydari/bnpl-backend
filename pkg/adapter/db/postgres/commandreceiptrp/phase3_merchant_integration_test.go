//go:build development && integration

package commandreceiptrp_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/commandreceiptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/managedpolicyrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantfinancingeligibilityrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantoutletrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantparticipationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpurchasechanneleligibilityrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/outboxrp"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/merchantparticipationrs"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/trace"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/financingplanuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
	"github.com/parstis/bnpl-backend/test/support/agreementfixture"
)

type liveCommercialFixture struct {
	merchant.ReferenceClient
	ref         merchant.MerchantRef
	outlet      merchant.OutletRef
	err         error
	forbidReads bool
}

func (r *liveCommercialFixture) GetMerchant(_ context.Context, _ model.ExternalMerchantID) (merchant.MerchantRef, error) {
	if r.forbidReads {
		panic("local readiness must not call Merchant")
	}

	return r.ref, r.err
}
func (r *liveCommercialFixture) GetOutlet(_ context.Context, _ model.ExternalMerchantID, _ model.ExternalOutletID) (merchant.OutletRef, error) {
	if r.forbidReads {
		panic("local readiness must not call Merchant")
	}

	return r.outlet, r.err
}

func TestPhase3ParticipationReferenceReceiptsAndChannelReplays(t *testing.T) {
	ctx, pool := runtimePool(t)
	ctx = trace.WithTraceID(trace.WithCorrelationID(ctx, uuid.NewString()), uuid.NewString())
	clock := adapterclock.NewFixed(time.Now().UTC().Add(time.Hour), time.UTC)
	merchantID, outletID := model.ExternalMerchantID(uuid.New()), model.ExternalOutletID(uuid.New())
	reference := &liveCommercialFixture{
		ref: merchant.MerchantRef{MerchantID: merchantID, TradeName: "Merchant", CommercialStatus: merchant.OperationalStatusActive, AggregateVersion: 1},
		outlet: merchant.OutletRef{MerchantID: model.ExternalMerchantID(uuid.New()), OutletID: outletID,
			Status: merchant.OperationalStatusActive, AggregateVersion: 1, Presences: []model.OutletPresence{model.OutletPresenceVirtual},
			Versions: merchant.ReferenceVersions{MerchantAggregateVersion: 1, OutletAggregateVersion: 1}},
	}
	versions := merchantreferenceversionrp.New()
	profiles := merchantprofilerp.New()
	decisions := decisionrp.New()
	agreements := agreementrp.New()
	receipts := commandreceiptrp.New()
	managed := managedpolicyrp.New()
	participation, err := merchantparticipationuc.New(
		pool,
		merchantparticipationrp.NewRequestRepo(),
		profiles,
		decisions,
		outboxrp.New(),
		reference,
		sha256fingerprint.New(),
		uuidgen.New(),
		clock,
		"receipt-participation-"+suffix(),
		receipts,
		versions,
		managed,
		agreements,
		profiles,
		merchantparticipationuc.StatusRepositories{
			Outlets:   merchantoutletrp.New(),
			Financing: merchantfinancingeligibilityrp.New(),
			Channels:  merchantpurchasechanneleligibilityrp.New(),
			Plans:     financingplanrp.New(),
		},
	)
	require.NoError(t, err)
	ctx = permission.WithMerchantWorkspace(ctx, permission.MerchantWorkspace{
		MerchantID: merchantID,
		Scope:      model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})
	scope := permission.AuthContext{
		SubjectID: model.SubjectID(uuid.New()),
		TenantID:  model.TenantID(uuid.New()),
		ContextID: model.ContextID(uuid.New()),
		Permissions: []string{
			permission.MerchantParticipationsSubmitMerchant.Code,
			permission.MerchantParticipationsReadMerchant.Code,
			permission.MerchantPurchaseChannelEligibilitiesRequestMerchant.Code,
			permission.MerchantPurchaseChannelEligibilitiesReadMerchant.Code,
		},
	}
	status := readParticipationStatusHTTP(t, participation, scope, merchantID)
	require.False(t, status.Participation.Exists)
	require.False(t, status.MerchantProfile.Exists)
	require.False(t, status.Readiness.LocalReady)
	require.Equal(t, "unknown", status.Readiness.SettlementReadiness)
	require.Empty(t, status.NextActions, "unconfirmed settlement readiness does not authorize submission")

	submit := merchantparticipationuc.SubmitInput{
		Auth: scope, CommandID: uuid.New(),
		Payload: model.MerchantParticipationRequestPayload{RequestedFinancingPlanCodes: []string{"pay_in_3"}, RequestedPurchaseChannels: []model.PurchaseChannel{model.OnlinePurchaseChannel}, RequestedExternalOutletIDs: []model.ExternalOutletID{outletID}},
	}
	_, err = participation.Submit(ctx, submit)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable), "%v", err)
	reference.outlet.MerchantID = merchantID
	first, err := participation.Submit(ctx, submit)
	require.NoError(t, err)
	require.False(t, first.Replayed)
	require.Equal(t, model.SubmittedMerchantParticipationRequestStatus, first.Request.Status)
	require.Equal(t, scope.SubjectID, first.Request.SubmittedBy)
	status = readParticipationStatusHTTP(t, participation, scope, merchantID)
	require.True(t, status.Participation.Exists)
	require.NotNil(t, status.Participation.RequestID)
	require.Equal(t, first.Request.ID, *status.Participation.RequestID)
	require.False(t, status.MerchantProfile.Exists)
	admin := scope
	admin.SubjectID = model.SubjectID(uuid.New())
	review := merchantparticipationuc.StartReviewInput{Auth: admin, RequestID: first.Request.ID, CommandID: uuid.New()}
	_, err = participation.StartReview(ctx, review)
	require.NoError(t, err)
	approve := merchantparticipationuc.ReviewInput{Auth: admin, RequestID: first.Request.ID, CommandID: uuid.New()}
	reference.ref.CommercialStatus = merchant.OperationalStatusSuspended
	_, err = participation.Approve(ctx, approve)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	reference.ref.CommercialStatus = merchant.OperationalStatusActive
	reference.err = errors.New("temporary unavailable")
	_, err = participation.Approve(ctx, approve)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable), "%v", err)
	reference.err = nil

	// A newer authoritative Kafka floor wins over a well-formed but old network projection.
	require.NoError(t, pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			_, err := versions.Tx(tx).Observe(ctx, repo.MerchantReferenceVersion{MerchantID: merchantID, Version: 2})
			return err
		})
	}))
	_, err = participation.Approve(ctx, approve)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable), "%v", err)
	reference.ref.AggregateVersion = 2
	reference.outlet.AggregateVersion = 2
	reference.outlet.Versions = merchant.ReferenceVersions{MerchantAggregateVersion: 2, OutletAggregateVersion: 2}
	approved, err := participation.Approve(ctx, approve)
	require.NoError(t, err)
	require.Equal(t, model.PendingReviewMerchantStatus, approved.MerchantProfile.Status)
	require.Nil(t, approved.MerchantProfile.ExternalSubjectID, "provisioning must not infer the merchant's subject from its manager")
	require.NotEqual(t, merchantID.UUID(), approved.MerchantProfile.ID.UUID())
	require.NotEqual(t, scope.SubjectID.UUID(), approved.MerchantProfile.ID.UUID())
	require.NotNil(t, approved.Decision)
	var evidenceVersion, outletVersion int
	require.NoError(t, pool.QueryRow(ctx, `SELECT (evidence->>'aggregate_version')::int,(evidence->'outlets'->0->>'aggregate_version')::int FROM decision_reasons WHERE decision_id=$1 AND rule_code='merchant_commercial_reference'`, approved.Decision.ID).Scan(&evidenceVersion, &outletVersion))
	require.Equal(t, 2, evidenceVersion)
	require.Equal(t, 2, outletVersion)

	reference.err = errors.New("must not call Reference during replay")
	reviewed, err := participation.StartReview(ctx, review)
	require.NoError(t, err)
	require.True(t, reviewed.Replayed)
	require.Equal(t, model.UnderReviewMerchantParticipationRequestStatus, reviewed.Request.Status)
	replaySubmit, err := participation.Submit(ctx, submit)
	require.NoError(t, err)
	require.True(t, replaySubmit.Replayed)
	equalJSON(t, first.Request, replaySubmit.Request)
	replayApproved, err := participation.Approve(ctx, approve)
	require.NoError(t, err)
	require.True(t, replayApproved.Replayed)
	equalJSON(t, approved, replayReviewWithoutMarker(replayApproved))
	activation := merchantparticipationuc.ActivationInput{Auth: admin, RequestID: first.Request.ID, CommandID: uuid.New()}
	reference.err = nil
	_, err = participation.Activate(ctx, activation)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	agreementID := seedAcceptedCooperation(t, ctx, approved.MerchantProfile.ID)
	reference.outlet.Status = merchant.OperationalStatusInactive
	reference.outlet.AggregateVersion = 3
	reference.outlet.Versions.OutletAggregateVersion = 3
	_, err = participation.Activate(ctx, activation)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	// A later stale active response must not erase the observed inactive v3.
	reference.outlet.Status = merchant.OperationalStatusActive
	reference.outlet.AggregateVersion = 2
	reference.outlet.Versions.OutletAggregateVersion = 2
	_, err = participation.Activate(ctx, activation)
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable), "%v", err)

	reference.outlet.AggregateVersion = 4
	reference.outlet.Versions.OutletAggregateVersion = 4
	reference.ref.ContractingSubjectID = model.ExternalSubjectID(uuid.New())
	reference.ref.AggregateVersion++
	reference.outlet.Versions.MerchantAggregateVersion++
	_, err = participation.Activate(ctx, activation)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)
	var rejectedStatus model.MerchantStatus
	require.NoError(t, pool.QueryRow(ctx, "SELECT status FROM merchant_profiles WHERE id=$1", approved.MerchantProfile.ID).Scan(&rejectedStatus))
	require.Equal(t, model.PendingReviewMerchantStatus, rejectedStatus)
	var deniedReceipt int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM admin_command_receipts WHERE command_id=$1", activation.CommandID).Scan(&deniedReceipt))
	require.Zero(t, deniedReceipt)

	reference.ref.ContractingSubjectID = agreementfixture.ContractingSubjectID
	reference.ref.AggregateVersion++
	reference.outlet.Versions.MerchantAggregateVersion++
	activated, err := participation.Activate(ctx, activation)
	require.NoError(t, err)
	require.Equal(t, model.ActiveMerchantStatus, activated.MerchantProfile.Status)
	require.Empty(t, activated.MerchantProfile.FundingModels, "operator does not provision commercial terms")
	var decisionAgreement string
	require.NoError(t, pool.QueryRow(ctx, `SELECT evidence->>'agreement_id' FROM decision_reasons WHERE decision_id=$1`, activated.Decision.ID).Scan(&decisionAgreement))
	require.Equal(t, agreementID.String(), decisionAgreement)
	suspension := activation
	suspension.CommandID = uuid.New()
	reference.err = errors.New("suspension and correct replay require no Merchant Reference")
	suspended, err := participation.Suspend(ctx, suspension)
	require.NoError(t, err)
	require.Equal(t, model.SuspendedMerchantStatus, suspended.MerchantProfile.Status)
	delayedActivation, err := participation.Activate(ctx, activation)
	require.NoError(t, err)
	require.True(t, delayedActivation.Replayed)
	equalJSON(t, activated, replayReviewWithoutMarker(delayedActivation))
	var storedStatus model.MerchantStatus
	require.NoError(t, pool.QueryRow(ctx, `SELECT status FROM merchant_profiles WHERE id=$1`, approved.MerchantProfile.ID).Scan(&storedStatus))
	require.Equal(t, model.SuspendedMerchantStatus, storedStatus)
	_, err = participation.Suspend(ctx, activation)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)

	foreign := approve
	foreign.Auth.SubjectID = model.SubjectID(uuid.New())
	_, err = participation.Approve(ctx, foreign)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)

	channel, err := merchanteligibilityuc.New(
		pool,
		profiles,
		financingplanrp.New(),
		merchantfinancingeligibilityrp.New(),
		merchantpurchasechanneleligibilityrp.New(),
		decisions,
		sha256fingerprint.New(),
		clock,
		agreements,
		receipts,
		managed,
		merchantreferenceversionrp.New(),
	)
	require.NoError(t, err)
	requestChannel := merchanteligibilityuc.RequestChannelInput{Auth: scope, CommandID: uuid.New(), Channel: model.OnlinePurchaseChannel}
	requested, err := channel.RequestChannel(ctx, requestChannel)
	require.NoError(t, err)
	decideChannel := merchanteligibilityuc.DecideChannelInput{Auth: admin, MerchantProfileID: approved.MerchantProfile.ID, Channel: model.OnlinePurchaseChannel, CommandID: uuid.New(), Action: merchanteligibilityuc.ApproveAction}
	channelApproved, err := channel.DecideChannel(ctx, decideChannel)
	require.NoError(t, err)
	suspend := decideChannel
	suspend.CommandID, suspend.Action = uuid.New(), merchanteligibilityuc.SuspendAction
	_, err = channel.DecideChannel(ctx, suspend)
	require.NoError(t, err)
	replayChannel, err := channel.DecideChannel(ctx, decideChannel)
	require.NoError(t, err)
	require.True(t, replayChannel.Replayed)
	equalJSON(t, channelApproved.Eligibility, replayChannel.Eligibility)
	replayRequest, err := channel.RequestChannel(ctx, requestChannel)
	require.NoError(t, err)
	equalJSON(t, requested.Eligibility, replayRequest.Eligibility)
	listed, err := channel.ListChannels(ctx, merchanteligibilityuc.ListChannelsInput{Auth: scope})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, model.SuspendedEligibilityStatus, listed[0].Status)
	_, err = channel.DecideChannel(ctx, merchanteligibilityuc.DecideChannelInput{Auth: admin, MerchantProfileID: approved.MerchantProfile.ID, Channel: model.OnlinePurchaseChannel, CommandID: approve.CommandID, Action: merchanteligibilityuc.ApproveAction})
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict), "%v", err)
	// A new merchant may apply and receive approval before adding any outlet.
	// Keep the authoritative outlet check at activation, not at discovery.
	secondMerchant := model.ExternalMerchantID(uuid.New())
	secondCtx := permission.WithMerchantWorkspace(ctx, permission.MerchantWorkspace{
		MerchantID: secondMerchant,
		Scope:      model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})
	reference.ref.MerchantID = secondMerchant
	reference.err = nil
	noOutlet := submit
	noOutlet.CommandID = uuid.New()
	noOutlet.Payload.RequestedExternalOutletIDs = nil

	secondReceipt, err := participation.Submit(secondCtx, noOutlet)
	require.NoError(t, err)
	require.Empty(t, secondReceipt.Request.Payload.RequestedExternalOutletIDs)
	secondReview := merchantparticipationuc.StartReviewInput{
		Auth:      admin,
		RequestID: secondReceipt.Request.ID,
		CommandID: uuid.New(),
	}
	_, err = participation.StartReview(secondCtx, secondReview)
	require.NoError(t, err)
	secondApprove := merchantparticipationuc.ReviewInput{
		Auth:      admin,
		RequestID: secondReceipt.Request.ID,
		CommandID: uuid.New(),
	}
	secondApproved, err := participation.Approve(secondCtx, secondApprove)
	require.NoError(t, err)
	require.NotNil(t, secondApproved.MerchantProfile)
	require.Equal(t, model.PendingReviewMerchantStatus, secondApproved.MerchantProfile.Status)
	var outletCount int
	err = pool.QueryRow(secondCtx, "SELECT count(*) FROM merchant_outlets WHERE merchant_profile_id=$1", secondApproved.MerchantProfile.ID).Scan(&outletCount)
	require.NoError(t, err)
	require.Zero(t, outletCount)
	secondActivation := merchantparticipationuc.ActivationInput{
		Auth:      admin,
		RequestID: secondReceipt.Request.ID,
		CommandID: uuid.New(),
	}
	_, err = participation.Activate(secondCtx, secondActivation)
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "%v", err)

	// A valid outlet and governing agreement satisfy existing local activation
	// requirements. They still do not supply external settlement readiness.
	seedAcceptedCooperation(t, secondCtx, secondApproved.MerchantProfile.ID)
	secondActivation.OutletID = model.ExternalOutletID(uuid.New())
	reference.outlet.MerchantID = secondMerchant
	reference.outlet.OutletID = secondActivation.OutletID
	reference.outlet.Versions.MerchantAggregateVersion = reference.ref.AggregateVersion
	secondActivated, err := participation.Activate(secondCtx, secondActivation)
	require.NoError(t, err)
	require.Equal(t, model.ActiveMerchantStatus, secondActivated.MerchantProfile.Status)
	status = readParticipationStatusHTTP(t, participation, scope, secondMerchant)
	require.Equal(t, model.ApprovedMerchantParticipationRequestStatus, status.Participation.Status)
	require.Equal(t, model.ActiveMerchantStatus, status.MerchantProfile.Status)
	require.False(t, status.Readiness.LocalReady, "participation activation alone never grants plan/channel eligibility")
	require.Equal(t, "unknown", status.Readiness.SettlementReadiness)
	t.Run("official floor governs both local projections", func(t *testing.T) {
		profile := *secondActivated.MerchantProfile
		catalogAuth := scope
		catalogAuth.Permissions = append(
			catalogAuth.Permissions,
			permission.MerchantFinancingEligibilitiesReadMerchant.Code,
			permission.MerchantFinancingEligibilitiesRequestMerchant.Code,
		)
		plans, err := financingplanuc.New(pool, financingplanrp.New(), clock, receipts)
		require.NoError(t, err)
		plan, err := plans.CreatePlan(secondCtx, financingplanuc.CreatePlanInput{
			CommandID: uuid.New(), Actor: admin.SubjectID, Code: "mo_r06a_" + suffix(), Name: "MO-R06-A",
			CreditKind: model.PayInInstallmentsCreditKind, Catalog: model.FinancingPlanCatalogRule{Visible: true, Requestable: true},
		})
		require.NoError(t, err)
		draft, err := plans.CreateVersion(secondCtx, financingplanuc.CreateVersionInput{
			CommandID: uuid.New(), Actor: admin.SubjectID, PlanID: plan.ID, InstallmentCount: 4, InitialPaymentRequired: true,
		})
		require.NoError(t, err)
		published, err := plans.PublishVersion(secondCtx, financingplanuc.PublishVersionInput{
			CommandID: uuid.New(), Actor: admin.SubjectID, PlanID: plan.ID, VersionID: draft.ID,
		})
		require.NoError(t, err)
		_, err = plans.ActivatePlan(secondCtx, financingplanuc.ActivatePlanInput{
			CommandID: uuid.New(), Actor: admin.SubjectID, PlanID: plan.ID, VersionID: published.ID,
		})
		require.NoError(t, err)
		_, err = channel.RequestFinancing(secondCtx, merchanteligibilityuc.RequestFinancingInput{
			Auth: catalogAuth, PlanCode: plan.Code, VersionID: published.ID, CommandID: uuid.New(),
		})
		require.NoError(t, err)
		_, err = channel.DecideFinancing(secondCtx, merchanteligibilityuc.DecideFinancingInput{
			Auth: admin, MerchantProfileID: profile.ID, FinancingPlanID: plan.ID, VersionID: published.ID,
			Action: merchanteligibilityuc.ApproveAction, CommandID: uuid.New(),
		})
		require.NoError(t, err)
		_, err = channel.RequestChannel(secondCtx, merchanteligibilityuc.RequestChannelInput{
			Auth: scope, Channel: model.OnlinePurchaseChannel, CommandID: uuid.New(),
		})
		require.NoError(t, err)
		_, err = channel.DecideChannel(secondCtx, merchanteligibilityuc.DecideChannelInput{
			Auth: admin, MerchantProfileID: profile.ID, Channel: model.OnlinePurchaseChannel,
			Action: merchanteligibilityuc.ApproveAction, CommandID: uuid.New(),
		})
		require.NoError(t, err)

		// Activation checks the remote outlet but intentionally does not populate
		// the local outlet projection. Seed the separately reconciled outlet.
		err = pool.Conn(secondCtx, func(ctx context.Context, conn repo.Conn) error {
			return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
				q := merchantoutletrp.New().Tx(tx)
				applied, err := q.UpsertReferenceProjection(
					ctx,
					profile.ID,
					secondMerchant,
					secondActivation.OutletID,
					"Fixture virtual outlet",
					model.ActiveOutletStatus,
					[]model.OutletPresence{model.OutletPresenceVirtual},
					false,
					model.IRJurisdiction,
					reference.outlet.AggregateVersion,
					clock.Now(),
				)
				require.NoError(t, err)
				require.True(t, applied)

				return nil
			})
		})
		require.NoError(t, err)

		reference.forbidReads = true
		checkReadModels := func(ready bool, blocker string) {
			t.Helper()

			status := readParticipationStatusHTTP(t, participation, scope, secondMerchant)
			require.Equal(t, ready, status.Agreement.Effective)
			// Participation activation alone does not provision commercial terms.
			require.False(t, status.Readiness.CommercialTermsReady)
			require.False(t, status.Readiness.LocalReady, "blockers: %v", status.Blockers)
			require.Contains(t, status.Blockers, merchantparticipationuc.StatusBlocker{Code: "MERCHANT_COMMERCIAL_TERMS_REQUIRED"})
			require.Equal(t, "unknown", status.Readiness.SettlementReadiness)
			require.Equal(t, model.ActiveMerchantStatus, status.MerchantProfile.Status)
			require.Equal(t, model.ApprovedMerchantParticipationRequestStatus, status.Participation.Status)
			if blocker != "" {
				require.Contains(t, status.Blockers, merchantparticipationuc.StatusBlocker{Code: blocker})
			} else {
				require.NotContains(t, status.Blockers, merchantparticipationuc.StatusBlocker{Code: "MERCHANT_LEGAL_ATTRIBUTION_REFERENCE_STALE"})
			}

			entries, err := channel.ListCatalog(secondCtx, merchanteligibilityuc.ListCatalogInput{Auth: catalogAuth})
			require.NoError(t, err)
			for _, entry := range entries {
				if entry.Plan.ID == plan.ID {
					require.True(t, entry.Rule.Visible)
					require.True(t, entry.Rule.Requestable)
					require.True(t, entry.SelectableForInitialParticipation)
					require.True(t, entry.Approved)
					require.Equal(t, ready, entry.Enabled)

					return
				}
			}

			t.Fatal("published plan disappeared from catalog")
		}
		readPersistedState := func() string {
			t.Helper()

			const query = `SELECT jsonb_build_object(
				'profile', (SELECT to_jsonb(p) FROM merchant_profiles p WHERE p.id=$1),
				'requests', (SELECT jsonb_agg(r ORDER BY r.id) FROM merchant_participation_requests r WHERE r.merchant_profile_id=$1),
				'financing', (SELECT jsonb_agg(e ORDER BY e.id) FROM merchant_financing_eligibilities e WHERE e.merchant_profile_id=$1),
				'channels', (SELECT jsonb_agg(c ORDER BY c.id) FROM merchant_purchase_channel_eligibilities c WHERE c.merchant_profile_id=$1),
				'decisions', (SELECT count(*) FROM decisions)
			)::text`

			var state string
			require.NoError(t, pool.QueryRow(secondCtx, query, profile.ID).Scan(&state))
			return state
		}
		statusBefore := readPersistedState()
		readBefore := readParticipationStatusHTTP(t, participation, scope, secondMerchant)
		readAfter := readParticipationStatusHTTP(t, participation, scope, secondMerchant)
		require.Equal(t, readBefore, readAfter)
		require.Equal(t, statusBefore, readPersistedState(), "status GET must not change state or create decisions")

		checkReadModels(true, "")
		official := reference.ref
		official.AggregateVersion = profile.AggregateVersion
		official.ObservedAt = clock.Now()
		observe := func(row repo.MerchantReferenceVersion) {
			t.Helper()

			err := pool.Conn(secondCtx, func(ctx context.Context, conn repo.Conn) error {
				return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					q := versions.Tx(tx)
					_, err := q.Observe(ctx, row)
					return err
				})
			})
			require.NoError(t, err)
		}
		observe(official.VersionObservation())
		checkReadModels(true, "")
		newer := official
		newer.AggregateVersion++
		newer.TradeName = "Updated trade name"
		observe(repo.MerchantReferenceVersion{MerchantID: secondMerchant, Version: 99, EventFingerprint: "legacy"})
		observe(repo.MerchantReferenceVersion{MerchantID: secondMerchant, OutletID: secondActivation.OutletID,
			Version: 99, ReferenceFingerprint: "newer outlet only"})
		observe(repo.MerchantReferenceVersion{MerchantID: secondMerchant, Participation: true,
			Version: 99, ReferenceFingerprint: "newer participation only"})
		checkReadModels(true, "")
		observe(newer.VersionObservation())

		var before string
		require.NoError(t, pool.QueryRow(secondCtx,
			"SELECT xmin::text FROM merchant_profiles WHERE id = $1", profile.ID,
		).Scan(&before))
		checkReadModels(false, "MERCHANT_LEGAL_ATTRIBUTION_REFERENCE_STALE")
		var actualVersion int64
		var after string
		require.NoError(t, pool.QueryRow(secondCtx,
			"SELECT aggregate_version, xmin::text FROM merchant_profiles WHERE id = $1", profile.ID,
		).Scan(&actualVersion, &after))
		require.Equal(t, profile.AggregateVersion, actualVersion, "the newer official floor must exist independently")
		require.Equal(t, before, after, "read endpoints must not rewrite the profile")

		project := func(ref merchant.MerchantRef) {
			t.Helper()

			err := pool.Conn(secondCtx, func(ctx context.Context, conn repo.Conn) error {
				return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
					q := profiles.Tx(tx)
					applied, err := q.ApplyReferenceProjection(
						ctx,
						ref.MerchantID,
						&ref.ContractingSubjectID,
						ref.TradeName,
						model.ActiveMerchantCommercialStatus,
						ref.AggregateVersion,
						clock.Now(),
					)
					require.NoError(t, err)
					require.True(t, applied)

					return nil
				})
			})
			require.NoError(t, err)
		}
		project(newer)
		checkReadModels(true, "")
		newer.AggregateVersion++
		newer.ContractingSubjectID = model.ExternalSubjectID(uuid.New())
		observe(newer.VersionObservation())
		checkReadModels(false, "MERCHANT_LEGAL_ATTRIBUTION_REFERENCE_STALE")
		project(newer)
		checkReadModels(false, "AGREEMENT_CONTRACTING_SUBJECT_MISMATCH")
	})
}

func readParticipationStatusHTTP(
	t *testing.T,
	uc *merchantparticipationuc.UseCase,
	auth permission.AuthContext,
	merchantID model.ExternalMerchantID,
) merchantparticipationuc.StatusOutput {
	t.Helper()

	router := gin.New()
	merchantparticipationrs.Register(router.Group("/api/v1", middleware.AuthContext().Attach()), uc)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/merchant/participation/status", http.NoBody)
	req.Header.Set(header.AuthSubjectID, auth.SubjectID.String())
	req.Header.Set(header.AuthTenantID, auth.TenantID.String())
	req.Header.Set(header.AuthContextID, auth.ContextID.String())
	req.Header.Set(header.AuthPermissions, permission.MerchantParticipationsReadMerchant.Code)
	req.Header.Set(header.AuthMerchantID, merchantID.String())
	req.Header.Set(header.AuthOutletScope, string(model.AllMerchantOutlets))
	req.Header.Set(header.AuthOutletIDs, "[]")

	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var body struct {
		Data merchantparticipationuc.StatusOutput `json:"data"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &body))
	return body.Data
}

func replayReviewWithoutMarker(out merchantparticipationuc.ReviewOutput) merchantparticipationuc.ReviewOutput {
	out.Replayed = false
	return out
}

func seedAcceptedCooperation(t *testing.T, ctx context.Context, id model.MerchantProfileID) uuid.UUID {
	t.Helper()
	dsn := os.Getenv("DATABASE_SECURITY_TEST_URL")
	require.NotEmpty(t, dsn, "run against a disposable PostgreSQL fixture")
	cfg, err := pgx.ParseConfig(dsn)
	require.NoError(t, err)
	ip := net.ParseIP(cfg.Host)
	require.True(t, cfg.Host == "localhost" || ip != nil && ip.IsLoopback())
	conn, err := pgx.ConnectConfig(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close(context.WithoutCancel(ctx))) })
	_, err = conn.Exec(ctx, agreementfixture.SeedTemplateSQL, pgx.QueryExecModeSimpleProtocol)
	require.NoError(t, err)
	agreementID := uuid.New()
	_, err = conn.Exec(ctx, agreementfixture.InsertMerchantAgreementSQL, id, agreementID)
	require.NoError(t, err)
	return agreementID
}

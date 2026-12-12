package merchanteligibilityuc_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
)

func TestNewRequiresDependencies(t *testing.T) {
	t.Parallel()

	_, err := merchanteligibilityuc.New(
		nil,
		mock.NewMerchantProfile(t),
		newFakePlans(),
		newFakeFinancing(),
		newFakeChannels(),
		mock.NewDecision(t),
		sha256fingerprint.New(),
		adapterclock.NewFixed(time.Now(), time.UTC),
		nil,
		nil,
		nil,
	)
	require.ErrorContains(t, err, "pool is required")
}

func TestNewRequiresCommercialEvidenceRepositories(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		agreements repo.Agreement
		receipts   repo.CommandReceipts
		evidence   repo.ManagedPolicy
		want       string
	}{
		{
			name:       "all present",
			agreements: noFinancingAgreement{},
			receipts:   newTestCommandReceipts(),
			evidence:   noFinancingPolicy{},
		},
		{
			name:     "missing agreement repository",
			receipts: newTestCommandReceipts(),
			evidence: noFinancingPolicy{},
			want:     "agreement repository is required",
		},
		{
			name:       "missing receipts repository",
			agreements: noFinancingAgreement{},
			evidence:   noFinancingPolicy{},
			want:       "command receipts repository is required",
		},
		{
			name:       "missing policy repository",
			agreements: noFinancingAgreement{},
			receipts:   newTestCommandReceipts(),
			want:       "managed policy repository is required",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uc, err := merchanteligibilityuc.New(
				mock.NewPool(t),
				mock.NewMerchantProfile(t),
				newFakePlans(),
				newFakeFinancing(),
				newFakeChannels(),
				mock.NewDecision(t),
				sha256fingerprint.New(),
				adapterclock.NewFixed(time.Unix(0, 0), time.UTC),
				tc.agreements,
				tc.receipts,
				tc.evidence,
			)
			if tc.want != "" {
				require.ErrorContains(t, err, tc.want)
				require.Nil(t, uc)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, uc)
		})
	}
}

func TestListCatalog_Pay4RequestableMonthlyVisibleOnly(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	entries, err := h.uc.ListCatalog(context.Background(), merchanteligibilityuc.ListCatalogInput{
		Auth: merchantAuth(h.merchantA),
	})
	require.NoError(t, err)

	byCode := map[string]merchanteligibilityuc.CatalogEntry{}
	for _, entry := range entries {
		byCode[entry.Plan.Code] = entry
	}

	require.Len(t, byCode, 2, "retired plans are not listed")
	require.True(t, byCode["pay_in_4"].Rule.Visible)
	require.True(t, byCode["pay_in_4"].Rule.Requestable)
	require.True(t, byCode["monthly"].Rule.Visible)
	require.False(t, byCode["monthly"].Rule.Requestable)
	require.Nil(t, byCode["pay_in_4"].Eligibility)
}

func TestListCatalog_WithoutProfileStillVisible(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	unknown := model.ExternalMerchantID(uuid.New())
	h.noProfile(unknown)

	entries, err := h.uc.ListCatalog(context.Background(), merchanteligibilityuc.ListCatalogInput{
		Auth: merchantAuth(unknown),
	})
	require.NoError(t, err)
	require.Len(t, entries, 2)
}

func TestRequestFinancing_Pay4IsRequestedNotAutoActive(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	out, err := h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:      merchantAuth(h.merchantA),
		PlanCode:  "pay_in_4",
		VersionID: h.plans.versions[h.payIn4.ID].ID,
		CommandID: uuid.New(),
	})
	require.NoError(t, err)
	require.False(t, out.Replayed)
	require.Equal(t, model.RequestedEligibilityStatus, out.Eligibility.Status)
	require.False(t, out.Eligibility.IsApproved(), "a request is never auto-approved")
	require.Equal(t, h.profileA.ID, out.Eligibility.MerchantProfileID)
	require.Equal(t, h.payIn4.ID, out.Eligibility.FinancingPlanID)

	again, err := h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:      merchantAuth(h.merchantA),
		PlanCode:  "pay_in_4",
		VersionID: h.plans.versions[h.payIn4.ID].ID,
		CommandID: uuid.New(),
	})
	require.NoError(t, err)
	require.True(t, again.Replayed)
	require.Equal(t, 1, h.financing.count())

	catalog, err := h.uc.ListCatalog(context.Background(), merchanteligibilityuc.ListCatalogInput{
		Auth: merchantAuth(h.merchantA),
	})
	require.NoError(t, err)

	for _, entry := range catalog {
		if entry.Plan.Code == "pay_in_4" {
			require.NotNil(t, entry.Eligibility)
			require.Equal(t, model.RequestedEligibilityStatus, entry.Eligibility.Status)
		}
	}
}

func TestRequestFinancing_MonthlyIsNotRequestable(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	_, err := h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:      merchantAuth(h.merchantA),
		PlanCode:  "monthly",
		VersionID: h.plans.versions[h.monthly.ID].ID,
		CommandID: uuid.New(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

	_, err = h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:      merchantAuth(h.merchantA),
		PlanCode:  "pay_in_3",
		VersionID: h.plans.versions[h.retired.ID].ID,
		CommandID: uuid.New(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "retired plans are not requestable")
	require.Zero(t, h.financing.count())
}

func TestRequestFinancing_RequiresProfile(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	unknown := model.ExternalMerchantID(uuid.New())
	h.noProfile(unknown)

	_, err := h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:      merchantAuth(unknown),
		PlanCode:  "pay_in_4",
		VersionID: h.plans.versions[h.payIn4.ID].ID,
		CommandID: uuid.New(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

	_, err = h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		PlanCode:  "pay_in_4",
		VersionID: h.plans.versions[h.payIn4.ID].ID,
		CommandID: uuid.New(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeUnauthorized))
}

func TestRequestFinancing_MerchantsAreIsolated(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	a, err := h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:      merchantAuth(h.merchantA),
		PlanCode:  "pay_in_4",
		VersionID: h.plans.versions[h.payIn4.ID].ID,
		CommandID: uuid.New(),
	})
	require.NoError(t, err)

	b, err := h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:      merchantAuth(h.merchantB),
		PlanCode:  "pay_in_4",
		VersionID: h.plans.versions[h.payIn4.ID].ID,
		CommandID: uuid.New(),
	})
	require.NoError(t, err)

	require.NotEqual(t, a.Eligibility.ID, b.Eligibility.ID)
	require.Equal(t, h.profileA.ID, a.Eligibility.MerchantProfileID)
	require.Equal(t, h.profileB.ID, b.Eligibility.MerchantProfileID)
}

func TestDecideFinancing_LifecycleWithDecisions(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	_, err := h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:      merchantAuth(h.merchantA),
		PlanCode:  "pay_in_4",
		VersionID: h.plans.versions[h.payIn4.ID].ID,
		CommandID: uuid.New(),
	})
	require.NoError(t, err)

	decide := func(action merchanteligibilityuc.Action, reasons ...string) (merchanteligibilityuc.DecideFinancingOutput, error) {
		return h.uc.DecideFinancing(context.Background(), merchanteligibilityuc.DecideFinancingInput{
			Auth:              h.adminAuth(),
			MerchantProfileID: h.profileA.ID,
			FinancingPlanID:   h.payIn4.ID,
			VersionID:         h.plans.versions[h.payIn4.ID].ID,
			Action:            action,
			CommandID:         uuid.New(),
			ReasonCodes:       reasons,
		})
	}

	approved, err := decide(merchanteligibilityuc.ApproveAction, "RISK_REVIEW_PASSED")
	require.NoError(t, err)
	require.Equal(t, model.ApprovedEligibilityStatus, approved.Eligibility.Status)
	require.Equal(t, model.ApprovedDecisionOutcome, approved.Decision.Outcome)
	require.Equal(t, model.MerchantFinancingEligibilityDecisionTargetType, approved.Decision.TargetType)
	require.Equal(t, approved.Eligibility.ID.UUID(), approved.Decision.TargetID)
	require.Equal(t, h.adminID.UUID(), *approved.Decision.ActorID)
	require.Equal(t,
		[]string{model.MerchantFinancingEligibilityApprovedDecisionReason, "RISK_REVIEW_PASSED"},
		approved.Decision.ReasonCodes,
	)
	require.Equal(t, approved.Decision.ID, *approved.Eligibility.LastDecisionID)

	_, err = decide(merchanteligibilityuc.RejectAction)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "an approved eligibility cannot be rejected")

	suspended, err := decide(merchanteligibilityuc.SuspendAction)
	require.NoError(t, err)
	require.Equal(t, model.SuspendedEligibilityStatus, suspended.Eligibility.Status)
	require.Equal(t, model.DeniedDecisionOutcome, suspended.Decision.Outcome)

	reinstated, err := decide(merchanteligibilityuc.ApproveAction)
	require.NoError(t, err)
	require.Equal(t, model.ApprovedEligibilityStatus, reinstated.Eligibility.Status)

	revoked, err := decide(merchanteligibilityuc.RevokeAction)
	require.NoError(t, err)
	require.Equal(t, model.RevokedEligibilityStatus, revoked.Eligibility.Status)

	reopened, err := h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:      merchantAuth(h.merchantA),
		PlanCode:  "pay_in_4",
		VersionID: h.plans.versions[h.payIn4.ID].ID,
		CommandID: uuid.New(),
	})
	require.NoError(t, err)
	require.Equal(t, model.RequestedEligibilityStatus, reopened.Eligibility.Status)
}

func TestDecideFinancing_RejectAndReplay(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	_, err := h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:      merchantAuth(h.merchantA),
		PlanCode:  "pay_in_4",
		VersionID: h.plans.versions[h.payIn4.ID].ID,
		CommandID: uuid.New(),
	})
	require.NoError(t, err)

	input := merchanteligibilityuc.DecideFinancingInput{
		Auth:              h.adminAuth(),
		MerchantProfileID: h.profileA.ID,
		FinancingPlanID:   h.payIn4.ID,
		VersionID:         h.plans.versions[h.payIn4.ID].ID,
		Action:            merchanteligibilityuc.RejectAction,
		CommandID:         uuid.New(),
	}

	first, err := h.uc.DecideFinancing(context.Background(), input)
	require.NoError(t, err)
	require.Equal(t, model.RejectedEligibilityStatus, first.Eligibility.Status)

	second, err := h.uc.DecideFinancing(context.Background(), input)
	require.NoError(t, err)
	require.True(t, second.Replayed)
	require.Equal(t, first.Decision.ID, second.Decision.ID)
	require.Equal(t, 1, h.decisions.count())

	changed := input
	changed.ReasonCodes = []string{"OTHER_REASON"}

	_, err = h.uc.DecideFinancing(context.Background(), changed)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
}

func TestDecideFinancing_ValidatesInput(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	base := merchanteligibilityuc.DecideFinancingInput{
		Auth:              h.adminAuth(),
		MerchantProfileID: h.profileA.ID,
		FinancingPlanID:   h.payIn4.ID,
		VersionID:         h.plans.versions[h.payIn4.ID].ID,
		Action:            merchanteligibilityuc.ApproveAction,
		CommandID:         uuid.New(),
	}

	noCommand := base
	noCommand.CommandID = uuid.Nil

	badAction := base
	badAction.Action = "explode"

	badReason := base
	badReason.ReasonCodes = []string{"lowercase"}

	noPlan := base
	noPlan.FinancingPlanID = model.FinancingPlanID{}

	for name, input := range map[string]merchanteligibilityuc.DecideFinancingInput{
		"command": noCommand,
		"action":  badAction,
		"reason":  badReason,
		"plan":    noPlan,
	} {
		_, err := h.uc.DecideFinancing(context.Background(), input)
		require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), name)
	}

	_, err := h.uc.DecideFinancing(context.Background(), base)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound), "nothing requested yet")
}

func TestChannel_RequestAndDecide(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	requestID := uuid.New()

	requested, err := h.uc.RequestChannel(context.Background(), merchanteligibilityuc.RequestChannelInput{
		CommandID: requestID,
		Auth:      merchantAuth(h.merchantA),
		Channel:   model.POSPurchaseChannel,
	})
	require.NoError(t, err)
	require.Equal(t, model.RequestedEligibilityStatus, requested.Eligibility.Status)

	again, err := h.uc.RequestChannel(context.Background(), merchanteligibilityuc.RequestChannelInput{
		CommandID: requestID,
		Auth:      merchantAuth(h.merchantA),
		Channel:   model.POSPurchaseChannel,
	})
	require.NoError(t, err)
	require.True(t, again.Replayed)

	_, err = h.uc.RequestChannel(context.Background(), merchanteligibilityuc.RequestChannelInput{
		CommandID: requestID,
		Auth:      merchantAuth(h.merchantA),
		Channel:   model.PurchaseChannel("fax"),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))

	commandID := uuid.New()
	decide := func(action merchanteligibilityuc.Action, id uuid.UUID) (merchanteligibilityuc.DecideChannelOutput, error) {
		return h.uc.DecideChannel(context.Background(), merchanteligibilityuc.DecideChannelInput{
			Auth:              h.adminAuth(),
			MerchantProfileID: h.profileA.ID,
			Channel:           model.POSPurchaseChannel,
			Action:            action,
			CommandID:         id,
		})
	}

	approved, err := decide(merchanteligibilityuc.ApproveAction, commandID)
	require.NoError(t, err)
	require.Equal(t, model.ApprovedEligibilityStatus, approved.Eligibility.Status)
	require.Equal(t, model.MerchantPurchaseChannelEligibilityDecisionTargetType, approved.Decision.TargetType)
	require.Equal(t, model.MerchantChannelEligibilityApprovedDecisionReason, approved.Decision.ReasonCodes[0])

	replayed, err := decide(merchanteligibilityuc.ApproveAction, commandID)
	require.NoError(t, err)
	require.True(t, replayed.Replayed)

	suspended, err := decide(merchanteligibilityuc.SuspendAction, uuid.New())
	require.NoError(t, err)
	require.Equal(t, model.SuspendedEligibilityStatus, suspended.Eligibility.Status)

	revoked, err := decide(merchanteligibilityuc.RevokeAction, uuid.New())
	require.NoError(t, err)
	require.Equal(t, model.RevokedEligibilityStatus, revoked.Eligibility.Status)

	listed, err := h.uc.ListChannels(context.Background(), merchanteligibilityuc.ListChannelsInput{
		Auth: merchantAuth(h.merchantA),
	})
	require.NoError(t, err)
	require.Len(t, listed, 1)

	other, err := h.uc.ListChannels(context.Background(), merchanteligibilityuc.ListChannelsInput{
		Auth: merchantAuth(h.merchantB),
	})
	require.NoError(t, err)
	require.Empty(t, other)
	require.NotNil(t, other)
}

func TestFinancingApprovalPinsExactVersionAndReplaysOriginalOutcome(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := context.Background()
	v1 := h.plans.versions[h.payIn4.ID]
	req := merchanteligibilityuc.RequestFinancingInput{
		Auth: merchantAuth(h.merchantA), PlanCode: h.payIn4.Code, VersionID: v1.ID, CommandID: uuid.New(),
	}
	created, err := h.uc.RequestFinancing(ctx, req)
	require.NoError(t, err)
	approve := merchanteligibilityuc.DecideFinancingInput{
		Auth: h.adminAuth(), MerchantProfileID: h.profileA.ID, FinancingPlanID: h.payIn4.ID,
		VersionID: v1.ID, Action: merchanteligibilityuc.ApproveAction, CommandID: uuid.New(),
	}
	ok, err := h.uc.DecideFinancing(ctx, approve)
	require.NoError(t, err)
	require.True(t, ok.Eligibility.AllowsVersion(h.profileA.ID, h.payIn4.ID, v1.ID))
	require.False(t, ok.Eligibility.AllowsVersion(h.profileB.ID, h.payIn4.ID, v1.ID))

	// A display rename leaves approval intact; a new commercial version whose
	// installment count differs does not inherit it.
	renamed := h.payIn4
	renamed.Name = "New display name, same terms"
	h.plans.byCode[renamed.Code] = renamed
	catalog, err := h.uc.ListCatalog(ctx, merchanteligibilityuc.ListCatalogInput{Auth: merchantAuth(h.merchantA)})
	require.NoError(t, err)
	for _, entry := range catalog {
		if entry.Plan.ID == h.payIn4.ID {
			require.Equal(t, renamed.Name, entry.Plan.Name)
			require.True(t, entry.Approved)
			require.False(t, entry.Enabled, "the profile is not active and lacks a valid cooperation/channel")
		}
	}

	v2 := h.plans.addVersion(renamed, 2, 5, true)
	catalog, err = h.uc.ListCatalog(ctx, merchanteligibilityuc.ListCatalogInput{Auth: merchantAuth(h.merchantA)})
	require.NoError(t, err)
	for _, entry := range catalog {
		if entry.Plan.ID == h.payIn4.ID {
			require.Equal(t, v2.ID, entry.VersionID)
			require.True(t, entry.Rule.Requestable, "five installments obey configured flags, not a hardcoded count")
			require.False(t, entry.Approved)
			require.Nil(t, entry.Eligibility, "old eligibility is never projected onto the new version")
		}
	}

	again, err := h.uc.RequestFinancing(ctx, req)
	require.NoError(t, err)
	require.True(t, again.Replayed)
	require.Equal(t, created.Eligibility, again.Eligibility)
	approvedAgain, err := h.uc.DecideFinancing(ctx, approve)
	require.NoError(t, err)
	require.True(t, approvedAgain.Replayed)
	require.Equal(t, ok.Eligibility, approvedAgain.Eligibility)

	changed := approve
	changed.VersionID = v2.ID
	_, err = h.uc.DecideFinancing(ctx, changed)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
	req.VersionID, req.CommandID = v2.ID, uuid.New()
	next, err := h.uc.RequestFinancing(ctx, req)
	require.NoError(t, err)
	require.NotEqual(t, created.Eligibility.ID, next.Eligibility.ID)
}

func TestApproveMonthlyWithoutMerchantSelfService(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := context.Background()
	version := h.plans.versions[h.monthly.ID]

	req := merchanteligibilityuc.RequestFinancingInput{
		Auth: merchantAuth(h.merchantA), PlanCode: h.monthly.Code, VersionID: version.ID, CommandID: uuid.New(),
	}
	_, err := h.uc.RequestFinancing(ctx, req)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict), "%v", err)

	cmd := merchanteligibilityuc.DecideFinancingInput{
		Auth: h.adminAuth(), MerchantProfileID: h.profileA.ID, FinancingPlanID: h.monthly.ID,
		VersionID: version.ID, Action: merchanteligibilityuc.ApproveAction, CommandID: uuid.New(),
	}
	out, err := h.uc.DecideFinancing(ctx, cmd)
	require.NoError(t, err)
	require.True(t, out.Eligibility.AllowsVersion(h.profileA.ID, h.monthly.ID, version.ID))
	replay, err := h.uc.DecideFinancing(ctx, cmd)
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	require.Equal(t, out.Eligibility, replay.Eligibility)
}

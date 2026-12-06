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
	)
	require.ErrorContains(t, err, "pool is required")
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
		Auth:     merchantAuth(h.merchantA),
		PlanCode: "pay_in_4",
	})
	require.NoError(t, err)
	require.False(t, out.Replayed)
	require.Equal(t, model.RequestedEligibilityStatus, out.Eligibility.Status)
	require.False(t, out.Eligibility.IsApproved(), "a request is never auto-approved")
	require.Equal(t, h.profileA.ID, out.Eligibility.MerchantProfileID)
	require.Equal(t, h.payIn4.ID, out.Eligibility.FinancingPlanID)

	again, err := h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:     merchantAuth(h.merchantA),
		PlanCode: "pay_in_4",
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
		Auth:     merchantAuth(h.merchantA),
		PlanCode: "monthly",
	})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

	_, err = h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:     merchantAuth(h.merchantA),
		PlanCode: "pay_in_3",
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
		Auth:     merchantAuth(unknown),
		PlanCode: "pay_in_4",
	})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

	_, err = h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		PlanCode: "pay_in_4",
	})
	require.True(t, cerr.IsCode(err, cerr.CodeUnauthorized))
}

func TestRequestFinancing_MerchantsAreIsolated(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	a, err := h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:     merchantAuth(h.merchantA),
		PlanCode: "pay_in_4",
	})
	require.NoError(t, err)

	b, err := h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:     merchantAuth(h.merchantB),
		PlanCode: "pay_in_4",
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
		Auth:     merchantAuth(h.merchantA),
		PlanCode: "pay_in_4",
	})
	require.NoError(t, err)

	decide := func(action merchanteligibilityuc.Action, reasons ...string) (merchanteligibilityuc.DecideFinancingOutput, error) {
		return h.uc.DecideFinancing(context.Background(), merchanteligibilityuc.DecideFinancingInput{
			Auth:              h.adminAuth(),
			MerchantProfileID: h.profileA.ID,
			FinancingPlanID:   h.payIn4.ID,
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
		Auth:     merchantAuth(h.merchantA),
		PlanCode: "pay_in_4",
	})
	require.NoError(t, err)
	require.Equal(t, model.RequestedEligibilityStatus, reopened.Eligibility.Status)
}

func TestDecideFinancing_RejectAndReplay(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	_, err := h.uc.RequestFinancing(context.Background(), merchanteligibilityuc.RequestFinancingInput{
		Auth:     merchantAuth(h.merchantA),
		PlanCode: "pay_in_4",
	})
	require.NoError(t, err)

	input := merchanteligibilityuc.DecideFinancingInput{
		Auth:              h.adminAuth(),
		MerchantProfileID: h.profileA.ID,
		FinancingPlanID:   h.payIn4.ID,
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

	requested, err := h.uc.RequestChannel(context.Background(), merchanteligibilityuc.RequestChannelInput{
		Auth:    merchantAuth(h.merchantA),
		Channel: model.POSPurchaseChannel,
	})
	require.NoError(t, err)
	require.Equal(t, model.RequestedEligibilityStatus, requested.Eligibility.Status)

	again, err := h.uc.RequestChannel(context.Background(), merchanteligibilityuc.RequestChannelInput{
		Auth:    merchantAuth(h.merchantA),
		Channel: model.POSPurchaseChannel,
	})
	require.NoError(t, err)
	require.True(t, again.Replayed)

	_, err = h.uc.RequestChannel(context.Background(), merchanteligibilityuc.RequestChannelInput{
		Auth:    merchantAuth(h.merchantA),
		Channel: model.PurchaseChannel("fax"),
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

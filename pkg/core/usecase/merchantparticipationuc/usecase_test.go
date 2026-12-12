package merchantparticipationuc_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/event/merchantparticipation"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
	"github.com/parstis/bnpl-backend/test/support/commandreceiptfixture"
)

func TestNewRequiresDependencies(t *testing.T) {
	t.Parallel()

	_, err := merchantparticipationuc.New(
		nil,
		newFakeRequests(),
		mock.NewMerchantProfile(t),
		mock.NewDecision(t),
		mock.NewOutbox(t),
		&fakeReference{},
		sha256fingerprint.New(),
		&fakeIDs{},
		adapterclock.NewFixed(time.Now(), time.UTC),
		"",
		nil,
		nil,
		nil,
		nil,
		nil,
		merchantparticipationuc.StatusRepositories{},
	)
	require.ErrorContains(t, err, "pool is required")
}

func TestNewRequiresActivationRepositories(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		agreements repo.Agreement
		writer     repo.MerchantParticipationStatusWriter
		want       string
	}{
		{
			name:       "both present",
			agreements: &unexpectedAgreementRepository{},
			writer:     &unexpectedParticipationStatusWriter{},
		},
		{
			name:   "missing agreement repository",
			writer: &unexpectedParticipationStatusWriter{},
			want:   "agreement repository is required",
		},
		{
			name:       "typed nil agreement repository",
			agreements: (*unexpectedAgreementRepository)(nil),
			writer:     &unexpectedParticipationStatusWriter{},
			want:       "agreement repository is required",
		},
		{
			name:       "missing status writer",
			agreements: &unexpectedAgreementRepository{},
			want:       "participation status writer is required",
		},
		{
			name:       "typed nil status writer",
			agreements: &unexpectedAgreementRepository{},
			writer:     (*unexpectedParticipationStatusWriter)(nil),
			want:       "participation status writer is required",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uc, err := merchantparticipationuc.New(
				mock.NewPool(t),
				newFakeRequests(),
				mock.NewMerchantProfile(t),
				mock.NewDecision(t),
				mock.NewOutbox(t),
				&fakeReference{},
				sha256fingerprint.New(),
				&fakeIDs{},
				adapterclock.NewFixed(time.Unix(0, 0), time.UTC),
				"",
				commandreceiptfixture.New(),
				&fakeReferenceVersions{},
				&fakeEvidence{},
				tc.agreements,
				tc.writer,
				statusRepoMocks(t),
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

func TestSubmit_UsesMerchantFromAuthAndSnapshotsReference(t *testing.T) {
	t.Parallel()

	h := newHarness(t, notificationDestination)
	h.noProfile()

	out, err := h.uc.Submit(merchantWorkspace(h.merchantA), merchantparticipationuc.SubmitInput{
		Auth:      merchantAuth(),
		CommandID: uuid.New(),
		Payload:   validPayload(),
	})
	require.NoError(t, err)
	require.False(t, out.Replayed)

	require.Equal(t, h.merchantA, out.Request.ExternalMerchantID)
	require.Equal(t, fixtureManager, out.Request.SubmittedBy)
	require.Equal(t, model.MerchantParticipationActorMerchant, out.Request.ActorKind)
	require.Equal(t, model.SubmittedMerchantParticipationRequestStatus, out.Request.Status)
	require.Nil(t, out.Request.MerchantProfileID)

	var snapshot map[string]any
	require.NoError(t, json.Unmarshal(out.Request.MerchantReferenceSnapshot, &snapshot))
	require.Equal(t, "Acme Shop", snapshot["trade_name"])
	require.Equal(t, h.merchantA.String(), snapshot["external_merchant_id"])

	messages := h.outbox.all()
	require.Len(t, messages, 1)
	require.Equal(t, notificationDestination, messages[0].Destination)
	require.Equal(t, merchantparticipation.EventTypeSubmitted, messages[0].EventType)
}

func TestSubmit_RequiresAuthenticatedSubjectAndCommand(t *testing.T) {
	t.Parallel()

	h := newHarness(t, "")

	_, err := h.uc.Submit(context.Background(), merchantparticipationuc.SubmitInput{
		CommandID: uuid.New(),
		Payload:   validPayload(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeUnauthorized))

	_, err = h.uc.Submit(merchantWorkspace(h.merchantA), merchantparticipationuc.SubmitInput{
		Auth:    merchantAuth(),
		Payload: validPayload(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))

	_, err = h.uc.Submit(merchantWorkspace(h.merchantA), merchantparticipationuc.SubmitInput{
		Auth:      merchantAuth(),
		CommandID: uuid.New(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))
	require.Zero(t, h.requests.count())
	require.Zero(t, h.reference.callCount())
}

func TestSubmit_DuplicateCommandReplaysWithoutSecondRequest(t *testing.T) {
	t.Parallel()

	h := newHarness(t, notificationDestination)
	h.noProfile()

	input := merchantparticipationuc.SubmitInput{
		Auth:      merchantAuth(),
		CommandID: uuid.New(),
		Payload:   validPayload(),
	}

	first, err := h.uc.Submit(merchantWorkspace(h.merchantA), input)
	require.NoError(t, err)

	// A reordered but equivalent payload is the same command.
	input.Payload.RequestedPurchaseChannels = []model.PurchaseChannel{model.OnlinePurchaseChannel}

	second, err := h.uc.Submit(merchantWorkspace(h.merchantA), input)
	require.NoError(t, err)
	require.True(t, second.Replayed)
	require.Equal(t, first.Request.ID, second.Request.ID)

	require.Equal(t, 1, h.requests.count())
	require.Equal(t, 1, h.reference.callCount(), "replay must not call Merchant Reference again")
	require.Len(t, h.outbox.all(), 1, "replay must not publish a second event")
}

func TestSubmit_SameCommandDifferentPayloadIsIdempotencyConflict(t *testing.T) {
	t.Parallel()

	h := newHarness(t, "")
	h.noProfile()

	commandID := uuid.New()

	_, err := h.uc.Submit(merchantWorkspace(h.merchantA), merchantparticipationuc.SubmitInput{
		Auth:      merchantAuth(),
		CommandID: commandID,
		Payload:   validPayload(),
	})
	require.NoError(t, err)

	changed := validPayload()
	changed.ApplicantNotes = "something else"

	_, err = h.uc.Submit(merchantWorkspace(h.merchantA), merchantparticipationuc.SubmitInput{
		Auth:      merchantAuth(),
		CommandID: commandID,
		Payload:   changed,
	})
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
	require.Equal(t, 1, h.requests.count())
}

func TestSubmit_SecondOpenRequestIsConflict(t *testing.T) {
	t.Parallel()

	h := newHarness(t, "")
	h.noProfile()

	h.submitAs(t, h.merchantA)

	_, err := h.uc.Submit(merchantWorkspace(h.merchantA), merchantparticipationuc.SubmitInput{
		Auth:      merchantAuth(),
		CommandID: uuid.New(),
		Payload:   validPayload(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	require.Equal(t, 1, h.requests.count())
}

func TestSubmit_ReferenceFailureFailsClosed(t *testing.T) {
	t.Parallel()

	h := newHarness(t, "")
	h.noProfile()

	h.reference.err = context.DeadlineExceeded

	_, err := h.uc.Submit(merchantWorkspace(h.merchantA), merchantparticipationuc.SubmitInput{
		Auth:      merchantAuth(),
		CommandID: uuid.New(),
		Payload:   validPayload(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeExternalServiceUnavailable))
	require.Zero(t, h.requests.count())
}

func TestCrossMerchantIsolation(t *testing.T) {
	t.Parallel()

	h := newHarness(t, "")
	h.noProfile()

	commandID := uuid.New()

	requestA, err := h.uc.Submit(merchantWorkspace(h.merchantA), merchantparticipationuc.SubmitInput{
		Auth:      merchantAuth(),
		CommandID: commandID,
		Payload:   validPayload(),
	})
	require.NoError(t, err)

	// Merchant B reusing merchant A's command id must neither replay A's
	// request nor learn anything about it.
	leak, err := h.uc.Submit(merchantWorkspace(h.merchantB), merchantparticipationuc.SubmitInput{
		Auth:      merchantAuth(),
		CommandID: commandID,
		Payload:   validPayload(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
	require.Empty(t, leak.Request.ID)
	require.Equal(t, 1, h.requests.count())

	// Merchant B can still submit its own request.
	requestB := h.submitAs(t, h.merchantB)
	require.Equal(t, h.merchantB, requestB.ExternalMerchantID)
	require.NotEqual(t, requestA.Request.ID, requestB.ID)

	// B cannot read A's request; A's identity is never trusted from input.
	_, err = h.uc.GetMine(merchantWorkspace(h.merchantB), merchantparticipationuc.GetInput{
		Auth:      merchantAuth(),
		RequestID: requestA.Request.ID,
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))

	own, err := h.uc.GetMine(merchantWorkspace(h.merchantA), merchantparticipationuc.GetInput{
		Auth:      merchantAuth(),
		RequestID: requestA.Request.ID,
	})
	require.NoError(t, err)
	require.Equal(t, requestA.Request.ID, own.ID)

	listA, err := h.uc.ListMine(merchantWorkspace(h.merchantA), merchantparticipationuc.ListMineInput{
		Auth: merchantAuth(),
		Page: pagination.KeysetRequest{},
	})
	require.NoError(t, err)
	require.Len(t, listA, 1)
	require.Equal(t, h.merchantA, listA[0].ExternalMerchantID)

	listB, err := h.uc.ListMine(merchantWorkspace(h.merchantB), merchantparticipationuc.ListMineInput{
		Auth: merchantAuth(),
	})
	require.NoError(t, err)
	require.Len(t, listB, 1)
	require.Equal(t, h.merchantB, listB[0].ExternalMerchantID)
}

func TestListMineEmptyIsSuccess(t *testing.T) {
	t.Parallel()

	h := newHarness(t, "")

	list, err := h.uc.ListMine(merchantWorkspace(h.merchantA), merchantparticipationuc.ListMineInput{
		Auth: merchantAuth(),
	})
	require.NoError(t, err)
	require.NotNil(t, list)
	require.Empty(t, list)
}

func TestAdminProxySubmit_RecordsAdminActor(t *testing.T) {
	t.Parallel()

	h := newHarness(t, notificationDestination)
	h.noProfile()

	out, err := h.uc.AdminProxySubmit(context.Background(), merchantparticipationuc.AdminProxySubmitInput{
		Auth:               h.adminAuth(),
		ExternalMerchantID: h.merchantA,
		CommandID:          uuid.New(),
		Payload:            validPayload(),
	})
	require.NoError(t, err)

	require.Equal(t, model.MerchantParticipationActorAdmin, out.Request.ActorKind)
	require.Equal(t, h.adminID, out.Request.SubmittedBy)
	require.Equal(t, h.merchantA, out.Request.ExternalMerchantID)
	require.NotEqual(t, fixtureManager, out.Request.SubmittedBy)

	_, err = h.uc.AdminProxySubmit(context.Background(), merchantparticipationuc.AdminProxySubmitInput{
		Auth:      h.adminAuth(),
		CommandID: uuid.New(),
		Payload:   validPayload(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "merchant id is required for admin proxy")
}

func TestAdminProxySubmit_ReplayDoesNotCrossActorKinds(t *testing.T) {
	t.Parallel()

	h := newHarness(t, "")
	h.noProfile()

	commandID := uuid.New()

	_, err := h.uc.Submit(merchantWorkspace(h.merchantA), merchantparticipationuc.SubmitInput{
		Auth:      merchantAuth(),
		CommandID: commandID,
		Payload:   validPayload(),
	})
	require.NoError(t, err)

	_, err = h.uc.AdminProxySubmit(context.Background(), merchantparticipationuc.AdminProxySubmitInput{
		Auth:               h.adminAuth(),
		ExternalMerchantID: h.merchantA,
		CommandID:          commandID,
		Payload:            validPayload(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
}

func TestStartReviewThenApprove_DoesNotActivateCreditSales(t *testing.T) {
	t.Parallel()

	h := newHarness(t, notificationDestination)
	request := h.submitAs(t, h.merchantA)

	reviewID := uuid.New()
	started, err := h.uc.StartReview(context.Background(), merchantparticipationuc.StartReviewInput{
		CommandID: reviewID,
		Auth:      h.adminAuth(),
		RequestID: request.ID,
	})
	require.NoError(t, err)
	require.Equal(t, model.UnderReviewMerchantParticipationRequestStatus, started.Request.Status)

	again, err := h.uc.StartReview(context.Background(), merchantparticipationuc.StartReviewInput{
		CommandID: reviewID,
		Auth:      h.adminAuth(),
		RequestID: request.ID,
	})
	require.NoError(t, err)
	require.True(t, again.Replayed)

	profileID := model.MerchantProfileID(uuid.New())

	// The profile is created as pending_review with no funding, limits or
	// credit kinds. SetCreditKindEnabled is deliberately not expected: the mock
	// fails the test if approval tries to enable credit sales.
	h.profileTx.EXPECT().LockByMerchantID(testifymock.Anything, h.merchantA).
		Return(model.MerchantProfile{}, cerr.ResourceNotFound(assertErr("profile not found"))).
		Once()
	h.profileTx.EXPECT().Create(
		testifymock.Anything,
		h.merchantA,
		"Acme Shop",
		model.PendingReviewMerchantStatus,
		[]model.FundingModel{},
		[]model.SettlementModel{},
		[]model.Currency{},
		model.HighRiskTier,
		uint64(0),
		model.Currency(""),
		uint(0),
		model.IRJurisdiction,
		h.now,
		h.now,
	).Return(model.MerchantProfile{
		ID:                 profileID,
		ExternalMerchantID: h.merchantA,
		Status:             model.PendingReviewMerchantStatus,
	}, nil).Once()

	out, err := h.uc.Approve(context.Background(), merchantparticipationuc.ReviewInput{
		Auth:        h.adminAuth(),
		RequestID:   request.ID,
		CommandID:   uuid.New(),
		ReasonCodes: []string{"DOCUMENTS_VERIFIED"},
		Notes:       "looks good",
	})
	require.NoError(t, err)

	require.Equal(t, model.ApprovedMerchantParticipationRequestStatus, out.Request.Status)
	require.NotNil(t, out.MerchantProfile)
	require.Equal(t, model.PendingReviewMerchantStatus, out.MerchantProfile.Status)
	require.False(t, out.MerchantProfile.Status.IsActive(), "approve must not activate credit sales")
	require.NotNil(t, out.Request.MerchantProfileID)
	require.Equal(t, profileID, *out.Request.MerchantProfileID)
	require.Equal(t, h.adminID, *out.Request.ReviewedBy)

	require.NotNil(t, out.Decision)
	require.Equal(t, model.ApprovedDecisionOutcome, out.Decision.Outcome)
	require.Equal(t, model.MerchantParticipationRequestDecisionTargetType, out.Decision.TargetType)
	require.Equal(t, request.ID.UUID(), out.Decision.TargetID)
	require.Equal(t, model.AdminDecisionActorType, out.Decision.ActorType)
	require.Equal(t, h.adminID.UUID(), *out.Decision.ActorID)
	require.Equal(t, []string{model.MerchantParticipationApprovedDecisionReason, "DOCUMENTS_VERIFIED"}, out.Decision.ReasonCodes)
	require.Equal(t, out.Decision.ID, *out.Request.LastDecisionID)

	events := h.outbox.all()
	require.Len(t, events, 2)
	require.Equal(t, merchantparticipation.EventTypeSubmitted, events[0].EventType)
	require.Equal(t, merchantparticipation.EventTypeApproved, events[1].EventType)
}

func TestApprove_LinksExistingProfileUnchanged(t *testing.T) {
	t.Parallel()

	h := newHarness(t, "")
	request := h.submitAs(t, h.merchantA)

	existing := model.MerchantProfile{
		ID:                 model.MerchantProfileID(uuid.New()),
		ExternalMerchantID: h.merchantA,
		Status:             model.SuspendedMerchantStatus,
	}
	h.profileTx.EXPECT().LockByMerchantID(testifymock.Anything, h.merchantA).Return(existing, nil).Once()

	out, err := h.uc.Approve(context.Background(), merchantparticipationuc.ReviewInput{
		Auth:      h.adminAuth(),
		RequestID: request.ID,
		CommandID: uuid.New(),
	})
	require.NoError(t, err)

	require.Equal(t, existing.ID, *out.Request.MerchantProfileID)
	require.Equal(t, model.SuspendedMerchantStatus, out.MerchantProfile.Status, "approve must not change profile status")
	require.Empty(t, h.outbox.all(), "empty destination disables the notification")
}

func TestApprove_ReplayReturnsStoredOutcome(t *testing.T) {
	t.Parallel()

	h := newHarness(t, "")
	request := h.submitAs(t, h.merchantA)

	h.profileTx.EXPECT().LockByMerchantID(testifymock.Anything, h.merchantA).
		Return(model.MerchantProfile{ID: model.MerchantProfileID(uuid.New()), ExternalMerchantID: h.merchantA}, nil).
		Once()

	input := merchantparticipationuc.ReviewInput{
		Auth:      h.adminAuth(),
		RequestID: request.ID,
		CommandID: uuid.New(),
		Notes:     "ok",
	}

	first, err := h.uc.Approve(context.Background(), input)
	require.NoError(t, err)

	second, err := h.uc.Approve(context.Background(), input)
	require.NoError(t, err)
	require.True(t, second.Replayed)
	require.Equal(t, first.Decision.ID, second.Decision.ID)
	require.Equal(t, 1, h.decisions.count())

	changed := input
	changed.Notes = "different"

	_, err = h.uc.Approve(context.Background(), changed)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
}

func TestApprove_AlreadyTerminalIsConflict(t *testing.T) {
	t.Parallel()

	h := newHarness(t, "")
	request := h.submitAs(t, h.merchantA)

	_, err := h.uc.Reject(context.Background(), merchantparticipationuc.ReviewInput{
		Auth:      h.adminAuth(),
		RequestID: request.ID,
		CommandID: uuid.New(),
		Notes:     "not eligible",
	})
	require.NoError(t, err)

	_, err = h.uc.Approve(context.Background(), merchantparticipationuc.ReviewInput{
		Auth:      h.adminAuth(),
		RequestID: request.ID,
		CommandID: uuid.New(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
}

func TestReject_RecordsDenyingDecisionAndNeverTouchesProfile(t *testing.T) {
	t.Parallel()

	h := newHarness(t, notificationDestination)
	request := h.submitAs(t, h.merchantA)

	out, err := h.uc.Reject(context.Background(), merchantparticipationuc.ReviewInput{
		Auth:        h.adminAuth(),
		RequestID:   request.ID,
		CommandID:   uuid.New(),
		ReasonCodes: []string{"MISSING_DOCUMENTS"},
		Notes:       "documents missing",
	})
	require.NoError(t, err)

	require.Equal(t, model.RejectedMerchantParticipationRequestStatus, out.Request.Status)
	require.Nil(t, out.MerchantProfile)
	require.Equal(t, model.DeniedDecisionOutcome, out.Decision.Outcome)
	require.Equal(t, []string{"MISSING_DOCUMENTS"}, out.Decision.ReasonCodes)
	require.Equal(t, h.decisions.only(t).ID, out.Decision.ID)

	events := h.outbox.all()
	require.Equal(t, merchantparticipation.EventTypeRejected, events[len(events)-1].EventType)
}

func TestReject_RequiresNotesAndValidReasonCodes(t *testing.T) {
	t.Parallel()

	h := newHarness(t, "")
	request := h.submitAs(t, h.merchantA)

	_, err := h.uc.Reject(context.Background(), merchantparticipationuc.ReviewInput{
		Auth:      h.adminAuth(),
		RequestID: request.ID,
		CommandID: uuid.New(),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))

	_, err = h.uc.Reject(context.Background(), merchantparticipationuc.ReviewInput{
		Auth:        h.adminAuth(),
		RequestID:   request.ID,
		CommandID:   uuid.New(),
		Notes:       "no",
		ReasonCodes: []string{"not valid"},
	})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))
	require.Zero(t, h.decisions.count())
}

func TestReject_DefaultsReasonCode(t *testing.T) {
	t.Parallel()

	h := newHarness(t, "")
	request := h.submitAs(t, h.merchantA)

	out, err := h.uc.Reject(context.Background(), merchantparticipationuc.ReviewInput{
		Auth:      h.adminAuth(),
		RequestID: request.ID,
		CommandID: uuid.New(),
		Notes:     "declined",
	})
	require.NoError(t, err)
	require.Equal(t, []string{model.MerchantParticipationRejectedDecisionReason}, out.Decision.ReasonCodes)
}

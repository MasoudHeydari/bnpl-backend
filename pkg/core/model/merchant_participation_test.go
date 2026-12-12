package model_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func validParticipationPayload() model.MerchantParticipationRequestPayload {
	return model.MerchantParticipationRequestPayload{
		RequestedFinancingPlanCodes: []string{"pay_in_4_upfront", "pay_in_6"},
		RequestedPurchaseChannels:   []model.PurchaseChannel{model.POSPurchaseChannel, model.PaymentLinkPurchaseChannel},
		RequestedExternalOutletIDs:  []model.ExternalOutletID{model.ExternalOutletID(uuid.New())},
		ApplicantNotes:              "please review",
	}
}

func validParticipationRequest() model.MerchantParticipationRequest {
	return model.MerchantParticipationRequest{
		ID:                        model.MerchantParticipationRequestID(uuid.New()),
		ExternalMerchantID:        model.ExternalMerchantID(uuid.New()),
		Status:                    model.SubmittedMerchantParticipationRequestStatus,
		SubmittedBy:               model.SubjectID(uuid.New()),
		ActorKind:                 model.MerchantParticipationActorMerchant,
		CommandID:                 uuid.New(),
		IdempotencyKey:            "key-1",
		IdempotencyFingerprint:    "fingerprint-1",
		MerchantReferenceSnapshot: json.RawMessage(`{"trade_name":"Shop"}`),
		Payload:                   validParticipationPayload(),
	}
}

func TestMerchantParticipationRequestStatusCanTransitionTo(t *testing.T) {
	t.Parallel()

	const (
		submitted   = model.SubmittedMerchantParticipationRequestStatus
		underReview = model.UnderReviewMerchantParticipationRequestStatus
		approved    = model.ApprovedMerchantParticipationRequestStatus
		rejected    = model.RejectedMerchantParticipationRequestStatus
		withdrawn   = model.WithdrawnMerchantParticipationRequestStatus
	)

	allowed := map[model.MerchantParticipationRequestStatus][]model.MerchantParticipationRequestStatus{
		submitted:   {underReview, approved, rejected, withdrawn},
		underReview: {approved, rejected, withdrawn},
		approved:    {},
		rejected:    {},
		withdrawn:   {},
	}

	all := []model.MerchantParticipationRequestStatus{submitted, underReview, approved, rejected, withdrawn}

	for from, targets := range allowed {
		permitted := make(map[model.MerchantParticipationRequestStatus]bool, len(targets))
		for _, target := range targets {
			permitted[target] = true
		}

		for _, to := range all {
			if from == to {
				continue
			}

			require.Equalf(t, permitted[to], from.CanTransitionTo(to), "%s -> %s", from, to)
		}
	}

	require.True(t, submitted.IsOpen())
	require.True(t, underReview.IsOpen())
	require.False(t, approved.IsOpen())
	require.True(t, approved.IsTerminal())
	require.False(t, model.MerchantParticipationRequestStatus("ready").IsValid())
	require.False(t, model.MerchantParticipationRequestStatus("provisioning").IsValid())
	require.False(t, model.MerchantParticipationRequestStatus("").IsOpen())
}

func TestMerchantParticipationRequestPayloadValidate(t *testing.T) {
	t.Parallel()

	outlet := model.ExternalOutletID(uuid.New())

	tests := []struct {
		name   string
		mutate func(*model.MerchantParticipationRequestPayload)
		valid  bool
	}{
		{name: "valid", mutate: func(*model.MerchantParticipationRequestPayload) {}, valid: true},
		{
			name: "no outlets is allowed",
			mutate: func(p *model.MerchantParticipationRequestPayload) {
				p.RequestedExternalOutletIDs = nil
			},
			valid: true,
		},
		{
			name: "no plans",
			mutate: func(p *model.MerchantParticipationRequestPayload) {
				p.RequestedFinancingPlanCodes = nil
			},
		},
		{
			name: "malformed plan code",
			mutate: func(p *model.MerchantParticipationRequestPayload) {
				p.RequestedFinancingPlanCodes = []string{"Pay In 4"}
			},
		},
		{
			name: "duplicate plan code",
			mutate: func(p *model.MerchantParticipationRequestPayload) {
				p.RequestedFinancingPlanCodes = []string{"pay_in_4", "pay_in_4"}
			},
		},
		{
			name: "no channels",
			mutate: func(p *model.MerchantParticipationRequestPayload) {
				p.RequestedPurchaseChannels = nil
			},
		},
		{
			name: "unknown channel",
			mutate: func(p *model.MerchantParticipationRequestPayload) {
				p.RequestedPurchaseChannels = []model.PurchaseChannel{"kiosk"}
			},
		},
		{
			name: "duplicate channel",
			mutate: func(p *model.MerchantParticipationRequestPayload) {
				p.RequestedPurchaseChannels = []model.PurchaseChannel{model.OnlinePurchaseChannel, model.OnlinePurchaseChannel}
			},
		},
		{
			name: "zero outlet id",
			mutate: func(p *model.MerchantParticipationRequestPayload) {
				p.RequestedExternalOutletIDs = []model.ExternalOutletID{{}}
			},
		},
		{
			name: "duplicate outlet id",
			mutate: func(p *model.MerchantParticipationRequestPayload) {
				p.RequestedExternalOutletIDs = []model.ExternalOutletID{outlet, outlet}
			},
		},
		{
			name: "notes too long",
			mutate: func(p *model.MerchantParticipationRequestPayload) {
				p.ApplicantNotes = strings.Repeat("x", model.MaxMerchantParticipationNotesRunes+1)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			payload := validParticipationPayload()
			tt.mutate(&payload)

			err := payload.Validate()
			if tt.valid {
				require.NoError(t, err)

				return
			}

			require.ErrorIs(t, err, model.ErrInvalidMerchantParticipationRequest)
		})
	}
}

func TestMerchantParticipationRequestValidate(t *testing.T) {
	t.Parallel()

	require.NoError(t, validParticipationRequest().Validate())

	tests := []struct {
		name    string
		mutate  func(*model.MerchantParticipationRequest)
		wantErr error
	}{
		{
			name:    "zero merchant",
			mutate:  func(r *model.MerchantParticipationRequest) { r.ExternalMerchantID = model.ExternalMerchantID{} },
			wantErr: model.ErrInvalidMerchantParticipationRequest,
		},
		{
			name:    "unknown status",
			mutate:  func(r *model.MerchantParticipationRequest) { r.Status = "ready" },
			wantErr: model.ErrInvalidMerchantParticipationRequestStatus,
		},
		{
			name:    "zero submitter",
			mutate:  func(r *model.MerchantParticipationRequest) { r.SubmittedBy = model.SubjectID{} },
			wantErr: model.ErrInvalidMerchantParticipationRequest,
		},
		{
			name:    "unknown actor kind",
			mutate:  func(r *model.MerchantParticipationRequest) { r.ActorKind = "robot" },
			wantErr: model.ErrInvalidMerchantParticipationActorKind,
		},
		{
			name:    "zero command id",
			mutate:  func(r *model.MerchantParticipationRequest) { r.CommandID = uuid.Nil },
			wantErr: model.ErrInvalidMerchantParticipationRequest,
		},
		{
			name:    "blank idempotency key",
			mutate:  func(r *model.MerchantParticipationRequest) { r.IdempotencyKey = "  " },
			wantErr: model.ErrInvalidMerchantParticipationRequest,
		},
		{
			name:    "blank fingerprint",
			mutate:  func(r *model.MerchantParticipationRequest) { r.IdempotencyFingerprint = "" },
			wantErr: model.ErrInvalidMerchantParticipationRequest,
		},
		{
			name:    "malformed snapshot",
			mutate:  func(r *model.MerchantParticipationRequest) { r.MerchantReferenceSnapshot = json.RawMessage(`{`) },
			wantErr: model.ErrInvalidMerchantParticipationRequest,
		},
		{
			name:    "invalid payload",
			mutate:  func(r *model.MerchantParticipationRequest) { r.Payload.RequestedFinancingPlanCodes = nil },
			wantErr: model.ErrInvalidMerchantParticipationRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			request := validParticipationRequest()
			tt.mutate(&request)

			require.ErrorIs(t, request.Validate(), tt.wantErr)
		})
	}
}

func TestMerchantParticipationRequestLifecycle(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	reviewer := model.SubjectID(uuid.New())

	t.Run("start review then approve", func(t *testing.T) {
		t.Parallel()

		reviewing, err := validParticipationRequest().StartReview(reviewer, now)
		require.NoError(t, err)
		require.Equal(t, model.UnderReviewMerchantParticipationRequestStatus, reviewing.Status)

		approved, err := reviewing.Approve(reviewer, "ok", now.Add(time.Minute))
		require.NoError(t, err)
		require.Equal(t, model.ApprovedMerchantParticipationRequestStatus, approved.Status)
		require.Equal(t, "ok", approved.ReviewNotes)
		require.NotNil(t, approved.ReviewedBy)
		require.Equal(t, reviewer, *approved.ReviewedBy)
		require.NotNil(t, approved.ReviewedAt)
		require.Equal(t, now.Add(time.Minute), *approved.ReviewedAt)
		require.False(t, approved.IsOpen())
	})

	t.Run("reject requires notes", func(t *testing.T) {
		t.Parallel()

		_, err := validParticipationRequest().Reject(reviewer, "  ", now)
		require.ErrorIs(t, err, model.ErrInvalidMerchantParticipationRequest)

		rejected, err := validParticipationRequest().Reject(reviewer, "incomplete documents", now)
		require.NoError(t, err)
		require.Equal(t, model.RejectedMerchantParticipationRequestStatus, rejected.Status)
	})

	t.Run("withdraw", func(t *testing.T) {
		t.Parallel()

		withdrawn, err := validParticipationRequest().Withdraw(now)
		require.NoError(t, err)
		require.Equal(t, model.WithdrawnMerchantParticipationRequestStatus, withdrawn.Status)
		require.Nil(t, withdrawn.ReviewedBy)

		_, err = withdrawn.Withdraw(now)
		require.ErrorIs(t, err, model.ErrInvalidStatusTransition)
	})

	t.Run("terminal request cannot be reviewed", func(t *testing.T) {
		t.Parallel()

		approved, err := validParticipationRequest().Approve(reviewer, "", now)
		require.NoError(t, err)

		_, err = approved.Reject(reviewer, "changed my mind", now)
		require.ErrorIs(t, err, model.ErrInvalidStatusTransition)

		_, err = approved.Approve(reviewer, "", now)
		require.ErrorIs(t, err, model.ErrInvalidStatusTransition)

		_, err = approved.Withdraw(now)
		require.ErrorIs(t, err, model.ErrInvalidStatusTransition)
	})

	t.Run("reviewer and time are required", func(t *testing.T) {
		t.Parallel()

		_, err := validParticipationRequest().Approve(model.SubjectID{}, "", now)
		require.ErrorIs(t, err, model.ErrInvalidMerchantParticipationRequest)

		_, err = validParticipationRequest().Approve(reviewer, "", time.Time{})
		require.ErrorIs(t, err, model.ErrInvalidMerchantParticipationRequest)

		_, err = validParticipationRequest().Withdraw(time.Time{})
		require.ErrorIs(t, err, model.ErrInvalidMerchantParticipationRequest)
	})

	t.Run("original request is not mutated", func(t *testing.T) {
		t.Parallel()

		request := validParticipationRequest()

		_, err := request.Approve(reviewer, "ok", now)
		require.NoError(t, err)
		require.Equal(t, model.SubmittedMerchantParticipationRequestStatus, request.Status)
		require.Nil(t, request.ReviewedBy)
	})
}

func TestMerchantParticipationRequestIDRoundTrip(t *testing.T) {
	t.Parallel()

	id := model.MerchantParticipationRequestID(uuid.New())

	parsed, err := model.ParseMerchantParticipationRequestID(id.String())
	require.NoError(t, err)
	require.Equal(t, id, parsed)
	require.False(t, parsed.IsZero())
	require.True(t, model.MerchantParticipationRequestID{}.IsZero())

	_, err = model.ParseMerchantParticipationRequestID("not-a-uuid")
	require.Error(t, err)
}

package merchantparticipationuc_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

func TestParticipationMerchantWorkspaceAuthorization(t *testing.T) {
	t.Parallel()

	h := newHarness(t, "")
	h.noProfile()

	auth := merchantAuth()
	in := merchantparticipationuc.SubmitInput{
		Auth:      auth,
		CommandID: uuid.New(),
		Payload:   validPayload(),
	}
	ctx := merchantWorkspace(h.merchantA)
	first, err := h.uc.Submit(ctx, in)
	require.NoError(t, err)
	require.Equal(t, h.merchantA, first.Request.ExternalMerchantID)
	require.Equal(t, auth.SubjectID, first.Request.SubmittedBy)
	require.NotEqual(t, auth.SubjectID.UUID(), h.merchantA.UUID())
	require.Empty(t, first.Request.Payload.RequestedExternalOutletIDs)

	manager := merchantAuth()
	manager.SubjectID = model.SubjectID(uuid.New())
	got, err := h.uc.GetMine(ctx, merchantparticipationuc.GetInput{
		Auth:      manager,
		RequestID: first.Request.ID,
	})
	require.NoError(t, err)
	require.Equal(t, first.Request.ID, got.ID)
	require.Equal(t, auth.SubjectID, got.SubmittedBy)

	cases := []struct {
		name string
		ctx  context.Context
		auth permission.AuthContext
	}{
		{name: "missing workspace", ctx: context.Background(), auth: auth},
		{name: "missing permission", ctx: ctx, auth: permission.AuthContext{SubjectID: auth.SubjectID}},
		{
			name: "empty selected outlets",
			ctx: permission.WithMerchantWorkspace(context.Background(), permission.MerchantWorkspace{
				MerchantID: h.merchantA,
				Scope:      model.MerchantOutletScope{Kind: model.SelectedMerchantOutlets},
			}),
			auth: auth,
		},
		{
			name: "one selected outlet",
			ctx: permission.WithMerchantWorkspace(context.Background(), permission.MerchantWorkspace{
				MerchantID: h.merchantA,
				Scope: model.MerchantOutletScope{
					Kind:      model.SelectedMerchantOutlets,
					OutletIDs: []model.ExternalOutletID{model.ExternalOutletID(uuid.New())},
				},
			}),
			auth: auth,
		},
		{
			name: "invalid workspace",
			ctx: permission.WithMerchantWorkspace(context.Background(), permission.MerchantWorkspace{
				Scope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
			}),
			auth: auth,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			replay := in
			replay.Auth = tc.auth
			out, err := h.uc.Submit(tc.ctx, replay)
			require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
			require.True(t, out.Request.ID.IsZero())

			_, err = h.uc.GetMine(tc.ctx, merchantparticipationuc.GetInput{
				Auth:      tc.auth,
				RequestID: first.Request.ID,
			})
			require.True(t, cerr.IsCode(err, cerr.CodeForbidden), "%v", err)
		})
	}

	require.Equal(t, 1, h.requests.count())
	require.Equal(t, 1, h.reference.callCount())
}

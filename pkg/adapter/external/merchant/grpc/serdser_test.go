package grpc

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	merchantv1 "github.com/parstis/bnpl-backend/gen/proto/merchant/participation/v1"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestProgressDeclarationRevision(t *testing.T) {
	p := merchant.Progress{
		RequestID:    model.MerchantParticipationRequestID(uuid.New()),
		EventID:      uuid.NewString(),
		OwnerVersion: 1,
		Status:       model.MerchantParticipationChangesRequested,
		Issues: []model.MerchantParticipationIssue{
			{
				Field:   "max_amount_minor",
				Code:    "required",
				Message: "Maximum purchase amount is required.",
			},
		},
	}
	req, err := toProgressRequest(p)
	require.NoError(t, err)
	require.NotNil(t, req.DeclarationRevision)
	require.Zero(t, req.GetDeclarationRevision())

	p.DeclarationRevision = 2
	req, err = toProgressRequest(p)
	require.NoError(t, err)
	require.Equal(t, int64(2), req.GetDeclarationRevision())
}

func TestMapRevisionConflict(t *testing.T) {
	s, err := status.New(codes.FailedPrecondition, "conflict").WithDetails(&errdetails.ErrorInfo{
		Domain: "parstis.merchant.participation.v1",
		Reason: "business_line.declaration_revision_conflict",
	})
	require.NoError(t, err)
	require.ErrorIs(t, mapError("test", s.Err()), merchant.ErrDeclarationRevisionConflict)
	require.True(t, isContractError(s.Err()))
	require.False(t, isContractError(status.Error(codes.Unavailable, "unavailable")))
}

func TestProvisioningReportHasNoAccountReference(t *testing.T) {
	p := merchant.Progress{
		RequestID:           model.MerchantParticipationRequestID(uuid.New()),
		EventID:             uuid.NewString(),
		OwnerVersion:        1,
		DeclarationRevision: 1,
		Status:              model.MerchantParticipationProvisioning,
	}
	req, err := toProgressRequest(p)
	if err != nil {
		t.Fatal(err)
	}

	require.Equal(t, merchantv1.ParticipationStatus_PARTICIPATION_STATUS_PROVISIONING, req.GetStatus())
	require.Nil(t, req.ExternalAccountReference)
	require.Empty(t, req.GetIssues())
}

func TestSnapshotRequiresAggregateVersion(t *testing.T) {
	response := &merchantv1.ParticipationSnapshot{
		RequestId:                 uuid.NewString(),
		BusinessLineCode:          "bnpl",
		CredentialManagementOwner: "bnpl",
		Status:                    merchantv1.ParticipationStatus_PARTICIPATION_STATUS_REQUESTED,
	}
	_, err := toSnapshot(response)
	require.ErrorIs(t, err, merchant.ErrBlocked)

	response.AggregateVersion = 5
	snapshot, err := toSnapshot(response)
	require.NoError(t, err)
	require.Equal(t, int64(5), snapshot.AggregateVersion)
	require.Zero(t, snapshot.OwnerVersion)
}

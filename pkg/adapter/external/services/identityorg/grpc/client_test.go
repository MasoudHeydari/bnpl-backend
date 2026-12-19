package grpc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	grpcclient "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	organizationv1 "github.com/parstis/bnpl-backend/gen/proto/identity/organization/v1"
	cbnoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	lognoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/log/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type fakeOrganizationService struct {
	response *organizationv1.GetOrganizationResponse
	err      error
	request  *organizationv1.GetOrganizationRequest
}

func (f *fakeOrganizationService) GetOrganization(
	_ context.Context,
	in *organizationv1.GetOrganizationRequest,
	_ ...grpcclient.CallOption,
) (*organizationv1.GetOrganizationResponse, error) {
	f.request = in

	return f.response, f.err
}

func newTestClient(t *testing.T, fake *fakeOrganizationService) *Client {
	t.Helper()

	client, err := newClient(fake, time.Second, cbnoop.New(), lognoop.New())
	require.NoError(t, err)

	return client
}

func TestNew_RequiresDependencies(t *testing.T) {
	t.Parallel()

	_, err := New(nil, time.Second, cbnoop.New(), lognoop.New())
	require.Error(t, err)

	_, err = newClient(&fakeOrganizationService{}, time.Second, nil, lognoop.New())
	require.Error(t, err)

	_, err = newClient(&fakeOrganizationService{}, time.Second, cbnoop.New(), nil)
	require.Error(t, err)
}

func TestGetOrganization_MapsActive(t *testing.T) {
	t.Parallel()

	id := model.ExternalOrganizationID(uuid.New())
	fake := &fakeOrganizationService{response: &organizationv1.GetOrganizationResponse{
		OrganizationId:   id.String(),
		DisplayName:      "Acme",
		Status:           organizationv1.OrganizationStatus_ORGANIZATION_STATUS_ACTIVE,
		AggregateVersion: 7,
	}}

	ref, err := newTestClient(t, fake).GetOrganization(context.Background(), id)
	require.NoError(t, err)
	require.Equal(t, id.String(), fake.request.GetOrganizationId())
	require.Equal(t, identityorg.OrganizationRef{
		ExternalID:       id,
		DisplayName:      "Acme",
		Status:           identityorg.StatusActive,
		AggregateVersion: 7,
	}, ref)
}

func TestGetOrganization_FailsClosed(t *testing.T) {
	t.Parallel()

	id := model.ExternalOrganizationID(uuid.New())
	other := model.ExternalOrganizationID(uuid.New())

	tests := []struct {
		name     string
		fake     *fakeOrganizationService
		wantErr  error
		wantCode cerr.Code
	}{
		{
			name:    "not found",
			fake:    &fakeOrganizationService{err: status.Error(codes.NotFound, "no org")},
			wantErr: identityorg.ErrNotFound,
		},
		{
			name:    "permission denied",
			fake:    &fakeOrganizationService{err: status.Error(codes.PermissionDenied, "denied")},
			wantErr: identityorg.ErrBlocked,
		},
		{
			name:     "unavailable",
			fake:     &fakeOrganizationService{err: status.Error(codes.Unavailable, "down")},
			wantCode: cerr.CodeExternalServiceUnavailable,
		},
		{
			name:     "deadline exceeded",
			fake:     &fakeOrganizationService{err: status.Error(codes.DeadlineExceeded, "slow")},
			wantCode: cerr.CodeExternalServiceUnavailable,
		},
		{
			name: "unspecified status",
			fake: &fakeOrganizationService{response: &organizationv1.GetOrganizationResponse{
				OrganizationId: id.String(),
				Status:         organizationv1.OrganizationStatus_ORGANIZATION_STATUS_UNSPECIFIED,
			}},
			wantErr: identityorg.ErrBlocked,
		},
		{
			name: "identity mismatch",
			fake: &fakeOrganizationService{response: &organizationv1.GetOrganizationResponse{
				OrganizationId: other.String(),
				Status:         organizationv1.OrganizationStatus_ORGANIZATION_STATUS_ACTIVE,
			}},
			wantErr: identityorg.ErrBlocked,
		},
		{
			name:    "nil response",
			fake:    &fakeOrganizationService{},
			wantErr: identityorg.ErrBlocked,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := newTestClient(t, tt.fake).GetOrganization(context.Background(), id)
			require.Error(t, err)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			}

			if tt.wantCode != "" {
				require.True(t, cerr.IsCode(err, tt.wantCode), err)
			}
		})
	}
}

func TestGetOrganization_ZeroIDIsBlocked(t *testing.T) {
	t.Parallel()

	_, err := newTestClient(t, &fakeOrganizationService{}).GetOrganization(
		context.Background(),
		model.ExternalOrganizationID{},
	)
	require.ErrorIs(t, err, identityorg.ErrBlocked)
}

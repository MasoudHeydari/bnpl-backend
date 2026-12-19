package merchantparticipationuc_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	wire "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	ref "github.com/parstis/bnpl-backend/gen/proto/parstis/merchant/reference/v1"
	merchantgrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/merchant/grpc"
	breakernoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
)

func TestSubmitClassifiesMerchantReferenceErrors(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		cause error
		code  cerr.Code
	}{
		{"malformed success", merchant.ErrProtocolFailure, cerr.CodeExternalServiceUnavailable},
		{"temporary dependency failure", merchant.ErrDependencyUnavailable, cerr.CodeExternalServiceUnavailable},
		{"disabled integration", merchant.ErrBlocked, cerr.CodeExternalServiceUnavailable},
		{"workload is unauthorized", merchant.ErrWorkloadUnauthorized, cerr.CodeExternalServiceUnavailable},
		{"provider confirmed resource not found", merchant.ErrReferenceNotFound, cerr.CodeResourceNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "")
			h.noProfile()
			h.reference.err = tc.cause

			got, err := h.uc.Submit(merchantWorkspace(h.merchantA), merchantparticipationuc.SubmitInput{
				Auth:      merchantAuth(),
				CommandID: uuid.New(),
				Payload:   validPayload(),
			})
			require.True(t, cerr.IsCode(err, tc.code), "got %v, want %s", err, tc.code)
			require.Zero(t, got)
			require.Zero(t, h.requests.count())
		})
	}
}

func TestSubmitDistinguishesMalformedWireFactsFromBusinessDenials(t *testing.T) {
	t.Parallel()

	const activeMerchant = ref.MerchantOperationalStatus_MERCHANT_OPERATIONAL_STATUS_ACTIVE
	const suspendedMerchant = ref.MerchantOperationalStatus_MERCHANT_OPERATIONAL_STATUS_SUSPENDED
	const activeOutlet = ref.OutletOperationalStatus_OUTLET_OPERATIONAL_STATUS_ACTIVE
	const inactiveOutlet = ref.OutletOperationalStatus_OUTLET_OPERATIONAL_STATUS_INACTIVE
	for _, tc := range []struct {
		name           string
		merchantStatus ref.MerchantOperationalStatus
		outletStatus   ref.OutletOperationalStatus
		prepOnly       *bool
		want           cerr.Code
	}{
		{
			name:           "suspended Merchant",
			merchantStatus: suspendedMerchant,
			want:           cerr.CodeConflict,
		},
		{
			name:           "inactive Outlet",
			merchantStatus: activeMerchant,
			outletStatus:   inactiveOutlet,
			prepOnly:       proto.Bool(false),
			want:           cerr.CodeConflict,
		},
		{
			name:           "order-preparation-only Outlet",
			merchantStatus: activeMerchant,
			outletStatus:   activeOutlet,
			prepOnly:       proto.Bool(true),
			want:           cerr.CodeConflict,
		},
		{
			name:           "malformed Outlet from same RPC",
			merchantStatus: activeMerchant,
			outletStatus:   activeOutlet,
			want:           cerr.CodeExternalServiceUnavailable,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := &referenceSemanticsConn{
				merchantStatus: tc.merchantStatus,
				outletStatus:   tc.outletStatus,
				prepOnly:       tc.prepOnly,
			}
			client, err := merchantgrpc.NewReferenceClient(conn, time.Second, breakernoop.New())
			require.NoError(t, err)
			h := newHarnessWithReference(t, "", client)
			h.noProfile()

			payload := validPayload()
			payload.RequestedExternalOutletIDs = []model.ExternalOutletID{model.ExternalOutletID(uuid.New())}
			got, err := h.uc.Submit(merchantWorkspace(h.merchantA), merchantparticipationuc.SubmitInput{
				Auth:      merchantAuth(),
				CommandID: uuid.New(),
				Payload:   payload,
			})
			require.True(t, cerr.IsCode(err, tc.want), "got %v, want %s", err, tc.want)
			require.Zero(t, got)
			require.Zero(t, h.requests.count())
		})
	}
}

type referenceSemanticsConn struct {
	wire.ClientConnInterface
	merchantStatus ref.MerchantOperationalStatus
	outletStatus   ref.OutletOperationalStatus
	prepOnly       *bool
}

func (c *referenceSemanticsConn) Invoke(
	_ context.Context,
	method string,
	in any,
	out any,
	_ ...wire.CallOption,
) error {
	observed := timestamppb.New(time.Unix(1, 0))
	switch request := in.(type) {
	case *ref.GetMerchantRequest:
		response, ok := out.(*ref.GetMerchantResponse)
		if !ok || method != ref.MerchantReferenceService_GetMerchant_FullMethodName {
			return status.Error(codes.Internal, "unexpected test Merchant call")
		}

		response.Merchant = &ref.MerchantReference{
			MerchantId:           request.GetMerchantId(),
			ContractingSubjectId: "10000000-0000-4000-8000-000000000002",
			TradeName:            "Merchant",
			OperationalStatus:    c.merchantStatus,
			MerchantVersion:      1,
		}
		response.ObservedAt = observed

	case *ref.GetOutletRequest:
		response, ok := out.(*ref.GetOutletResponse)
		if !ok || method != ref.MerchantReferenceService_GetOutlet_FullMethodName {
			return status.Error(codes.Internal, "unexpected test Outlet call")
		}

		response.Outlet = &ref.OutletReference{
			MerchantId:                 request.GetMerchantId(),
			OutletId:                   request.GetOutletId(),
			DisplayName:                "Outlet",
			OperationalStatus:          c.outletStatus,
			Presences:                  []ref.OutletPresence{ref.OutletPresence_OUTLET_PRESENCE_VIRTUAL},
			OutletVersion:              1,
			OrderPreparationOnly:       c.prepOnly,
			VirtualPresenceAttestation: ref.VirtualPresenceAttestation_VIRTUAL_PRESENCE_ATTESTATION_ATTESTED,
		}
		response.ObservedAt = observed

	default:
		return status.Error(codes.Unimplemented, "unexpected test call")
	}

	return nil
}

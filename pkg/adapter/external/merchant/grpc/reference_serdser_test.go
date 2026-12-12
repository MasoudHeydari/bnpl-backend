package grpc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	wire "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	ref "github.com/parstis/bnpl-backend/gen/proto/parstis/merchant/reference/v1"
	breakernoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type officialCommercialServer struct {
	ref.UnimplementedMerchantReferenceServiceServer
}
type officialLegalServer struct {
	ref.UnimplementedMerchantLegalReferenceServiceServer
}

type officialScenario struct {
	Label    string
	RPC      string
	Request  json.RawMessage
	Response json.RawMessage
	Error    *struct{ Code, Reason, Field string }
}

type officialMethod struct {
	fullName string
	request  proto.Message
	response proto.Message
}

func officialMethodFor(t *testing.T, rpc string) officialMethod {
	t.Helper()

	switch rpc {
	case "GetMerchant":
		return officialMethod{"/parstis.merchant.reference.v1.MerchantReferenceService/GetMerchant", &ref.GetMerchantRequest{}, &ref.GetMerchantResponse{}}

	case "GetOutlet":
		return officialMethod{"/parstis.merchant.reference.v1.MerchantReferenceService/GetOutlet", &ref.GetOutletRequest{}, &ref.GetOutletResponse{}}

	case "ListOutlets":
		return officialMethod{"/parstis.merchant.reference.v1.MerchantReferenceService/ListOutlets", &ref.ListOutletsRequest{}, &ref.ListOutletsResponse{}}

	case "GetMerchantLegalReference":
		return officialMethod{
			"/parstis.merchant.reference.v1.MerchantLegalReferenceService/GetMerchantLegalReference",
			&ref.GetMerchantLegalReferenceRequest{},
			&ref.GetMerchantLegalReferenceResponse{},
		}

	default:
		t.Fatalf("unexpected official method %s", rpc)

		return officialMethod{}
	}
}

func TestOfficialFixturesAcrossBNPLAdapters(t *testing.T) {
	body, err := os.ReadFile("testdata/merchant-outlet-reference-v1-examples.json")
	require.NoError(t, err)
	var cases []officialScenario
	require.NoError(t, json.Unmarshal(body, &cases))
	require.Len(t, cases, 12)

	for _, tc := range cases {
		t.Run(tc.Label, func(t *testing.T) {
			method := officialMethodFor(t, tc.RPC)
			require.NoError(t, protojson.Unmarshal(tc.Request, method.request))

			var fixtureError error
			if tc.Error == nil {
				require.NoError(t, protojson.Unmarshal(tc.Response, method.response))
			} else {
				var code codes.Code
				require.NoError(t, code.UnmarshalJSON([]byte(`"`+tc.Error.Code+`"`)))
				info := &errdetails.ErrorInfo{Domain: referenceErrorDomain, Reason: tc.Error.Reason}
				if tc.Error.Field != "" {
					info.Metadata = map[string]string{"field": tc.Error.Field}
				}

				detailStatus, detailErr := status.New(code, "sensitive upstream message").WithDetails(info)
				require.NoError(t, detailErr)
				fixtureError = detailStatus.Err()
			}

			listener := bufconn.Listen(1 << 16)
			server := wire.NewServer(wire.UnaryInterceptor(
				func(_ context.Context, req any, info *wire.UnaryServerInfo, _ wire.UnaryHandler) (any, error) {
					message, ok := req.(proto.Message)
					if !ok || info.FullMethod != method.fullName || !proto.Equal(message, method.request) {
						return nil, status.Error(codes.Internal, "fixture request mismatch")
					}

					return method.response, fixtureError
				}))
			ref.RegisterMerchantReferenceServiceServer(server, officialCommercialServer{})
			ref.RegisterMerchantLegalReferenceServiceServer(server, officialLegalServer{})
			started := make(chan error, 1)
			go func() { started <- server.Serve(listener) }()
			t.Cleanup(func() {
				server.Stop()
				require.NoError(t, <-started)
			})

			conn, err := wire.NewClient(
				"passthrough:///merchant-reference-fixture",
				wire.WithTransportCredentials(insecure.NewCredentials()),
				wire.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
					return listener.DialContext(ctx)
				}),
			)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, conn.Close()) })
			commercial, err := NewReferenceClient(conn, time.Second, breakernoop.New())
			require.NoError(t, err)
			legal, err := NewLegalReferenceClient(conn, time.Second, breakernoop.New())
			require.NoError(t, err)

			ctx := context.Background()
			switch req := method.request.(type) {
			case *ref.GetMerchantRequest:
				mid := mustMerchantID(t, req.GetMerchantId())
				got, gotErr := commercial.GetMerchant(ctx, mid)
				requireFixtureError(t, tc, gotErr)
				if tc.Error == nil {
					response, ok := method.response.(*ref.GetMerchantResponse)
					require.True(t, ok)
					want := response.GetMerchant()
					require.Equal(t, mid, got.MerchantID)
					require.Equal(t, want.GetContractingSubjectId(), got.ContractingSubjectID.String())
					require.Equal(t, want.GetMerchantVersion(), got.AggregateVersion)
				}

			case *ref.GetOutletRequest:
				mid := mustMerchantID(t, req.GetMerchantId())
				oid, idErr := model.ParseExternalOutletID(req.GetOutletId())
				require.NoError(t, idErr)
				got, gotErr := commercial.GetOutlet(ctx, mid, oid)
				requireFixtureError(t, tc, gotErr)
				if tc.Error == nil {
					require.Equal(t, oid, got.OutletID)
					require.Zero(t, got.Versions.MerchantAggregateVersion)
					require.Len(t, got.Presences, 2)
				}

			case *ref.ListOutletsRequest:
				mid := mustMerchantID(t, req.GetMerchantId())
				got, gotErr := commercial.ListMerchantOutlets(ctx, mid, req.GetPageSize(), req.GetPageToken())
				requireFixtureError(t, tc, gotErr)
				if tc.Error == nil {
					want, ok := method.response.(*ref.ListOutletsResponse)
					require.True(t, ok)
					require.Len(t, got.Outlets, len(want.GetOutlets()))
					require.Equal(t, want.GetNextPageToken(), got.NextPageToken)
				}

			case *ref.GetMerchantLegalReferenceRequest:
				mid := mustMerchantID(t, req.GetMerchantId())
				subject, idErr := model.ParseExternalSubjectID(req.GetExpectedContractingSubjectId())
				require.NoError(t, idErr)
				got, gotErr := legal.GetMerchantLegalReference(ctx, mid, subject)
				requireFixtureError(t, tc, gotErr)
				if tc.Error == nil {
					want, ok := method.response.(*ref.GetMerchantLegalReferenceResponse)
					require.True(t, ok)
					require.Equal(t, want.GetLegalDataVersion(), got.LegalDataVersion)
					require.Equal(t, subject, got.ContractingSubjectID)
					if individual := want.GetIndividual(); individual != nil {
						require.Equal(t, individual.GetNationalCode(), got.Individual.NationalCode)
						require.Nil(t, got.Company)
					} else {
						require.NotNil(t, got.Company)
						require.Equal(t, want.GetCompany().GetNationalIdentifier(), got.Company.NationalIdentifier)
						require.Nil(t, got.Individual)
					}
				}
			}
		})
	}
}

func mustMerchantID(t *testing.T, raw string) model.ExternalMerchantID {
	t.Helper()

	id, err := model.ParseExternalMerchantID(raw)
	require.NoError(t, err)

	return id
}

func requireFixtureError(t *testing.T, tc officialScenario, err error) {
	t.Helper()
	if tc.Error == nil {
		require.NoError(t, err)

		return
	}

	want := map[string]error{
		"DEPENDENCY_UNAVAILABLE":       merchant.ErrDependencyUnavailable,
		"OUTLET_NOT_FOUND":             merchant.ErrReferenceNotFound,
		"INVALID_PAGE_TOKEN":           merchant.ErrInvalidPageToken,
		"ACCESS_DENIED":                merchant.ErrWorkloadUnauthorized,
		"CONTRACTING_SUBJECT_MISMATCH": merchant.ErrContractingSubjectMismatch,
		"LEGAL_DATA_NOT_VERIFIED":      merchant.ErrLegalDataNotVerified,
	}[tc.Error.Reason]
	require.NotNil(t, want)
	require.ErrorIs(t, err, want)
	require.NotContains(t, err.Error(), "sensitive upstream")
}

func TestOfficialErrorsNeverExposeProviderText(t *testing.T) {
	t.Parallel()

	for key, expected := range referenceErrors {
		t.Run(key.reason, func(t *testing.T) {
			wireStatus, err := status.New(key.code, "upstream private value").WithDetails(&errdetails.ErrorInfo{
				Domain: referenceErrorDomain, Reason: key.reason,
			})
			require.NoError(t, err)
			got := mapError("test", wireStatus.Err())
			require.ErrorIs(t, got, expected)
			require.NotContains(t, got.Error(), "upstream private value")
		})
	}

	wrong, err := status.New(codes.NotFound, "wrong code").WithDetails(&errdetails.ErrorInfo{
		Domain: referenceErrorDomain, Reason: "CONTRACTING_SUBJECT_MISMATCH",
	})
	require.NoError(t, err)
	require.ErrorIs(t, mapError("test", wrong.Err()), merchant.ErrProtocolFailure)
	require.ErrorIs(t, mapError("test", status.Error(codes.Unimplemented, "do not fallback")), merchant.ErrProtocolFailure)
	require.ErrorIs(t, mapError("test", status.Error(codes.Unavailable, "other")), merchant.ErrDependencyUnavailable)
	require.ErrorIs(t, mapError("test", context.DeadlineExceeded), context.DeadlineExceeded)
	require.ErrorIs(t, mapError("test", context.Canceled), context.Canceled)
	got := mapError("test", errors.New("TLS SAN and internal identity"))
	require.False(t, strings.Contains(got.Error(), "SAN"))
}

func TestReferenceRejectsMalformedCommercialAndLegalFacts(t *testing.T) {
	body, err := os.ReadFile("testdata/merchant-outlet-reference-v1-examples.json")
	require.NoError(t, err)
	var cases []officialScenario
	require.NoError(t, json.Unmarshal(body, &cases))

	for _, tc := range cases {
		if tc.Error != nil {
			continue
		}

		method := officialMethodFor(t, tc.RPC)
		require.NoError(t, protojson.Unmarshal(tc.Response, method.response))
		switch raw := method.response.(type) {
		case *ref.GetMerchantResponse:
			mid := mustMerchantID(t, raw.GetMerchant().GetMerchantId())
			for name, mutate := range map[string]func(*ref.GetMerchantResponse){
				"missing wrapper":     func(r *ref.GetMerchantResponse) { r.Merchant = nil },
				"noncanonical UUID":   func(r *ref.GetMerchantResponse) { r.Merchant.MerchantId = "{" + r.Merchant.MerchantId + "}" },
				"unknown enum":        func(r *ref.GetMerchantResponse) { r.Merchant.OperationalStatus = ref.MerchantOperationalStatus(100) },
				"unspecified enum":    func(r *ref.GetMerchantResponse) { r.Merchant.OperationalStatus = 0 },
				"missing observed at": func(r *ref.GetMerchantResponse) { r.ObservedAt = nil },
				"invalid version":     func(r *ref.GetMerchantResponse) { r.Merchant.MerchantVersion = 0 },
				"missing subject":     func(r *ref.GetMerchantResponse) { r.Merchant.ContractingSubjectId = "" },
			} {
				t.Run(tc.Label+"/"+name, func(t *testing.T) {
					r := proto.CloneOf(raw)
					mutate(r)
					_, err := toMerchantRef(r, mid)
					require.ErrorIs(t, err, merchant.ErrProtocolFailure)
				})
			}

		case *ref.GetOutletResponse:
			mid := mustMerchantID(t, raw.GetOutlet().GetMerchantId())
			oid, err := model.ParseExternalOutletID(raw.GetOutlet().GetOutletId())
			require.NoError(t, err)
			explicitFalse := proto.CloneOf(raw)
			explicitFalse.Outlet.OrderPreparationOnly = proto.Bool(false)
			ok, err := toOutletRef(explicitFalse.GetOutlet(), mid, oid, explicitFalse.GetObservedAt())
			require.NoError(t, err)
			require.False(t, ok.OrderPreparationOnly)
			for name, mutate := range map[string]func(*ref.GetOutletResponse){
				"missing outlet":      func(r *ref.GetOutletResponse) { r.Outlet = nil },
				"wrong merchant":      func(r *ref.GetOutletResponse) { r.Outlet.MerchantId = r.Outlet.OutletId },
				"wrong outlet":        func(r *ref.GetOutletResponse) { r.Outlet.OutletId = r.Outlet.MerchantId },
				"invalid version":     func(r *ref.GetOutletResponse) { r.Outlet.OutletVersion = -1 },
				"missing prep flag":   func(r *ref.GetOutletResponse) { r.Outlet.OrderPreparationOnly = nil },
				"unknown presence":    func(r *ref.GetOutletResponse) { r.Outlet.Presences[0] = 100 },
				"duplicate presence":  func(r *ref.GetOutletResponse) { r.Outlet.Presences = append(r.Outlet.Presences, r.Outlet.Presences[0]) },
				"missing attestation": func(r *ref.GetOutletResponse) { r.Outlet.VirtualPresenceAttestation = 0 },
			} {
				t.Run(tc.Label+"/"+name, func(t *testing.T) {
					r := proto.CloneOf(raw)
					mutate(r)
					_, err := toOutletRef(r.GetOutlet(), mid, oid, r.GetObservedAt())
					require.ErrorIs(t, err, merchant.ErrProtocolFailure)
				})
			}

		case *ref.GetMerchantLegalReferenceResponse:
			mid := mustMerchantID(t, raw.GetMerchantId())
			subject, err := model.ParseExternalSubjectID(raw.GetContractingSubjectId())
			require.NoError(t, err)
			for name, mutate := range map[string]func(*ref.GetMerchantLegalReferenceResponse){
				"missing party":         func(r *ref.GetMerchantLegalReferenceResponse) { r.ContractingParty = nil },
				"missing evidence":      func(r *ref.GetMerchantLegalReferenceResponse) { r.EvidenceReference = "" },
				"empty version":         func(r *ref.GetMerchantLegalReferenceResponse) { r.LegalDataVersion = " " },
				"missing verification":  func(r *ref.GetMerchantLegalReferenceResponse) { r.VerifiedAt = nil },
				"invalid timestamp":     func(r *ref.GetMerchantLegalReferenceResponse) { r.ObservedAt = &timestamppb.Timestamp{Nanos: -1} },
				"expired when observed": func(r *ref.GetMerchantLegalReferenceResponse) { r.ValidUntil = r.ObservedAt },
			} {
				t.Run(tc.Label+"/"+name, func(t *testing.T) {
					r := proto.CloneOf(raw)
					mutate(r)
					_, err := toLegalReference(r, mid, subject)
					require.ErrorIs(t, err, merchant.ErrProtocolFailure)
				})
			}

			r := proto.CloneOf(raw)
			r.ContractingSubjectId = r.MerchantId
			_, err = toLegalReference(r, mid, subject)
			require.ErrorIs(t, err, merchant.ErrProtocolFailure)

			r.ContractingSubjectId = ""
			_, err = toLegalReference(r, mid, subject)
			require.ErrorIs(t, err, merchant.ErrProtocolFailure)
		}
	}
}

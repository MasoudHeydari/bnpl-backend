package grpc

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	wire "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/parstis/bnpl-backend/gen/proto/merchant/reference/v1"
	breakernoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	resti18n "github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n"
	i18nbuiltin "github.com/parstis/bnpl-backend/pkg/adapter/restful/i18n/builtin"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestSalesChannelLanguageAcrossHTTPAndGRPC(t *testing.T) {
	owner, err := model.ParseExternalMerchantID(salesFixtureOwner)
	require.NoError(t, err)
	listener := bufconn.Listen(1 << 16)
	preferences := make(chan []string, 6)
	server := wire.NewServer(wire.UnaryInterceptor(func(ctx context.Context, _ any, info *wire.UnaryServerInfo, _ wire.UnaryHandler) (any, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		values := md.Get("accept-language")
		preferences <- values
		label := "Instagram"
		if len(values) == 1 && values[0] == "fa-IR" {
			label = "اینستاگرام"
		}

		channel := &pb.SalesChannelReference{
			MerchantId: salesFixtureOwner, SalesChannelId: "channel-x", ChannelVersion: 1,
			Type: pb.SalesChannelType_SALES_CHANNEL_TYPE_SOCIAL_ACCOUNT, Status: pb.SalesChannelStatus_SALES_CHANNEL_STATUS_ACTIVE,
			Destination: &pb.SalesChannelReference_SocialAccount{SocialAccount: &pb.SocialAccountSalesChannel{
				PlatformCode: "instagram", AccountHandle: "shop", PlatformLabel: label,
			}},
		}
		switch info.FullMethod {
		case pb.MerchantReferenceService_GetSalesChannel_FullMethodName:
			return &pb.GetSalesChannelResponse{SalesChannel: channel, ObservedAt: timestamppb.Now()}, nil
		case pb.MerchantReferenceService_ListSalesChannels_FullMethodName:
			return &pb.ListSalesChannelsResponse{SalesChannels: []*pb.SalesChannelReference{channel}, ObservedAt: timestamppb.Now()}, nil
		default:
			return nil, status.Error(codes.Unimplemented, "unexpected RPC")
		}
	}))
	pb.RegisterMerchantReferenceServiceServer(server, officialCommercialServer{})
	started := make(chan error, 1)
	go func() { started <- server.Serve(listener) }()
	t.Cleanup(func() {
		server.Stop()
		require.NoError(t, <-started)
	})

	conn, err := wire.NewClient("passthrough:///merchant-language-fixture",
		wire.WithTransportCredentials(insecure.NewCredentials()),
		wire.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	client, err := NewReferenceClient(conn, time.Second, breakernoop.New())
	require.NoError(t, err)
	localizer, err := i18nbuiltin.New(resti18n.LocaleFAIR)
	require.NoError(t, err)
	engine := gin.New()
	// Even if BNPL's own response defaults to Persian, an absent request
	// preference must let Merchant choose its own default English label.
	engine.Use(middleware.Language(localizer, resti18n.LocaleFAIR))
	engine.GET("/", func(c *gin.Context) {
		page, callErr := client.ListSalesChannels(c.Request.Context(), owner, 1, "")
		require.NoError(t, callErr)
		require.Len(t, page.Channels, 1)
		channel, callErr := client.GetSalesChannel(c.Request.Context(), owner, "channel-x")
		require.NoError(t, callErr)
		c.JSON(http.StatusOK, []string{page.Channels[0].Social.PlatformLabel, channel.Social.PlatformLabel})
	})

	for _, tc := range []struct {
		language string
		label    string
	}{
		{language: "fa-IR", label: "اینستاگرام"},
		{language: "en-US", label: "Instagram"},
		{label: "Instagram"},
	} {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		if tc.language != "" {
			request.Header.Set(header.AcceptLanguage, tc.language)
		}
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusOK, recorder.Code)
		require.Contains(t, recorder.Body.String(), tc.label)
		for i := 0; i < 2; i++ {
			select {
			case got := <-preferences:
				if tc.language == "" {
					require.Empty(t, got)
				} else {
					require.Equal(t, []string{tc.language}, got)
				}
			case <-time.After(time.Second):
				t.Fatal("sales channel RPC metadata not observed")
			}
		}
	}
}

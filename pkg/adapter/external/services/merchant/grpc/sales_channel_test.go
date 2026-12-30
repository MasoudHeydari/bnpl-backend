package grpc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/parstis/bnpl-backend/gen/proto/merchant/reference/v1"
	breakernoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/circuitbreaker/noop"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const salesFixtureOwner = "55555555-5555-4555-8555-555555555555"

func TestMerchantReadRegistrationPresenceAndLegacyVersion(t *testing.T) {
	owner, err := model.ParseExternalMerchantID(salesFixtureOwner)
	require.NoError(t, err)
	record := &pb.MerchantReference{
		MerchantId:           salesFixtureOwner,
		ContractingSubjectId: "22222222-2222-4222-8222-222222222222",
		TradeName:            "Synthetic shop",
		OperationalStatus:    pb.MerchantOperationalStatus_MERCHANT_OPERATIONAL_STATUS_ACTIVE,
		MerchantVersion:      1,
	}
	response := &pb.GetMerchantResponse{Merchant: record, ObservedAt: timestamppb.Now()}
	old, err := toMerchantRef(response, owner)
	require.NoError(t, err)
	require.Nil(t, old.HasPhysicalOutlet)
	require.Nil(t, old.MerchantType)
	require.Nil(t, old.BaseRegistration)

	legal, registration := pb.MerchantType_MERCHANT_TYPE_LEGAL_ENTITY, pb.BaseRegistrationStatus_BASE_REGISTRATION_STATUS_NOT_COMPLETED
	record.MerchantType, record.BaseRegistrationStatus, record.HasPhysicalOutlet = &legal, &registration, proto.Bool(false)
	read, err := toMerchantRef(response, owner)
	require.NoError(t, err)
	require.NotNil(t, read.HasPhysicalOutlet)
	require.False(t, *read.HasPhysicalOutlet)
	require.Equal(t, merchant.LegalEntityMerchantType, *read.MerchantType)
	require.Equal(t, merchant.NotCompletedBaseRegistration, *read.BaseRegistration)

	unknown, unknownRegistration := pb.MerchantType(99), pb.BaseRegistrationStatus(99)
	record.MerchantType, record.BaseRegistrationStatus, record.HasPhysicalOutlet = &unknown, &unknownRegistration, proto.Bool(true)
	read, err = toMerchantRef(response, owner)
	require.NoError(t, err)
	require.True(t, *read.HasPhysicalOutlet)
	require.Equal(t, merchant.UnknownMerchantType, *read.MerchantType)
	require.Equal(t, merchant.UnknownBaseRegistration, *read.BaseRegistration)
	require.Equal(t, old.VersionObservation(), read.VersionObservation())
}

func TestSalesChannelMappingAndScopes(t *testing.T) {
	owner, err := model.ParseExternalMerchantID(salesFixtureOwner)
	require.NoError(t, err)
	now := timestamppb.Now()
	record := &pb.SalesChannelReference{
		MerchantId: salesFixtureOwner, SalesChannelId: "channel-x", ChannelVersion: 1,
		Type:        pb.SalesChannelType_SALES_CHANNEL_TYPE_WEBSITE,
		Destination: &pb.SalesChannelReference_Website{Website: &pb.WebsiteSalesChannel{PublicUrl: "https://example.test"}},
	}
	for wire, want := range map[pb.SalesChannelStatus]model.SalesChannelStatus{
		pb.SalesChannelStatus_SALES_CHANNEL_STATUS_ACTIVE:   model.ActiveSalesChannel,
		pb.SalesChannelStatus_SALES_CHANNEL_STATUS_INACTIVE: model.InactiveSalesChannel,
		pb.SalesChannelStatus_SALES_CHANNEL_STATUS_RETIRED:  model.RetiredSalesChannel,
	} {
		record.Status = wire
		got, err := toSalesChannelRef(record, owner, "channel-x", now)
		require.NoError(t, err)
		require.Equal(t, want, got.Status)
		require.NotNil(t, got.Website)
	}

	_, err = toSalesChannelRef(record, owner, "wrong-id", now)
	require.ErrorIs(t, err, merchant.ErrProtocolFailure)
	other, err := model.ParseExternalMerchantID("66666666-6666-4666-8666-666666666666")
	require.NoError(t, err)
	_, err = toSalesChannelRef(record, other, "channel-x", now)
	require.ErrorIs(t, err, merchant.ErrProtocolFailure)

	record.ChannelVersion = 0
	_, err = toSalesChannelRef(record, owner, "channel-x", now)
	require.ErrorIs(t, err, merchant.ErrProtocolFailure)

	record.ChannelVersion = 1
	record.Type = pb.SalesChannelType_SALES_CHANNEL_TYPE_SOCIAL_ACCOUNT
	_, err = toSalesChannelRef(record, owner, "channel-x", now)
	require.ErrorIs(t, err, merchant.ErrProtocolFailure)
	record.Status = pb.SalesChannelStatus(99)
	_, err = toSalesChannelRef(record, owner, "channel-x", now)
	require.ErrorIs(t, err, merchant.ErrReferenceFactsUnknown)

	// Older v1 providers may omit the display label: use the stable code.
	// A translated label must not change the stable destination binding.
	record.Status = pb.SalesChannelStatus_SALES_CHANNEL_STATUS_ACTIVE
	social := &pb.SocialAccountSalesChannel{PlatformCode: "instagram", AccountHandle: "shop"}
	record.Destination = &pb.SalesChannelReference_SocialAccount{SocialAccount: social}
	legacy, err := toSalesChannelRef(record, owner, "channel-x", now)
	require.NoError(t, err)
	require.Equal(t, "instagram", legacy.Social.PlatformLabel)
	social.PlatformLabel = "  "
	legacy, err = toSalesChannelRef(record, owner, "channel-x", now)
	require.NoError(t, err)
	require.Equal(t, "instagram", legacy.Social.PlatformLabel)
	social.PlatformLabel = "اینستاگرام"
	old, err := toSalesChannelRef(record, owner, "channel-x", now)
	require.NoError(t, err)
	label := "اینستاگرام فارسی"
	social.PlatformLabel = label
	translated, err := toSalesChannelRef(record, owner, "channel-x", now)
	require.NoError(t, err)
	require.Equal(t, label, translated.Social.PlatformLabel)
	oldBinding, err := old.BindingSnapshot()
	require.NoError(t, err)
	newBinding, err := translated.BindingSnapshot()
	require.NoError(t, err)
	require.Equal(t, oldBinding, newBinding)

	page, err := toListSalesChannelsResult(&pb.ListSalesChannelsResponse{ObservedAt: now}, owner, 0, "")
	require.NoError(t, err)
	require.NotNil(t, page.Channels)
	require.Empty(t, page.Channels)
}

func TestSalesChannelOldServerAndWorkloadErrors(t *testing.T) {
	client := ReferenceClient{breaker: breakernoop.New(), timeout: time.Second}
	for code, expected := range map[codes.Code]error{
		codes.Unimplemented:    merchant.ErrSalesChannelRPCUnavailable,
		codes.Unauthenticated:  merchant.ErrWorkloadUnauthenticated,
		codes.PermissionDenied: merchant.ErrWorkloadPermissionDenied,
		codes.Unavailable:      merchant.ErrDependencyUnavailable,
	} {
		err := client.executeSalesChannel(t.Context(), "test", func(context.Context) error {
			return status.Error(code, "upstream-sensitive-text")
		})
		require.ErrorIs(t, err, expected)
		require.NotContains(t, err.Error(), "upstream-sensitive-text")
	}
}

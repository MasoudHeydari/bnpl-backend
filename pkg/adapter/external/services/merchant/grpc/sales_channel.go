package grpc

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/parstis/bnpl-backend/gen/proto/merchant/reference/v1"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/language"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var _ merchant.SalesChannelReferenceClient = (*ReferenceClient)(nil)

func cloneBool(v *bool) *bool {
	if v == nil {
		return nil
	}

	out := *v
	return &out
}

func toMerchantType(v *pb.MerchantType) *merchant.MerchantType {
	if v == nil {
		return nil
	}

	out := merchant.UnknownMerchantType
	switch *v {
	case pb.MerchantType_MERCHANT_TYPE_INDIVIDUAL:
		out = merchant.IndividualMerchantType

	case pb.MerchantType_MERCHANT_TYPE_LEGAL_ENTITY:
		out = merchant.LegalEntityMerchantType
	}

	return &out
}

func toBaseRegistration(v *pb.BaseRegistrationStatus) *merchant.BaseRegistrationStatus {
	if v == nil {
		return nil
	}

	out := merchant.UnknownBaseRegistration
	switch *v {
	case pb.BaseRegistrationStatus_BASE_REGISTRATION_STATUS_COMPLETED:
		out = merchant.CompletedBaseRegistration

	case pb.BaseRegistrationStatus_BASE_REGISTRATION_STATUS_NOT_COMPLETED:
		out = merchant.NotCompletedBaseRegistration
	}

	return &out
}

func validChannelID(id model.ExternalSalesChannelID) bool {
	return !id.IsZero() && strings.TrimSpace(id.String()) == id.String()
}

func toSalesChannelRef(
	record *pb.SalesChannelReference,
	owner model.ExternalMerchantID,
	channel model.ExternalSalesChannelID,
	observation *timestamppb.Timestamp,
) (merchant.SalesChannelReference, error) {
	const op = "grpc.toSalesChannelRef"

	actual := model.ExternalSalesChannelID(record.GetSalesChannelId())
	actualOwner, err := model.ParseExternalMerchantID(record.GetMerchantId())
	if err != nil || actualOwner.IsZero() || actualOwner.String() != record.GetMerchantId() ||
		actualOwner != owner || !validChannelID(actual) || !channel.IsZero() && actual != channel {
		return merchant.SalesChannelReference{}, fmt.Errorf("%s: invalid or mismatched channel identity: %w", op, merchant.ErrProtocolFailure)
	}

	observed, err := referenceTime(observation)
	if err != nil || record.GetChannelVersion() <= 0 {
		return merchant.SalesChannelReference{}, fmt.Errorf("%s: invalid observation time or channel version: %w", op, merchant.ErrProtocolFailure)
	}

	ref := merchant.SalesChannelReference{ID: actual, MerchantID: actualOwner, ObservedAt: observed, Version: record.GetChannelVersion()}
	if record.DisplayName != nil {
		name := *record.DisplayName
		ref.DisplayName = &name
	}

	switch record.GetStatus() {
	case pb.SalesChannelStatus_SALES_CHANNEL_STATUS_ACTIVE:
		ref.Status = model.ActiveSalesChannel

	case pb.SalesChannelStatus_SALES_CHANNEL_STATUS_INACTIVE:
		ref.Status = model.InactiveSalesChannel

	case pb.SalesChannelStatus_SALES_CHANNEL_STATUS_RETIRED:
		ref.Status = model.RetiredSalesChannel

	default:
		return merchant.SalesChannelReference{}, fmt.Errorf("%s: missing or unknown channel status: %w", op, merchant.ErrReferenceFactsUnknown)
	}

	switch record.GetType() {
	case pb.SalesChannelType_SALES_CHANNEL_TYPE_WEBSITE:
		website := record.GetWebsite()
		value := website.GetPublicUrl()
		parsed, err := url.Parse(value)
		if website == nil || err != nil || parsed.Hostname() == "" || parsed.User != nil ||
			(parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(value) != value {
			return merchant.SalesChannelReference{}, fmt.Errorf("%s: invalid website destination: %w", op, merchant.ErrProtocolFailure)
		}

		ref.Kind = model.WebsiteSalesChannel
		ref.Website = &merchant.WebsiteDestination{PublicURL: value}

	case pb.SalesChannelType_SALES_CHANNEL_TYPE_SOCIAL_ACCOUNT:
		social := record.GetSocialAccount()
		if social == nil || strings.TrimSpace(social.GetPlatformCode()) == "" || strings.TrimSpace(social.GetAccountHandle()) == "" {
			return merchant.SalesChannelReference{}, fmt.Errorf("%s: invalid social destination: %w", op, merchant.ErrProtocolFailure)
		}

		ref.Kind = model.SocialMediaSalesChannel
		label := social.GetPlatformLabel()
		if strings.TrimSpace(label) == "" {
			// Compatibility with the previous v1 provider; never change the stable code.
			label = social.GetPlatformCode()
		}

		ref.Social = &merchant.SocialDestination{PlatformCode: social.GetPlatformCode(), AccountHandle: social.GetAccountHandle(), PlatformLabel: label}

	default:
		return merchant.SalesChannelReference{}, fmt.Errorf("%s: missing or unknown channel type: %w", op, merchant.ErrReferenceFactsUnknown)
	}

	return ref, nil
}

func toListSalesChannelsResult(
	response *pb.ListSalesChannelsResponse,
	owner model.ExternalMerchantID,
	size uint32,
	token string,
) (merchant.ListSalesChannelsResult, error) {
	const op = "grpc.toListSalesChannelsResult"

	observed, err := referenceTime(response.GetObservedAt())
	if err != nil {
		return merchant.ListSalesChannelsResult{}, fmt.Errorf("%s: invalid observation time: %w", op, err)
	}

	if size == 0 {
		size = 50
	}

	items := response.GetSalesChannels()
	if len(items) > int(size) || token != "" && token == response.GetNextPageToken() {
		return merchant.ListSalesChannelsResult{}, fmt.Errorf("%s: invalid page bounds or repeated cursor: %w", op, merchant.ErrProtocolFailure)
	}

	refs := make([]merchant.SalesChannelReference, 0, len(items))
	seen := make(map[model.ExternalSalesChannelID]struct{}, len(items))
	for _, item := range items {
		ref, err := toSalesChannelRef(item, owner, "", response.GetObservedAt())
		if err != nil {
			return merchant.ListSalesChannelsResult{}, fmt.Errorf("%s: decode channel: %w", op, err)
		}

		if _, duplicate := seen[ref.ID]; duplicate {
			return merchant.ListSalesChannelsResult{}, fmt.Errorf("%s: duplicate channel: %w", op, merchant.ErrProtocolFailure)
		}

		seen[ref.ID] = struct{}{}
		refs = append(refs, ref)
	}

	return merchant.ListSalesChannelsResult{
		Channels: refs, NextPageToken: response.GetNextPageToken(), ObservedAt: observed,
	}, nil
}

// GetSalesChannel reads the channel using the exact Merchant/Channel identity pair.
func (c *ReferenceClient) GetSalesChannel(
	ctx context.Context,
	owner model.ExternalMerchantID,
	channel model.ExternalSalesChannelID,
) (merchant.SalesChannelReference, error) {
	const op = "grpc.ReferenceClient.GetSalesChannel"

	if owner.IsZero() || !validChannelID(channel) {
		return merchant.SalesChannelReference{}, fmt.Errorf("%s: merchant and channel IDs required: %w", op, merchant.ErrInvalidRequest)
	}

	request := &pb.GetSalesChannelRequest{MerchantId: owner.String(), SalesChannelId: channel.String()}
	var result merchant.SalesChannelReference
	err := c.executeSalesChannel(ctx, op, func(ctx context.Context) error {
		response, err := c.client.GetSalesChannel(ctx, request)
		if err != nil {
			return err
		}

		result, err = toSalesChannelRef(response.GetSalesChannel(), owner, channel, response.GetObservedAt())
		return err
	})
	if err != nil {
		return merchant.SalesChannelReference{}, err
	}

	return result, nil
}

// ListSalesChannels reads a provider page without imposing a sort order or
// filtering inactive and retired channels.
func (c *ReferenceClient) ListSalesChannels(
	ctx context.Context,
	owner model.ExternalMerchantID,
	pageSize uint32,
	pageToken string,
) (merchant.ListSalesChannelsResult, error) {
	const op = "grpc.ReferenceClient.ListSalesChannels"

	if owner.IsZero() || pageSize > 100 {
		return merchant.ListSalesChannelsResult{}, fmt.Errorf("%s: invalid merchant or page size: %w", op, merchant.ErrInvalidRequest)
	}

	request := &pb.ListSalesChannelsRequest{MerchantId: owner.String(), PageSize: pageSize, PageToken: pageToken}
	var result merchant.ListSalesChannelsResult
	err := c.executeSalesChannel(ctx, op, func(ctx context.Context) error {
		response, err := c.client.ListSalesChannels(ctx, request)
		if err != nil {
			return err
		}

		result, err = toListSalesChannelsResult(response, owner, pageSize, pageToken)
		return err
	})
	if err != nil {
		return merchant.ListSalesChannelsResult{}, err
	}

	return result, nil
}

// A server that has not implemented the new method must not open the circuit
// shared with legacy operations. No fallback fabricates a successful result.
func (c *ReferenceClient) executeSalesChannel(ctx context.Context, op string, call func(context.Context) error) error {
	if preference := language.AcceptLanguage(ctx); preference != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, "accept-language", preference)
	}

	var outcome error
	err := executeReference(
		ctx,
		c.timeout,
		c.breaker,
		circuitMerchantReference,
		op,
		func(ctx context.Context) error {
			err := call(ctx)
			switch {
			case status.Code(err) == codes.Unimplemented:
				outcome = merchant.ErrSalesChannelRPCUnavailable

			case status.Code(err) == codes.Unauthenticated:
				outcome = errors.Join(merchant.ErrWorkloadUnauthorized, merchant.ErrWorkloadUnauthenticated)

			case status.Code(err) == codes.PermissionDenied:
				outcome = errors.Join(merchant.ErrWorkloadUnauthorized, merchant.ErrWorkloadPermissionDenied)

			case errors.Is(err, merchant.ErrReferenceFactsUnknown):
				outcome = merchant.ErrReferenceFactsUnknown

			default:
				return err
			}

			return nil
		},
	)
	if err != nil {
		return err
	}

	if outcome != nil {
		return fmt.Errorf("%s: %w", op, outcome)
	}

	return nil
}

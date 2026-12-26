//go:build development

package grpc

import (
	"fmt"

	"google.golang.org/protobuf/proto"

	pb "github.com/parstis/bnpl-backend/gen/proto/parstis/merchant/reference/v1"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ValidateFakeResponse validates the configured snapshot without inventing a
// full matching request. The normal RPC path checks requested identity and
// page scope against the response again.
func ValidateFakeResponse(method string, response proto.Message) error {
	const op = "grpc.ValidateFakeResponse"

	wire, err := proto.Marshal(response)
	if err != nil {
		return fmt.Errorf("%s: invalid Merchant reply", op)
	}

	if err := validateFakeReply(method, wire); err != nil {
		return fmt.Errorf("%s: invalid Merchant reply: %w", op, merchant.ErrProtocolFailure)
	}

	return nil
}

func validateFakeReply(method string, wire []byte) error {
	switch method {
	case pb.MerchantReferenceService_GetMerchant_FullMethodName:
		var response pb.GetMerchantResponse
		if err := proto.Unmarshal(wire, &response); err != nil {
			return err
		}

		id, err := model.ParseExternalMerchantID(response.GetMerchant().GetMerchantId())
		if err != nil {
			return err
		}

		_, err = toMerchantRef(&response, id)
		return err

	case pb.MerchantReferenceService_GetOutlet_FullMethodName:
		var response pb.GetOutletResponse
		if err := proto.Unmarshal(wire, &response); err != nil {
			return err
		}

		id, err := model.ParseExternalMerchantID(response.GetOutlet().GetMerchantId())
		if err != nil {
			return err
		}

		_, err = toOutletRef(response.GetOutlet(), id, model.ExternalOutletID{}, response.GetObservedAt())
		return err

	case pb.MerchantReferenceService_ListOutlets_FullMethodName:
		var response pb.ListOutletsResponse
		if err := proto.Unmarshal(wire, &response); err != nil {
			return err
		}

		var id model.ExternalMerchantID
		if outlets := response.GetOutlets(); len(outlets) > 0 {
			parsed, err := model.ParseExternalMerchantID(outlets[0].GetMerchantId())
			if err != nil {
				return err
			}

			id = parsed
		}

		_, err := toListOutletsResult(&response, id, 100, "")
		return err

	case pb.MerchantReferenceService_GetSalesChannel_FullMethodName:
		var response pb.GetSalesChannelResponse
		if err := proto.Unmarshal(wire, &response); err != nil {
			return err
		}

		id, err := model.ParseExternalMerchantID(response.GetSalesChannel().GetMerchantId())
		if err != nil {
			return err
		}

		_, err = toSalesChannelRef(response.GetSalesChannel(), id, "", response.GetObservedAt())
		return err

	case pb.MerchantReferenceService_ListSalesChannels_FullMethodName:
		var response pb.ListSalesChannelsResponse
		if err := proto.Unmarshal(wire, &response); err != nil {
			return err
		}

		var id model.ExternalMerchantID
		if channels := response.GetSalesChannels(); len(channels) > 0 {
			parsed, err := model.ParseExternalMerchantID(channels[0].GetMerchantId())
			if err != nil {
				return err
			}

			id = parsed
		}

		_, err := toListSalesChannelsResult(&response, id, 100, "")
		return err

	case pb.MerchantLegalReferenceService_GetMerchantLegalReference_FullMethodName:
		var response pb.GetMerchantLegalReferenceResponse
		if err := proto.Unmarshal(wire, &response); err != nil {
			return err
		}

		id, err := model.ParseExternalMerchantID(response.GetMerchantId())
		if err != nil || id.IsZero() {
			return merchant.ErrProtocolFailure
		}

		subject, err := model.ParseExternalSubjectID(response.GetContractingSubjectId())
		if err != nil || subject.IsZero() {
			return merchant.ErrProtocolFailure
		}

		_, err = toLegalReference(&response, id, subject)
		return err

	default:
		return merchant.ErrProtocolFailure
	}
}

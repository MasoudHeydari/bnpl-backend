package grpc

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	referencev1 "github.com/parstis/bnpl-backend/gen/proto/parstis/merchant/reference/v1"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func toMerchantRef(
	response *referencev1.GetMerchantResponse,
	expectedMerchantID model.ExternalMerchantID,
) (merchant.MerchantRef, error) {
	const op = "grpc.toMerchantRef"

	record := response.GetMerchant()
	if record == nil {
		return merchant.MerchantRef{}, fmt.Errorf("%s: empty merchant: %w", op, merchant.ErrProtocolFailure)
	}

	merchantID, err := model.ParseExternalMerchantID(record.GetMerchantId())
	if err != nil || merchantID.IsZero() || merchantID.String() != record.GetMerchantId() || merchantID != expectedMerchantID {
		return merchant.MerchantRef{}, fmt.Errorf("%s: invalid or mismatched merchant id: %w", op, merchant.ErrProtocolFailure)
	}

	subject, err := model.ParseExternalSubjectID(record.GetContractingSubjectId())
	if err != nil || subject.IsZero() || subject.String() != record.GetContractingSubjectId() {
		return merchant.MerchantRef{}, fmt.Errorf("%s: invalid contracting subject: %w", op, merchant.ErrProtocolFailure)
	}

	state, err := mapMerchantStatus(record.GetOperationalStatus())
	if err != nil {
		return merchant.MerchantRef{}, fmt.Errorf("%s: %w", op, err)
	}

	observed, err := referenceTime(response.GetObservedAt())
	if err != nil {
		return merchant.MerchantRef{}, fmt.Errorf("%s: observation: %w", op, err)
	}

	if record.GetMerchantVersion() <= 0 || strings.TrimSpace(record.GetTradeName()) == "" {
		return merchant.MerchantRef{}, fmt.Errorf("%s: missing merchant version or trade name: %w", op, merchant.ErrProtocolFailure)
	}

	return merchant.MerchantRef{
		MerchantID:           merchantID,
		ContractingSubjectID: subject,
		TradeName:            record.GetTradeName(),
		CommercialStatus:     state,
		AggregateVersion:     record.GetMerchantVersion(),
		ObservedAt:           observed,
		MerchantType:         toMerchantType(record.MerchantType),
		BaseRegistration:     toBaseRegistration(record.BaseRegistrationStatus),
		HasPhysicalOutlet:    cloneBool(record.HasPhysicalOutlet),
	}, nil
}

func referenceTime(t *timestamppb.Timestamp) (time.Time, error) {
	if t == nil || t.CheckValid() != nil {
		return time.Time{}, merchant.ErrProtocolFailure
	}

	return t.AsTime().UTC(), nil
}

func toOutletRef(
	response *referencev1.OutletReference,
	expectedMerchantID model.ExternalMerchantID,
	expectedOutletID model.ExternalOutletID,
	observedAt *timestamppb.Timestamp,
) (merchant.OutletRef, error) {
	const op = "grpc.toOutletRef"

	if response == nil {
		return merchant.OutletRef{}, fmt.Errorf("%s: empty response: %w", op, merchant.ErrProtocolFailure)
	}

	merchantID, err := model.ParseExternalMerchantID(response.GetMerchantId())
	if err != nil || merchantID.IsZero() || merchantID.String() != response.GetMerchantId() {
		return merchant.OutletRef{}, fmt.Errorf("%s: invalid merchant id: %w", op, merchant.ErrProtocolFailure)
	}

	if !expectedMerchantID.IsZero() && merchantID != expectedMerchantID {
		return merchant.OutletRef{}, fmt.Errorf("%s: merchant id mismatch: %w", op, merchant.ErrProtocolFailure)
	}

	outletID, err := model.ParseExternalOutletID(response.GetOutletId())
	if err != nil || outletID.IsZero() || outletID.String() != response.GetOutletId() {
		return merchant.OutletRef{}, fmt.Errorf("%s: invalid outlet id: %w", op, merchant.ErrProtocolFailure)
	}

	if !expectedOutletID.IsZero() && outletID != expectedOutletID {
		return merchant.OutletRef{}, fmt.Errorf("%s: outlet id mismatch: %w", op, merchant.ErrProtocolFailure)
	}

	status, err := mapOutletStatus(response.GetOperationalStatus())
	if err != nil {
		return merchant.OutletRef{}, fmt.Errorf("%s: %w", op, err)
	}

	if response.GetOutletVersion() <= 0 {
		return merchant.OutletRef{}, fmt.Errorf("%s: aggregate version required: %w", op, merchant.ErrProtocolFailure)
	}

	displayName := response.GetDisplayName()
	if strings.TrimSpace(displayName) == "" {
		return merchant.OutletRef{}, fmt.Errorf("%s: display name required: %w", op, merchant.ErrProtocolFailure)
	}

	presences, err := mapOutletPresences(response.GetPresences())
	if err != nil {
		return merchant.OutletRef{}, fmt.Errorf("%s: %w", op, err)
	}

	observed, err := referenceTime(observedAt)
	if err != nil {
		return merchant.OutletRef{}, fmt.Errorf("%s: observation: %w", op, err)
	}

	if response.OrderPreparationOnly == nil {
		return merchant.OutletRef{}, fmt.Errorf("%s: missing preparation-only fact: %w", op, merchant.ErrProtocolFailure)
	}

	attestation, err := mapAttestation(response.GetVirtualPresenceAttestation(), presences)
	if err != nil {
		return merchant.OutletRef{}, fmt.Errorf("%s: attestation: %w", op, err)
	}

	return merchant.OutletRef{
		OutletID:                   outletID,
		MerchantID:                 merchantID,
		DisplayName:                displayName,
		Status:                     status,
		Versions:                   merchant.ReferenceVersions{OutletAggregateVersion: response.GetOutletVersion()},
		VirtualPresenceAttestation: attestation,
		ObservedAt:                 observed,
		AggregateVersion:           response.GetOutletVersion(),
		Presences:                  presences,
		OrderPreparationOnly:       response.GetOrderPreparationOnly(),
	}, nil
}

func toListOutletsResult(
	response *referencev1.ListOutletsResponse,
	expectedMerchantID model.ExternalMerchantID,
	pageSize uint32,
	pageToken string,
) (merchant.ListOutletsResult, error) {
	const op = "grpc.toListOutletsResult"

	if response == nil {
		return merchant.ListOutletsResult{}, fmt.Errorf("%s: empty response: %w", op, merchant.ErrProtocolFailure)
	}

	observed, err := referenceTime(response.GetObservedAt())
	if err != nil {
		return merchant.ListOutletsResult{}, fmt.Errorf("%s: observation: %w", op, err)
	}

	if pageSize == 0 {
		pageSize = 50
	}

	if len(response.GetOutlets()) > int(pageSize) ||
		(response.GetNextPageToken() != "" &&
			(len(response.GetOutlets()) == 0 || response.GetNextPageToken() == pageToken)) {
		return merchant.ListOutletsResult{}, fmt.Errorf("%s: invalid page extent or repeated cursor: %w", op, merchant.ErrProtocolFailure)
	}

	outlets := make([]merchant.OutletRef, 0, len(response.GetOutlets()))
	var previous string
	for _, item := range response.GetOutlets() {
		ref, err := toOutletRef(item, expectedMerchantID, model.ExternalOutletID{}, response.GetObservedAt())
		if err != nil {
			return merchant.ListOutletsResult{}, fmt.Errorf("%s: %w", op, err)
		}

		if current := ref.OutletID.String(); previous >= current {
			return merchant.ListOutletsResult{}, fmt.Errorf("%s: invalid outlet order: %w", op, merchant.ErrProtocolFailure)
		}

		previous = ref.OutletID.String()
		outlets = append(outlets, ref)
	}

	return merchant.ListOutletsResult{
		Outlets:       outlets,
		NextPageToken: response.GetNextPageToken(),
		ObservedAt:    observed,
	}, nil
}

func mapMerchantStatus(status referencev1.MerchantOperationalStatus) (merchant.OperationalStatus, error) {
	const op = "grpc.mapMerchantStatus"

	switch status {
	case referencev1.MerchantOperationalStatus_MERCHANT_OPERATIONAL_STATUS_INACTIVE:
		return merchant.OperationalStatusInactive, nil

	case referencev1.MerchantOperationalStatus_MERCHANT_OPERATIONAL_STATUS_ACTIVE:
		return merchant.OperationalStatusActive, nil

	case referencev1.MerchantOperationalStatus_MERCHANT_OPERATIONAL_STATUS_SUSPENDED:
		return merchant.OperationalStatusSuspended, nil

	case referencev1.MerchantOperationalStatus_MERCHANT_OPERATIONAL_STATUS_CLOSED:
		return merchant.OperationalStatusClosed, nil

	case referencev1.MerchantOperationalStatus_MERCHANT_OPERATIONAL_STATUS_UNSPECIFIED:
		return "", fmt.Errorf("%s: unspecified status: %w", op, merchant.ErrProtocolFailure)

	default:
		return "", fmt.Errorf("%s: unknown status: %w", op, merchant.ErrProtocolFailure)
	}
}

func mapOutletStatus(status referencev1.OutletOperationalStatus) (merchant.OperationalStatus, error) {
	const op = "grpc.mapOutletStatus"

	switch status {
	case referencev1.OutletOperationalStatus_OUTLET_OPERATIONAL_STATUS_INACTIVE:
		return merchant.OperationalStatusInactive, nil

	case referencev1.OutletOperationalStatus_OUTLET_OPERATIONAL_STATUS_ACTIVE:
		return merchant.OperationalStatusActive, nil

	case referencev1.OutletOperationalStatus_OUTLET_OPERATIONAL_STATUS_SUSPENDED:
		return merchant.OperationalStatusSuspended, nil

	case referencev1.OutletOperationalStatus_OUTLET_OPERATIONAL_STATUS_CLOSED:
		return merchant.OperationalStatusClosed, nil

	case referencev1.OutletOperationalStatus_OUTLET_OPERATIONAL_STATUS_UNSPECIFIED:
		return "", fmt.Errorf("%s: unspecified status: %w", op, merchant.ErrProtocolFailure)

	default:
		return "", fmt.Errorf("%s: unknown status: %w", op, merchant.ErrProtocolFailure)
	}
}

func mapOutletPresences(values []referencev1.OutletPresence) ([]model.OutletPresence, error) {
	const op = "grpc.mapOutletPresences"

	if len(values) == 0 {
		return nil, fmt.Errorf("%s: at least one presence required: %w", op, merchant.ErrProtocolFailure)
	}

	presences := make([]model.OutletPresence, 0, len(values))
	var previous referencev1.OutletPresence
	for _, value := range values {
		if value <= previous {
			return nil, fmt.Errorf("%s: duplicate or out-of-order presence: %w", op, merchant.ErrProtocolFailure)
		}

		previous = value
		var presence model.OutletPresence
		switch value {
		case referencev1.OutletPresence_OUTLET_PRESENCE_PHYSICAL:
			presence = model.OutletPresencePhysical

		case referencev1.OutletPresence_OUTLET_PRESENCE_VIRTUAL:
			presence = model.OutletPresenceVirtual

		case referencev1.OutletPresence_OUTLET_PRESENCE_UNSPECIFIED:
			return nil, fmt.Errorf("%s: unspecified presence: %w", op, merchant.ErrProtocolFailure)

		default:
			return nil, fmt.Errorf("%s: unknown presence: %w", op, merchant.ErrProtocolFailure)
		}

		presences = append(presences, presence)
	}

	return presences, nil
}

func mapAttestation(
	value referencev1.VirtualPresenceAttestation,
	presences []model.OutletPresence,
) (merchant.VirtualPresenceAttestation, error) {
	virtual := slices.Contains(presences, model.OutletPresenceVirtual)
	switch {
	case !virtual && value == referencev1.VirtualPresenceAttestation_VIRTUAL_PRESENCE_ATTESTATION_NOT_APPLICABLE:
		return merchant.VirtualPresenceNotApplicable, nil

	case virtual && value == referencev1.VirtualPresenceAttestation_VIRTUAL_PRESENCE_ATTESTATION_NOT_ATTESTED:
		return merchant.VirtualPresenceNotAttested, nil

	case virtual && value == referencev1.VirtualPresenceAttestation_VIRTUAL_PRESENCE_ATTESTATION_ATTESTED:
		return merchant.VirtualPresenceAttested, nil

	default:
		return "", merchant.ErrProtocolFailure
	}
}

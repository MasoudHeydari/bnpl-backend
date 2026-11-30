package grpc

import (
	"fmt"

	referencev1 "github.com/parstis/bnpl-backend/gen/proto/merchant/reference/v1"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func toMerchantRef(response *referencev1.MerchantReference) (merchant.MerchantRef, error) {
	const op = "grpc.toMerchantRef"

	if response == nil {
		return merchant.MerchantRef{}, fmt.Errorf("%s: empty response: %w", op, merchant.ErrBlocked)
	}

	merchantID, err := model.ParseExternalMerchantID(response.GetMerchantId())
	if err != nil || merchantID.IsZero() || merchantID.String() != response.GetMerchantId() {
		return merchant.MerchantRef{}, fmt.Errorf("%s: invalid merchant id: %w", op, merchant.ErrBlocked)
	}

	status, err := mapOperationalStatus(response.GetCommercialStatus())
	if err != nil {
		return merchant.MerchantRef{}, fmt.Errorf("%s: %w", op, err)
	}

	if response.GetAggregateVersion() <= 0 {
		return merchant.MerchantRef{}, fmt.Errorf("%s: aggregate version required: %w", op, merchant.ErrBlocked)
	}

	tradeName := response.GetTradeName()
	if tradeName == "" {
		return merchant.MerchantRef{}, fmt.Errorf("%s: trade name required: %w", op, merchant.ErrBlocked)
	}

	return merchant.MerchantRef{
		MerchantID:       merchantID,
		TradeName:        tradeName,
		CommercialStatus: status,
		AggregateVersion: response.GetAggregateVersion(),
	}, nil
}

func toOutletRef(
	response *referencev1.OutletReference,
	expectedMerchantID model.ExternalMerchantID,
	expectedOutletID model.ExternalOutletID,
) (merchant.OutletRef, error) {
	const op = "grpc.toOutletRef"

	if response == nil {
		return merchant.OutletRef{}, fmt.Errorf("%s: empty response: %w", op, merchant.ErrBlocked)
	}

	merchantID, err := model.ParseExternalMerchantID(response.GetMerchantId())
	if err != nil || merchantID.IsZero() || merchantID.String() != response.GetMerchantId() {
		return merchant.OutletRef{}, fmt.Errorf("%s: invalid merchant id: %w", op, merchant.ErrBlocked)
	}

	if !expectedMerchantID.IsZero() && merchantID != expectedMerchantID {
		return merchant.OutletRef{}, fmt.Errorf("%s: merchant id mismatch: %w", op, merchant.ErrBlocked)
	}

	outletID, err := model.ParseExternalOutletID(response.GetOutletId())
	if err != nil || outletID.IsZero() || outletID.String() != response.GetOutletId() {
		return merchant.OutletRef{}, fmt.Errorf("%s: invalid outlet id: %w", op, merchant.ErrBlocked)
	}

	if !expectedOutletID.IsZero() && outletID != expectedOutletID {
		return merchant.OutletRef{}, fmt.Errorf("%s: outlet id mismatch: %w", op, merchant.ErrBlocked)
	}

	status, err := mapOperationalStatus(response.GetStatus())
	if err != nil {
		return merchant.OutletRef{}, fmt.Errorf("%s: %w", op, err)
	}

	if response.GetAggregateVersion() <= 0 {
		return merchant.OutletRef{}, fmt.Errorf("%s: aggregate version required: %w", op, merchant.ErrBlocked)
	}

	displayName := response.GetDisplayName()
	if displayName == "" {
		return merchant.OutletRef{}, fmt.Errorf("%s: display name required: %w", op, merchant.ErrBlocked)
	}

	presences, err := mapOutletPresences(response.GetPresences())
	if err != nil {
		return merchant.OutletRef{}, fmt.Errorf("%s: %w", op, err)
	}

	bnpl, err := mapBnplOutletAccess(response.GetBnpl(), response.GetOrderPreparationOnly(), response.GetAggregateVersion())
	if err != nil {
		return merchant.OutletRef{}, fmt.Errorf("%s: %w", op, err)
	}

	// Contradictory combinations fail closed: a non-active outlet must not
	// authorize new checkout or terminal setup.
	if status != merchant.OperationalStatusActive &&
		(bnpl.NewCheckoutAllowed || bnpl.TerminalSetupAllowed) {
		return merchant.OutletRef{}, fmt.Errorf(
			"%s: allow predicates with non-active outlet status %q: %w",
			op,
			status,
			merchant.ErrBlocked,
		)
	}

	return merchant.OutletRef{
		OutletID:             outletID,
		MerchantID:           merchantID,
		DisplayName:          displayName,
		Status:               status,
		Bnpl:                 bnpl,
		AggregateVersion:     response.GetAggregateVersion(),
		Presences:            presences,
		OrderPreparationOnly: response.GetOrderPreparationOnly(),
	}, nil
}

func toListOutletsResult(
	response *referencev1.ListMerchantOutletsResponse,
	expectedMerchantID model.ExternalMerchantID,
) (merchant.ListOutletsResult, error) {
	const op = "grpc.toListOutletsResult"

	if response == nil {
		return merchant.ListOutletsResult{}, fmt.Errorf("%s: empty response: %w", op, merchant.ErrBlocked)
	}

	outlets := make([]merchant.OutletRef, 0, len(response.GetOutlets()))
	for _, item := range response.GetOutlets() {
		ref, err := toOutletRef(item, expectedMerchantID, model.ExternalOutletID{})
		if err != nil {
			return merchant.ListOutletsResult{}, fmt.Errorf("%s: %w", op, err)
		}

		outlets = append(outlets, ref)
	}

	return merchant.ListOutletsResult{
		Outlets:       outlets,
		NextPageToken: response.GetNextPageToken(),
	}, nil
}

func mapOperationalStatus(status referencev1.OperationalStatus) (merchant.OperationalStatus, error) {
	const op = "grpc.mapOperationalStatus"

	switch status {
	case referencev1.OperationalStatus_OPERATIONAL_STATUS_INACTIVE:
		return merchant.OperationalStatusInactive, nil

	case referencev1.OperationalStatus_OPERATIONAL_STATUS_ACTIVE:
		return merchant.OperationalStatusActive, nil

	case referencev1.OperationalStatus_OPERATIONAL_STATUS_SUSPENDED:
		return merchant.OperationalStatusSuspended, nil

	case referencev1.OperationalStatus_OPERATIONAL_STATUS_CLOSED:
		return merchant.OperationalStatusClosed, nil

	case referencev1.OperationalStatus_OPERATIONAL_STATUS_UNSPECIFIED:
		return "", fmt.Errorf("%s: unspecified status: %w", op, merchant.ErrBlocked)

	default:
		return "", fmt.Errorf("%s: unknown status: %w", op, merchant.ErrBlocked)
	}
}

func mapOutletPresences(values []referencev1.OutletPresence) ([]model.OutletPresence, error) {
	const op = "grpc.mapOutletPresences"

	if len(values) == 0 {
		return nil, fmt.Errorf("%s: at least one presence required: %w", op, merchant.ErrBlocked)
	}

	presences := make([]model.OutletPresence, 0, len(values))
	seen := make(map[model.OutletPresence]struct{}, len(values))
	for _, value := range values {
		var presence model.OutletPresence
		switch value {
		case referencev1.OutletPresence_OUTLET_PRESENCE_PHYSICAL:
			presence = model.OutletPresencePhysical

		case referencev1.OutletPresence_OUTLET_PRESENCE_VIRTUAL:
			presence = model.OutletPresenceVirtual

		case referencev1.OutletPresence_OUTLET_PRESENCE_UNSPECIFIED:
			return nil, fmt.Errorf("%s: unspecified presence: %w", op, merchant.ErrBlocked)

		default:
			return nil, fmt.Errorf("%s: unknown presence: %w", op, merchant.ErrBlocked)
		}

		if _, ok := seen[presence]; ok {
			return nil, fmt.Errorf("%s: duplicate presence: %w", op, merchant.ErrBlocked)
		}

		seen[presence] = struct{}{}
		presences = append(presences, presence)
	}

	return presences, nil
}

func mapBnplOutletAccess(
	access *referencev1.BnplOutletAccess,
	orderPreparationOnly bool,
	outletAggregateVersion int64,
) (merchant.BnplOutletAccess, error) {
	const op = "grpc.mapBnplOutletAccess"

	// Fail closed: missing bnpl message never grants admission.
	if access == nil {
		return merchant.BnplOutletAccess{}, fmt.Errorf("%s: bnpl access required: %w", op, merchant.ErrBlocked)
	}

	versions := access.GetVersions()
	if versions == nil {
		return merchant.BnplOutletAccess{}, fmt.Errorf("%s: bnpl versions required: %w", op, merchant.ErrBlocked)
	}

	if versions.GetMerchantAggregateVersion() <= 0 ||
		versions.GetOutletAggregateVersion() <= 0 {
		return merchant.BnplOutletAccess{}, fmt.Errorf("%s: merchant and outlet versions required: %w", op, merchant.ErrBlocked)
	}

	if versions.GetOutletAggregateVersion() != outletAggregateVersion {
		return merchant.BnplOutletAccess{}, fmt.Errorf("%s: outlet version mismatch: %w", op, merchant.ErrBlocked)
	}

	// Zero participation version means no BNPL participation — both predicates must be false.
	participationVersion := versions.GetParticipationAggregateVersion()
	if participationVersion < 0 {
		return merchant.BnplOutletAccess{}, fmt.Errorf("%s: invalid participation version: %w", op, merchant.ErrBlocked)
	}

	terminalSetup := access.GetTerminalSetupAllowed()
	newCheckout := access.GetNewCheckoutAllowed()

	if participationVersion == 0 && (terminalSetup || newCheckout) {
		return merchant.BnplOutletAccess{}, fmt.Errorf("%s: allow without participation: %w", op, merchant.ErrBlocked)
	}

	if orderPreparationOnly && (terminalSetup || newCheckout) {
		return merchant.BnplOutletAccess{}, fmt.Errorf("%s: allow with order_preparation_only: %w", op, merchant.ErrBlocked)
	}

	blockers := append([]string(nil), access.GetBlockers()...)
	for _, blocker := range blockers {
		if blocker == "" {
			return merchant.BnplOutletAccess{}, fmt.Errorf("%s: empty blocker: %w", op, merchant.ErrBlocked)
		}
	}

	return merchant.BnplOutletAccess{
		TerminalSetupAllowed: terminalSetup,
		NewCheckoutAllowed:   newCheckout,
		Blockers:             blockers,
		Versions: merchant.BnplAccessVersions{
			MerchantAggregateVersion:      versions.GetMerchantAggregateVersion(),
			OutletAggregateVersion:        versions.GetOutletAggregateVersion(),
			ParticipationAggregateVersion: participationVersion,
		},
	}, nil
}

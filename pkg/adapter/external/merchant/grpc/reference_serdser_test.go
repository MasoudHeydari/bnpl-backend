package grpc

import (
	"errors"
	"testing"

	referencev1 "github.com/parstis/bnpl-backend/gen/proto/merchant/reference/v1"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestMapBnplOutletAccessFailClosed(t *testing.T) {
	t.Parallel()

	merchantID := mustExternalMerchantID(t, "c4f139c9-8a44-42dd-9aad-6a0f60200b6d")
	outletID := mustExternalOutletID(t, "2b4326be-ab7c-4082-82ed-667820e78698")
	_ = merchantID
	_ = outletID

	tests := []struct {
		name                 string
		access               *referencev1.BnplOutletAccess
		orderPreparationOnly bool
		outletVersion        int64
	}{
		{name: "nil_access", outletVersion: 9},
		{
			name:          "nil_versions",
			access:        &referencev1.BnplOutletAccess{TerminalSetupAllowed: true},
			outletVersion: 9,
		},
		{
			name: "zero_merchant_version",
			access: &referencev1.BnplOutletAccess{
				Versions: &referencev1.BnplAccessVersions{
					MerchantAggregateVersion:      0,
					OutletAggregateVersion:        9,
					ParticipationAggregateVersion: 1,
				},
			},
			outletVersion: 9,
		},
		{
			name: "outlet_version_mismatch",
			access: &referencev1.BnplOutletAccess{
				Versions: &referencev1.BnplAccessVersions{
					MerchantAggregateVersion:      8,
					OutletAggregateVersion:        8,
					ParticipationAggregateVersion: 1,
				},
			},
			outletVersion: 9,
		},
		{
			name: "allow_without_participation",
			access: &referencev1.BnplOutletAccess{
				TerminalSetupAllowed: true,
				Versions: &referencev1.BnplAccessVersions{
					MerchantAggregateVersion:      8,
					OutletAggregateVersion:        9,
					ParticipationAggregateVersion: 0,
				},
			},
			outletVersion: 9,
		},
		{
			name: "allow_with_order_preparation_only",
			access: &referencev1.BnplOutletAccess{
				NewCheckoutAllowed: true,
				Versions: &referencev1.BnplAccessVersions{
					MerchantAggregateVersion:      8,
					OutletAggregateVersion:        9,
					ParticipationAggregateVersion: 1,
				},
			},
			orderPreparationOnly: true,
			outletVersion:        9,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := mapBnplOutletAccess(tc.access, tc.orderPreparationOnly, tc.outletVersion)
			if !errors.Is(err, merchant.ErrBlocked) {
				t.Fatalf("expected ErrBlocked, got %v", err)
			}
		})
	}
}

func TestToOutletRefHappyPath(t *testing.T) {
	t.Parallel()

	merchantID := mustExternalMerchantID(t, "c4f139c9-8a44-42dd-9aad-6a0f60200b6d")
	outletID := mustExternalOutletID(t, "2b4326be-ab7c-4082-82ed-667820e78698")

	ref, err := toOutletRef(&referencev1.OutletReference{
		OutletId:    outletID.String(),
		MerchantId:  merchantID.String(),
		DisplayName: "شعبه نمونه",
		Status:      referencev1.OperationalStatus_OPERATIONAL_STATUS_ACTIVE,
		Bnpl: &referencev1.BnplOutletAccess{
			TerminalSetupAllowed: true,
			NewCheckoutAllowed:   true,
			Blockers:             nil,
			Versions: &referencev1.BnplAccessVersions{
				MerchantAggregateVersion:      8,
				OutletAggregateVersion:        9,
				ParticipationAggregateVersion: 9,
			},
		},
		AggregateVersion:     9,
		Presences:            []referencev1.OutletPresence{referencev1.OutletPresence_OUTLET_PRESENCE_PHYSICAL},
		OrderPreparationOnly: false,
	}, merchantID, outletID)
	if err != nil {
		t.Fatalf("toOutletRef: %v", err)
	}

	if !ref.Bnpl.NewCheckoutAllowed || !ref.Bnpl.TerminalSetupAllowed {
		t.Fatalf("expected admission allowed, got %+v", ref.Bnpl)
	}
}

func TestToOutletRef_RejectsAllowWithSuspendedStatus(t *testing.T) {
	t.Parallel()

	merchantID := mustExternalMerchantID(t, "c4f139c9-8a44-42dd-9aad-6a0f60200b6d")
	outletID := mustExternalOutletID(t, "2b4326be-ab7c-4082-82ed-667820e78698")

	_, err := toOutletRef(&referencev1.OutletReference{
		OutletId:    outletID.String(),
		MerchantId:  merchantID.String(),
		DisplayName: "suspended outlet",
		Status:      referencev1.OperationalStatus_OPERATIONAL_STATUS_SUSPENDED,
		Bnpl: &referencev1.BnplOutletAccess{
			NewCheckoutAllowed: true,
			Versions: &referencev1.BnplAccessVersions{
				MerchantAggregateVersion:      8,
				OutletAggregateVersion:        9,
				ParticipationAggregateVersion: 1,
			},
		},
		AggregateVersion: 9,
		Presences:        []referencev1.OutletPresence{referencev1.OutletPresence_OUTLET_PRESENCE_PHYSICAL},
	}, merchantID, outletID)
	if !errors.Is(err, merchant.ErrBlocked) {
		t.Fatalf("expected ErrBlocked, got %v", err)
	}
}

func mustExternalMerchantID(t *testing.T, value string) model.ExternalMerchantID {
	t.Helper()

	id, err := model.ParseExternalMerchantID(value)
	if err != nil {
		t.Fatal(err)
	}

	return id
}

func mustExternalOutletID(t *testing.T, value string) model.ExternalOutletID {
	t.Helper()

	id, err := model.ParseExternalOutletID(value)
	if err != nil {
		t.Fatal(err)
	}

	return id
}

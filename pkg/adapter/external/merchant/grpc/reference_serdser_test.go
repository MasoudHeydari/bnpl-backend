package grpc

import (
	"errors"
	"testing"

	referencev1 "github.com/parstis/bnpl-backend/gen/proto/merchant/reference/v1"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestMapReferenceVersions(t *testing.T) {
	t.Parallel()

	t.Run("missing bnpl tuple still yields outlet dimension", func(t *testing.T) {
		t.Parallel()

		versions, err := mapReferenceVersions(nil, 9)
		if err != nil {
			t.Fatalf("mapReferenceVersions: %v", err)
		}

		if versions.OutletAggregateVersion != 9 || versions.MerchantAggregateVersion != 0 {
			t.Fatalf("unexpected versions %+v", versions)
		}
	})

	t.Run("participation version and allow predicates are ignored", func(t *testing.T) {
		t.Parallel()

		versions, err := mapReferenceVersions(&referencev1.BnplAccessVersions{
			MerchantAggregateVersion:      8,
			OutletAggregateVersion:        9,
			ParticipationAggregateVersion: 77,
		}, 9)
		if err != nil {
			t.Fatalf("mapReferenceVersions: %v", err)
		}

		if versions.MerchantAggregateVersion != 8 || versions.OutletAggregateVersion != 9 {
			t.Fatalf("unexpected versions %+v", versions)
		}
	})

	t.Run("outlet version mismatch fails closed", func(t *testing.T) {
		t.Parallel()

		_, err := mapReferenceVersions(&referencev1.BnplAccessVersions{
			MerchantAggregateVersion: 8,
			OutletAggregateVersion:   8,
		}, 9)
		if !errors.Is(err, merchant.ErrBlocked) {
			t.Fatalf("expected ErrBlocked, got %v", err)
		}
	})

	t.Run("negative merchant version fails closed", func(t *testing.T) {
		t.Parallel()

		_, err := mapReferenceVersions(&referencev1.BnplAccessVersions{
			MerchantAggregateVersion: -1,
			OutletAggregateVersion:   9,
		}, 9)
		if !errors.Is(err, merchant.ErrBlocked) {
			t.Fatalf("expected ErrBlocked, got %v", err)
		}
	})
}

func TestToOutletRefMapsCommercialFactsWithoutBnplAccess(t *testing.T) {
	t.Parallel()

	merchantID := mustExternalMerchantID(t, "c4f139c9-8a44-42dd-9aad-6a0f60200b6d")
	outletID := mustExternalOutletID(t, "2b4326be-ab7c-4082-82ed-667820e78698")

	ref, err := toOutletRef(&referencev1.OutletReference{
		OutletId:             outletID.String(),
		MerchantId:           merchantID.String(),
		DisplayName:          "شعبه نمونه",
		Status:               referencev1.OperationalStatus_OPERATIONAL_STATUS_ACTIVE,
		AggregateVersion:     9,
		Presences:            []referencev1.OutletPresence{referencev1.OutletPresence_OUTLET_PRESENCE_PHYSICAL},
		OrderPreparationOnly: false,
	}, merchantID, outletID)
	if err != nil {
		t.Fatalf("toOutletRef: %v", err)
	}

	if !ref.ValidVersions() || ref.Status != merchant.OperationalStatusActive {
		t.Fatalf("expected coherent active reference, got %+v", ref)
	}
}

func TestToOutletRefIgnoresMerchantAllowFlags(t *testing.T) {
	t.Parallel()

	merchantID := mustExternalMerchantID(t, "c4f139c9-8a44-42dd-9aad-6a0f60200b6d")
	outletID := mustExternalOutletID(t, "2b4326be-ab7c-4082-82ed-667820e78698")

	ref, err := toOutletRef(&referencev1.OutletReference{
		OutletId:    outletID.String(),
		MerchantId:  merchantID.String(),
		DisplayName: "suspended outlet",
		Status:      referencev1.OperationalStatus_OPERATIONAL_STATUS_SUSPENDED,
		Bnpl: &referencev1.BnplOutletAccess{
			NewCheckoutAllowed:   true,
			TerminalSetupAllowed: true,
			Versions: &referencev1.BnplAccessVersions{
				MerchantAggregateVersion: 8,
				OutletAggregateVersion:   9,
			},
		},
		AggregateVersion: 9,
		Presences:        []referencev1.OutletPresence{referencev1.OutletPresence_OUTLET_PRESENCE_PHYSICAL},
	}, merchantID, outletID)
	if err != nil {
		t.Fatalf("toOutletRef: %v", err)
	}

	if ref.Status != merchant.OperationalStatusSuspended || ref.Versions.MerchantAggregateVersion != 8 {
		t.Fatalf("unexpected reference %+v", ref)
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

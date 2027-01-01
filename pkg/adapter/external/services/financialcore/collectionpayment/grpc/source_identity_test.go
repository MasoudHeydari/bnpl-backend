package grpc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	pb "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/parstis/bnpl-backend/pkg/core/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestWirePlanSeparatesRootItemAndEconomicDebt(t *testing.T) {
	t.Parallel()

	installment := model.InstallmentID(uuid.New())
	merchant := model.ExternalMerchantID(uuid.New())
	entitlement := model.ExternalMerchantEntitlementID(uuid.New())
	share := uuid.New()
	item := collectionpayment.Item{
		ID:                    collectionpayment.ItemIDForInstallment(installment),
		InstallmentID:         installment,
		ContractID:            model.ContractID(uuid.New()),
		CreditAccountID:       model.CreditAccountID(uuid.New()),
		CreditKind:            model.PayInInstallmentsCreditKind,
		MerchantID:            merchant,
		MerchantEntitlementID: entitlement,
		FundingShares: []collectionpayment.FundingShare{{
			ID:                      share,
			Model:                   collectionpayment.FundingPlatform,
			Funder:                  collectionpayment.Party{Type: "platform"},
			FinancialRelationshipID: "test-financial-relationship",
		}},
		Components: []collectionpayment.Component{{
			ID:   uuid.New(),
			Kind: collectionpayment.PrincipalComponent,
			Assessment: collectionpayment.Assessment{
				SourceType:      "bnpl_installment",
				SourceID:        installment.String(),
				SourceVersion:   1,
				PolicyReference: "test-assessment",
				PolicyVersion:   "v1",
				AssessedAt:      time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC),
			},
			GrossMinor: 1000,
			NetMinor:   1000,
			Allocations: []collectionpayment.Allocation{{
				ID:                   uuid.New(),
				Purpose:              collectionpayment.ReceivableRecoveryPurpose,
				BeneficiaryType:      "merchant",
				BeneficiaryID:        merchant.String(),
				AmountMinor:          1000,
				RuleReference:        "test-distribution-rule",
				RuleVersion:          "v1",
				EntitlementReference: entitlement.String(),
				RecognitionReference: uuid.NewString(),
				FundingShareID:       &share,
			}},
		}},
	}
	first := collectionpayment.Plan{
		ID:                 uuid.New(),
		CustomerID:         model.CustomerID(uuid.New()),
		ExternalCustomerID: model.ExternalCustomerID(uuid.New()),
		Currency:           model.IRRCurrency,
		TotalMinor:         1000,
		Description:        "repayment",
		Items:              []collectionpayment.Item{item},
	}
	oldWire, err := WirePlan(first, "first-root")
	require.NoError(t, err)
	expected, err := ExpectedSnapshotFingerprint(first)
	require.NoError(t, err)
	now := time.Now().UTC()
	snapshot := &pb.CollectionPaymentSnapshot{CollectionPaymentId: uuid.NewString(), Source: oldWire.Source, Items: oldWire.Items, PaymentAmount: oldWire.PaymentAmount, Description: oldWire.Description, PayerCustomerId: oldWire.PayerCustomerId, ObligorCustomerId: oldWire.ObligorCustomerId, Revision: 1, AcceptedAt: timestamppb.New(now), ExpiresAt: timestamppb.New(now.Add(10 * time.Minute))}
	proof, err := snapshotEvidence(snapshot)
	require.NoError(t, err)
	require.Equal(t, expected, proof.Fingerprint)
	for _, change := range []func(*pb.CollectionPaymentSnapshot){
		func(s *pb.CollectionPaymentSnapshot) { s.PaymentAmount.AmountMinor++ },
		func(s *pb.CollectionPaymentSnapshot) { s.Items[0].Components[0].Assessment.PolicyVersion = "different" },
		func(s *pb.CollectionPaymentSnapshot) {
			s.Items[0].Components[0].Allocations[0].DistributionRuleReference = "changed"
		},
		func(s *pb.CollectionPaymentSnapshot) { s.Items[0].FundingShares[0].FinancialRelationshipId = "changed" },
		func(s *pb.CollectionPaymentSnapshot) { s.PayerCustomerId = uuid.NewString() },
	} {
		mismatch := proto.Clone(snapshot).(*pb.CollectionPaymentSnapshot)
		change(mismatch)
		proof, err := snapshotEvidence(mismatch)
		require.NoError(t, err)
		require.NotEqual(t, expected, proof.Fingerprint)
	}

	// A new snapshot root must preserve all unchanged economic identities.
	// A different installment owns independent component and allocation IDs.
	next := first
	next.ID = uuid.New()
	nextItem := item
	nextItem.ID = collectionpayment.ItemIDForInstallment(nextItem.InstallmentID)
	second := item
	second.InstallmentID = model.InstallmentID(uuid.New())
	second.ID = collectionpayment.ItemIDForInstallment(second.InstallmentID)
	second.FundingShares = append([]collectionpayment.FundingShare(nil), item.FundingShares...)
	secondShare := uuid.New()
	second.FundingShares[0].ID = secondShare
	second.Components = append([]collectionpayment.Component(nil), item.Components...)
	second.Components[0].ID = uuid.New()
	second.Components[0].Assessment.SourceID = second.InstallmentID.String()
	second.Components[0].Allocations = append([]collectionpayment.Allocation(nil), item.Components[0].Allocations...)
	second.Components[0].Allocations[0].ID = uuid.New()
	second.Components[0].Allocations[0].FundingShareID = &secondShare
	next.Items = []collectionpayment.Item{nextItem, second}
	next.TotalMinor = 2000
	nextWire, err := WirePlan(next, "next-root")
	require.NoError(t, err)

	require.Equal(t, "bnpl_repayment_batch", oldWire.Source.Type)
	require.Equal(t, first.ID.String(), oldWire.Source.Id)
	require.Equal(t, next.ID.String(), nextWire.Source.Id)
	require.Equal(t, oldWire.Items[0].ItemId, nextWire.Items[0].ItemId)
	require.Equal(t, "bnpl_installment", oldWire.Items[0].Source.Type)
	require.Equal(t, installment.String(), oldWire.Items[0].Source.Id)
	require.True(t, proto.Equal(oldWire.Items[0].Source, nextWire.Items[0].Source))
	require.True(t, proto.Equal(oldWire.Items[0].Components[0], nextWire.Items[0].Components[0]))
	require.Equal(t, first.ExternalCustomerID.String(), nextWire.ObligorCustomerId)
	require.Equal(t, second.InstallmentID.String(), nextWire.Items[1].Source.Id)
	require.EqualValues(t, 2000, nextWire.PaymentAmount.AmountMinor)
}

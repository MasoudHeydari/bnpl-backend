//go:build development

// Package fakerules selects local scenarios using the real Financial Core RPC descriptors.
package fakerules

import (
	"context"

	"google.golang.org/protobuf/proto"

	obligationv1 "github.com/parstis/bnpl-backend/gen/proto/financial/collectionobligation/v1"
	collectionv1 "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	entitlementv1 "github.com/parstis/bnpl-backend/gen/proto/financial/merchantentitlement/v1"
	settlementv1 "github.com/parstis/bnpl-backend/gen/proto/financial/merchantsettlement/v1"
	paymentv1 "github.com/parstis/bnpl-backend/gen/proto/financial/payment/v1"
	payoutdestinationv1 "github.com/parstis/bnpl-backend/gen/proto/parstis/financial/payoutdestination/v1"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/fakereply"
)

// Load validates the fixture against all Financial Core services used by BNPL.
// It does not instantiate a client, connect to a service, or affect fake state.
func Load(path string) (*fakereply.Conn, error) {
	outcomes := map[string][]string{
		paymentv1.CheckoutPaymentService_CreateCheckoutPayment_FullMethodName:               {"pending", "processing", "succeeded", "failed", "expired", "canceled", "lost_response"},
		paymentv1.CheckoutPaymentService_GetPaymentStatus_FullMethodName:                    {"state"},
		obligationv1.CollectionObligationService_PrepareCollectionObligation_FullMethodName: {"state"},
		entitlementv1.MerchantEntitlementService_RecordMerchantEntitlement_FullMethodName:   {"state"},
		entitlementv1.MerchantEntitlementService_ReverseMerchantEntitlement_FullMethodName:  {},
		collectionv1.CollectionPaymentService_PrepareCollectionPayment_FullMethodName:       {"state"},
		collectionv1.CollectionPaymentService_StartCollectionPayment_FullMethodName:         {"requires_customer_action", "accounting_pending", "succeeded", "failed", "expired", "lost_response"},
		collectionv1.CollectionPaymentService_GetCollectionPayment_FullMethodName:           {"state"},
		settlementv1.MerchantSettlementService_ExecuteMerchantSettlement_FullMethodName:     {"accepted", "succeeded", "failed", "canceled"},
		settlementv1.MerchantSettlementService_GetMerchantSettlement_FullMethodName:         {"state"},
		settlementv1.MerchantSettlementService_AdjustMerchantSettlement_FullMethodName:      {"accepted", "succeeded", "failed", "canceled"},
	}

	return fakereply.LoadWithSimulation(path, outcomes,
		paymentv1.File_financial_payment_v1_checkout_payment_proto.Services().ByName("CheckoutPaymentService"),
		payoutdestinationv1.File_parstis_financial_payoutdestination_v1_merchant_settlement_readiness_proto.Services().ByName("MerchantSettlementReadinessService"),
		obligationv1.File_financial_collectionobligation_v1_collection_obligation_proto.Services().ByName("CollectionObligationService"),
		entitlementv1.File_financial_merchantentitlement_v1_merchant_entitlement_proto.Services().ByName("MerchantEntitlementService"),
		collectionv1.File_financial_collectionpayment_v1_collection_payment_proto.Services().ByName("CollectionPaymentService"),
		settlementv1.File_financial_merchantsettlement_v1_merchant_settlement_proto.Services().ByName("MerchantSettlementService"),
	)
}

// Select returns the matched state-machine outcome or typed RPC error. With no
// fixture, programmatic test constructors retain their original fallback.
func Select(ctx context.Context, rules *fakereply.Conn, method string, request proto.Message, fallback string) (string, error) {
	if rules == nil {
		return fallback, nil
	}

	return rules.Simulate(ctx, method, request)
}

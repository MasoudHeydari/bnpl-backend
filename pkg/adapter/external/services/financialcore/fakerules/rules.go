//go:build development

// Package fakerules selects local scenarios using the real Financial Core RPC descriptors.
package fakerules

import (
	"context"

	"google.golang.org/protobuf/proto"

	businesssettlementv1 "github.com/parstis/bnpl-backend/gen/proto/financial/businesssettlement/v1"
	obligationv1 "github.com/parstis/bnpl-backend/gen/proto/financial/collectionobligation/v1"
	collectionv1 "github.com/parstis/bnpl-backend/gen/proto/financial/collectionpayment/v1"
	financingcancellationv1 "github.com/parstis/bnpl-backend/gen/proto/financial/financingcancellation/v1"
	entitlementv1 "github.com/parstis/bnpl-backend/gen/proto/financial/merchantentitlement/v1"
	settlementv1 "github.com/parstis/bnpl-backend/gen/proto/financial/merchantsettlement/v1"
	paymentv1 "github.com/parstis/bnpl-backend/gen/proto/financial/payment/v1"
	payoutdestinationv1 "github.com/parstis/bnpl-backend/gen/proto/financial/payoutdestination/v1"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/fakereply"
)

// Load validates the fixture against all Financial Core services used by BNPL.
// It does not instantiate a client, connect to a service, or affect fake state.
func Load(path string) (*fakereply.Conn, error) {
	outcomes := map[string][]string{
		businesssettlementv1.BusinessSettlementService_ActivateNewPosition_FullMethodName:                  {"state"},
		businesssettlementv1.BusinessSettlementService_RequestSettlement_FullMethodName:                    {"requested", "processing", "unknown", "succeeded", "failed", "cancelled", "lost_response"},
		businesssettlementv1.BusinessSettlementService_RequestApprovedSettlement_FullMethodName:            {},
		businesssettlementv1.SettlementPositionLookupService_LookupSettlementPosition_FullMethodName:       {"state"},
		businesssettlementv1.SettlementPayoutStatusService_GetSettlementPayoutStatus_FullMethodName:        {"state"},
		paymentv1.CheckoutPaymentService_CreateCheckoutPayment_FullMethodName:                              {"pending", "processing", "succeeded", "failed", "expired", "canceled", "lost_response"},
		paymentv1.CheckoutPaymentService_GetPaymentStatus_FullMethodName:                                   {"state"},
		paymentv1.CheckoutPaymentService_AdmitSepRetry_FullMethodName:                                      {"state", "lost_response"},
		paymentv1.CheckoutPaymentService_CreateSepReplacementCheckout_FullMethodName:                       {"state", "lost_response"},
		collectionv1.CollectionPaymentService_ReleaseUnstartedCollectionPayment_FullMethodName:             {"state", "lost_response"},
		collectionv1.CollectionPaymentService_AdmitCollectionSepRetry_FullMethodName:                       {"state", "lost_response"},
		collectionv1.CollectionPaymentService_StartCollectionSepReplacement_FullMethodName:                 {"state", "lost_response"},
		financingcancellationv1.FinancingCancellationService_ApplyFinancingCancellation_FullMethodName:     {},
		financingcancellationv1.FinancingCancellationService_GetFinancingCancellationStatus_FullMethodName: {},
		obligationv1.CollectionObligationService_PrepareCollectionObligation_FullMethodName:                {"state"},
		entitlementv1.MerchantEntitlementService_RecordMerchantEntitlement_FullMethodName:                  {"state"},
		entitlementv1.MerchantEntitlementService_ReverseMerchantEntitlement_FullMethodName:                 {},
		collectionv1.CollectionPaymentService_PrepareCollectionPayment_FullMethodName:                      {"state"},
		collectionv1.CollectionPaymentService_StartCollectionPayment_FullMethodName:                        {"requires_customer_action", "accounting_pending", "succeeded", "failed", "expired", "lost_response"},
		collectionv1.CollectionPaymentService_GetCollectionPayment_FullMethodName:                          {"state"},
		settlementv1.MerchantSettlementService_ExecuteMerchantSettlement_FullMethodName:                    {"accepted", "succeeded", "failed", "canceled"},
		settlementv1.MerchantSettlementService_GetMerchantSettlement_FullMethodName:                        {"state"},
		settlementv1.MerchantSettlementService_AdjustMerchantSettlement_FullMethodName:                     {"accepted", "succeeded", "failed", "canceled"},
	}

	return fakereply.LoadWithSimulation(path, outcomes,
		paymentv1.File_financial_payment_v1_checkout_payment_proto.Services().ByName("CheckoutPaymentService"),
		payoutdestinationv1.File_financial_payoutdestination_v1_merchant_settlement_readiness_proto.Services().ByName("MerchantSettlementReadinessService"),
		businesssettlementv1.File_financial_businesssettlement_v1_business_settlement_proto.Services().ByName("BusinessSettlementService"),
		businesssettlementv1.File_financial_businesssettlement_v1_settlement_position_lookup_proto.Services().ByName("SettlementPositionLookupService"),
		businesssettlementv1.File_financial_businesssettlement_v1_settlement_payout_status_proto.Services().ByName("SettlementPayoutStatusService"),
		obligationv1.File_financial_collectionobligation_v1_collection_obligation_proto.Services().ByName("CollectionObligationService"),
		entitlementv1.File_financial_merchantentitlement_v1_merchant_entitlement_proto.Services().ByName("MerchantEntitlementService"),
		collectionv1.File_financial_collectionpayment_v1_collection_payment_proto.Services().ByName("CollectionPaymentService"),
		financingcancellationv1.File_financial_financingcancellation_v1_financing_cancellation_proto.Services().ByName("FinancingCancellationService"),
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

package merchantsettlementrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// AdminCommissionSchema is a schema-only admin merchant commission payload.
type AdminCommissionSchema adminCommissionResponse

// AdminCommissionSuccessSchema is a schema-only success envelope for the admin merchant commission.
type AdminCommissionSuccessSchema struct {
	Data AdminCommissionSchema           `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// MerchantCommissionSchema is a schema-only merchant-facing commission payload.
type MerchantCommissionSchema merchantCommissionResponse

// MerchantCommissionSuccessSchema is a schema-only success envelope for the merchant commission.
type MerchantCommissionSuccessSchema struct {
	Data MerchantCommissionSchema        `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// AdminSettlementPlanSchema is a schema-only admin settlement plan payload with installments.
type AdminSettlementPlanSchema adminSettlementPlanResponse

// AdminSettlementPlanSuccessSchema is a schema-only success envelope for the admin settlement plan.
type AdminSettlementPlanSuccessSchema struct {
	Data AdminSettlementPlanSchema       `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// MerchantSettlementPlanSchema is a schema-only merchant-facing settlement plan payload with installments.
type MerchantSettlementPlanSchema merchantSettlementPlanResponse

// MerchantSettlementPlanSuccessSchema is a schema-only success envelope for the merchant settlement plan.
type MerchantSettlementPlanSuccessSchema struct {
	Data MerchantSettlementPlanSchema    `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

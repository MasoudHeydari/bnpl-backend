package businesspartnerrs

import "github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"

// ListSuccessSchema documents the membership list success envelope.
type ListSuccessSchema struct {
	Data listResponse                    `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// CommandSuccessSchema documents the membership command success envelope.
type CommandSuccessSchema struct {
	Data commandResponse                 `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// EligibilitySuccessSchema documents the eligibility approval success envelope.
type EligibilitySuccessSchema struct {
	Data eligibilityResponse             `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// PartnerSuccessSchema documents the business partner read success envelope.
type PartnerSuccessSchema struct {
	Data partnerResponse                 `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// PartnerCreateSuccessSchema documents the business partner create success envelope.
type PartnerCreateSuccessSchema struct {
	Data createPartnerResponse           `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

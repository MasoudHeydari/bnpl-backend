package checkoutsessionrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// CreatePartnerRequestSchema is a schema-only representation of the external
// partner create body. It matches createPartnerRequest JSON exactly and contains
// no business logic.
type CreatePartnerRequestSchema createPartnerRequest

// PartnerCreateResponseSchema is a schema-only representation of the partner
// create response data.
type PartnerCreateResponseSchema partnerCreateResponse

// PartnerCreateSuccessSchema is a schema-only success envelope for partner create.
type PartnerCreateSuccessSchema struct {
	Data PartnerCreateResponseSchema     `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// SelectCreditKindRequestSchema is a schema-only Partner credit-kind body.
type SelectCreditKindRequestSchema selectCreditKindRequest

// SelectCreditKindResponseSchema is a schema-only Partner credit-kind response.
type SelectCreditKindResponseSchema selectCreditKindResponse

// SelectCreditKindSuccessSchema is a schema-only success envelope for SelectCreditKind.
type SelectCreditKindSuccessSchema struct {
	Data SelectCreditKindResponseSchema  `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// StatusResponseSchema is a schema-only representation of merchant-safe checkout state.
type StatusResponseSchema statusResponse

// StatusSuccessSchema is a schema-only success envelope for merchant status polling.
type StatusSuccessSchema struct {
	Data StatusResponseSchema            `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// VerifyByMerchantRequestSchema is a schema-only merchant Verify request body.
type VerifyByMerchantRequestSchema verifyByMerchantRequest

// VerifyByMerchantResponseSchema is a schema-only merchant Verify response.
type VerifyByMerchantResponseSchema verifyByMerchantResponse

// VerifyByMerchantSuccessSchema is a schema-only success envelope for merchant Verify.
type VerifyByMerchantSuccessSchema struct {
	Data VerifyByMerchantResponseSchema  `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// ConfirmRequestSchema is a schema-only Confirm & Pay request body.
type ConfirmRequestSchema confirmRequest

// ConfirmContractSchema is a schema-only contract projection in Confirm responses.
type ConfirmContractSchema confirmContractResponse

// ConfirmResponseSchema is a schema-only Confirm & Pay response data.
type ConfirmResponseSchema confirmResponse

// ConfirmSuccessSchema is a schema-only success envelope for Confirm & Pay.
type ConfirmSuccessSchema struct {
	Data ConfirmResponseSchema           `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// ReturnResponseSchema is a schema-only customer browser-return projection.
type ReturnResponseSchema returnResponse

// ReturnSuccessSchema is a schema-only success envelope for the customer return projection.
type ReturnSuccessSchema struct {
	Data ReturnResponseSchema            `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// UpsertReturnDestinationRequestSchema is a schema-only return destination body.
type UpsertReturnDestinationRequestSchema upsertReturnDestinationRequest

// ReturnDestinationResponseSchema is a schema-only return destination response.
type ReturnDestinationResponseSchema returnDestinationResponse

// ReturnDestinationSuccessSchema is a schema-only success envelope for return destinations.
type ReturnDestinationSuccessSchema struct {
	Data ReturnDestinationResponseSchema `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// HostedExternalGetResponseSchema is a schema-only hosted external page projection.
type HostedExternalGetResponseSchema hostedExternalGetResponse

// HostedExternalConfirmRequestSchema is a schema-only hosted external confirm body.
type HostedExternalConfirmRequestSchema hostedExternalConfirmRequest

// HostedExternalConfirmResponseSchema is a schema-only hosted external confirm response.
type HostedExternalConfirmResponseSchema hostedExternalConfirmResponse

// HostedConfirmationStatusResponseSchema is a schema-only hosted confirmation-status projection.
type HostedConfirmationStatusResponseSchema hostedConfirmationStatusResponse

// HostedExternalOTPRequestSchema is a schema-only hosted OTP request body.
type HostedExternalOTPRequestSchema hostedExternalOTPRequest

// HostedExternalOTPResponseSchema is a schema-only hosted OTP response.
type HostedExternalOTPResponseSchema hostedExternalOTPResponse

// HostedExternalGetSuccessSchema is a schema-only success envelope for the hosted external GET.
type HostedExternalGetSuccessSchema struct {
	Data HostedExternalGetResponseSchema `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// HostedExternalConfirmSuccessSchema is a schema-only success envelope for the hosted external confirm.
type HostedExternalConfirmSuccessSchema struct {
	Data HostedExternalConfirmResponseSchema `json:"data"`
	Meta serdser.SuccessMetaNoPagination     `json:"meta"`
}

// HostedConfirmationStatusSuccessSchema is a schema-only success envelope for
// the hosted confirmation-status poll.
type HostedConfirmationStatusSuccessSchema struct {
	Data HostedConfirmationStatusResponseSchema `json:"data"`
	Meta serdser.SuccessMetaNoPagination        `json:"meta"`
}

// HostedExternalOTPSuccessSchema is a schema-only success envelope for hosted OTP issuance.
type HostedExternalOTPSuccessSchema struct {
	Data HostedExternalOTPResponseSchema `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

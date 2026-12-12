package merchantparticipationrs

import "github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"

// MerchantSuccessSchema documents the merchant request success envelope.
type MerchantSuccessSchema struct {
	Data merchantRequestResponse         `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// MerchantListSuccessSchema documents the merchant request list envelope.
//
// Data is the request array returned by SerKeyset. Meta.pagination carries
// keyset pagination state.
type MerchantListSuccessSchema struct {
	Data []merchantRequestResponse `json:"data"`
	Meta serdser.SuccessMeta       `json:"meta"`
}

// SubmitSuccessSchema documents the merchant submission envelope.
type SubmitSuccessSchema struct {
	Data merchantSubmitResponse          `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// AdminSuccessSchema documents the administrator request success envelope.
type AdminSuccessSchema struct {
	Data adminRequestResponse            `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// AdminListSuccessSchema documents the administrator request list envelope.
//
// Data is the request array returned by SerKeyset. Meta.pagination carries
// keyset pagination state.
type AdminListSuccessSchema struct {
	Data []adminRequestResponse `json:"data"`
	Meta serdser.SuccessMeta    `json:"meta"`
}

// AdminSubmitSuccessSchema documents the administrator proxy submission envelope.
type AdminSubmitSuccessSchema struct {
	Data adminSubmitResponse             `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// ReviewSuccessSchema documents the review command envelope.
type ReviewSuccessSchema struct {
	Data reviewResponse                  `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

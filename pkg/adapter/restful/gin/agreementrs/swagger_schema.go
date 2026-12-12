package agreementrs

import "github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"

// TemplateSuccessSchema documents the template success envelope.
type TemplateSuccessSchema struct {
	Data templateResponse                `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// TemplateListSuccessSchema documents the template list envelope.
type TemplateListSuccessSchema struct {
	Data []templateResponse              `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// TemplateDetailSuccessSchema documents the template with versions envelope.
type TemplateDetailSuccessSchema struct {
	Data templateDetailResponse          `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// VersionSuccessSchema documents the template version envelope.
type VersionSuccessSchema struct {
	Data versionResponse                 `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// ListSuccessSchema documents the agreement list envelope.
type ListSuccessSchema struct {
	Data []agreementResponse             `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// DetailSuccessSchema documents the agreement with acceptances envelope.
type DetailSuccessSchema struct {
	Data detailResponse                  `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// OutputSuccessSchema documents the agreement command result envelope.
type OutputSuccessSchema struct {
	Data outputResponse                  `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

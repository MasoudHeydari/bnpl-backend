package agreementrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type artifactInspectionSuccessSchema struct {
	Code    string                     `json:"code"`
	Message string                     `json:"message" i18n:"localized"`
	Data    artifactInspectionResponse `json:"data"`
}

// AuthoritySuccessSchema describes one immutable authority version. Private storage keys are not returned.
type AuthoritySuccessSchema struct {
	Data model.SigningAuthority          `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// AuthorityListSuccessSchema describes the party-level authority history.
type AuthorityListSuccessSchema struct {
	Data []model.SigningAuthority        `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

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

type masterIssueEnvelope struct {
	Data masterDocumentResponse          `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type masterListEnvelope struct {
	Data []masterDocumentResponse        `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type masterReceiptEnvelope struct {
	Data masterReceiptResponse           `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type pointAnnexDraftEnvelope struct {
	Data pointAnnexDraftResponse         `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

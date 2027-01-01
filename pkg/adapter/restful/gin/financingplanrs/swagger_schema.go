package financingplanrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// ListSuccessSchema documents the list success envelope.
type ListSuccessSchema struct {
	Data listResponse                    `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// PlanSuccessSchema documents the single plan success envelope.
type PlanSuccessSchema struct {
	Data planResponse                    `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// DetailSuccessSchema documents the plan-with-versions success envelope.
type DetailSuccessSchema struct {
	Data detailResponse                  `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// VersionSuccessSchema documents the single version success envelope.
type VersionSuccessSchema struct {
	Data versionResponse                 `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

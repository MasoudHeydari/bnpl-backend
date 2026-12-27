package merchanteligibilityrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// CatalogSuccessSchema documents the merchant financing catalog envelope.
type CatalogSuccessSchema struct {
	Data []catalogEntryResponse          `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// FinancingSuccessSchema documents the financing eligibility request envelope.
type FinancingSuccessSchema struct {
	Data financingRequestResponse        `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// ChannelListSuccessSchema documents the channel eligibility list envelope.
type ChannelListSuccessSchema struct {
	Data []channelCatalogEntryResponse   `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// ChannelSuccessSchema documents the channel eligibility request envelope.
type ChannelSuccessSchema struct {
	Data channelRequestResponse          `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// FinancingDecisionSuccessSchema documents the financing decision envelope.
type FinancingDecisionSuccessSchema struct {
	Data financingDecisionResponse       `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// ChannelDecisionSuccessSchema documents the channel decision envelope.
type ChannelDecisionSuccessSchema struct {
	Data channelDecisionResponse         `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

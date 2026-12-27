package creditallocationrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// ListGroupsSuccessSchema documents the ListGroups success envelope.
type ListGroupsSuccessSchema struct {
	Data []creditGroupResponse           `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// PutGroupSuccessSchema documents the PutGroup success envelope.
type PutGroupSuccessSchema struct {
	Data creditGroupResponse             `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// ListEligibilitySuccessSchema documents the ListEligibility success envelope.
type ListEligibilitySuccessSchema struct {
	Data []creditEligibilityEntryResponse `json:"data"`
	Meta serdser.SuccessMetaNoPagination  `json:"meta"`
}

// GetEligibilitySuccessSchema documents the GetEligibility success envelope.
type GetEligibilitySuccessSchema struct {
	Data eligibilityOutputResponse       `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// PutEligibilitySuccessSchema documents the PutEligibility success envelope.
type PutEligibilitySuccessSchema struct {
	Data []creditEligibilityEntryResponse `json:"data"`
	Meta serdser.SuccessMetaNoPagination  `json:"meta"`
}

// ImportEligibilitySuccessSchema documents the ImportEligibility success envelope.
type ImportEligibilitySuccessSchema struct {
	Data []creditEligibilityEntryResponse `json:"data"`
	Meta serdser.SuccessMetaNoPagination  `json:"meta"`
}

// ListRulesSuccessSchema documents the ListRules success envelope.
type ListRulesSuccessSchema struct {
	Data []creditAllocationRuleResponse  `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// PutRuleSuccessSchema documents the PutRule success envelope.
type PutRuleSuccessSchema struct {
	Data creditAllocationRuleResponse    `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

// ListRequestsSuccessSchema documents the ListRequests success envelope.
type ListRequestsSuccessSchema struct {
	Data []pendingRequestResponse        `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

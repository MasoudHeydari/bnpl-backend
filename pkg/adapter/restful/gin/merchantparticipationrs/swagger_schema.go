package merchantparticipationrs

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
)

// StatusSuccessSchema documents the read-only participation projection envelope.
type StatusSuccessSchema struct {
	Data statusOutputResponse            `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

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

type onboardingDraftEnvelope struct {
	Data onboardingDraftResponse         `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type developmentPointEnvelope struct {
	Data developmentPointResponse        `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type pointEligibilityEnvelope struct {
	Data pointEligibilityResponse        `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type pointActivationEnvelope struct {
	Data autoActivatePointOutputResponse `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type onboardingWizardStatusEnvelope struct {
	Data onboardingWizardStatusResponse  `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type pointLifecycleEnvelope struct {
	Data pointLifecycleResponse          `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type onboardingAdvanceEnvelope struct {
	Data onboardingAdvanceResponse       `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type adminOnboardingListEnvelope struct {
	Data []adminOnboardingListItemResponse `json:"data"`
	Meta serdser.SuccessMeta               `json:"meta"`
}

type adminOnboardingDetailEnvelope struct {
	Data adminOnboardingDetailResponse   `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type adminOnboardingReviewHistoryEnvelope struct {
	Data adminOnboardingReviewHistoryResponse `json:"data"`
	Meta serdser.SuccessMetaNoPagination      `json:"meta"`
}

type adminOnboardingReviewEnvelope struct {
	Data adminOnboardingApplicationReviewResponse `json:"data"`
	Meta serdser.SuccessMetaNoPagination          `json:"meta"`
}

type onboardingPlanSelectionEnvelope struct {
	Data onboardingPlanSelectionResponse `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type pointPlanLifecycleEnvelope struct {
	Data pointPlanLifecycleResponse      `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type onboardingSalesChannelsEnvelope struct {
	Data onboardingSalesChannelsResponse `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type pointGovernanceEnvelope struct {
	Data pointGovernanceResponse         `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type pointSuspensionReviewEnvelope struct {
	Data pointSuspensionReviewResponse   `json:"data"`
	Meta serdser.SuccessMetaNoPagination `json:"meta"`
}

type adminPointSuspensionReviewListEnvelope struct {
	Data []adminPointSuspensionReviewItemResponse `json:"data"`
	Meta serdser.SuccessMetaKeyset                `json:"meta"`
}

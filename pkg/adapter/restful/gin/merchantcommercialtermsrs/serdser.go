package merchantcommercialtermsrs

import (
	"fmt"
	"mime"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantcommercialtermsuc"
)

func merchantProfileParam(c *gin.Context) (model.MerchantProfileID, bool) {
	const op = "merchantcommercialtermsrs.merchantProfileParam"

	id, err := model.ParseMerchantProfileID(c.Param("merchant_profile_id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("%s: valid internal merchant profile id is required", op)))

		return model.MerchantProfileID{}, false
	}

	return id, true
}

func trustedAuth(c *gin.Context) (permission.AuthContext, bool) {
	const op = "merchantcommercialtermsrs.trustedAuth"

	auth, ok := permission.FromContext(c.Request.Context())
	if !ok || auth.SubjectID.IsZero() || auth.TenantID.IsZero() || auth.ContextID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: trusted authentication context is required", op)))

		return permission.AuthContext{}, false
	}

	return auth, true
}

const maxCommandBytes = 16 << 10

type commercialTermsRequest struct {
	FundingModels    []model.FundingModel    `json:"funding_models"`
	SettlementModels []model.SettlementModel `json:"settlement_models"`
	Currencies       []model.Currency        `json:"currencies"`
	RiskTier         model.RiskTier          `json:"risk_tier"`
	MaxAmountMinor   uint64                  `json:"max_purchase_amount_minor"`
	Currency         model.Currency          `json:"currency"`
	MaxTenureMonths  uint                    `json:"max_tenure_months"`
} // @name merchantcommercialtermsrs.CommercialTermsRequestSchema

func (r commercialTermsRequest) input() model.MerchantCommercialTerms {
	return model.MerchantCommercialTerms{
		FundingModels: r.FundingModels, SettlementModels: r.SettlementModels,
		Currencies: r.Currencies, RiskTier: r.RiskTier, MaxAmountMinor: r.MaxAmountMinor,
		Currency: r.Currency, MaxTenureMonths: r.MaxTenureMonths,
	}
}

type proposeRequest struct {
	CommandID              uuid.UUID                    `json:"command_id" binding:"required" swaggertype:"string" format:"uuid"`
	AgreementID            model.AgreementID            `json:"agreement_id" binding:"required" swaggertype:"string" format:"uuid"`
	FinancingPlanVersionID model.FinancingPlanVersionID `json:"financing_plan_version_id" binding:"required" swaggertype:"string" format:"uuid"`
	Channel                model.PurchaseChannel        `json:"purchase_channel" binding:"required" swaggertype:"string" enums:"online,pos,payment_link"`
	Terms                  *commercialTermsRequest      `json:"terms" binding:"required"`
	Reason                 string                       `json:"reason" binding:"required,max=512"`
}

type reviewRequest struct {
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid"`
	Approve   *bool     `json:"approve" binding:"required"`
	Reason    string    `json:"reason" binding:"required,max=512"`
}

type commandResult struct {
	ProposalID        model.DecisionID        `json:"proposal_id" swaggertype:"string" format:"uuid"`
	MerchantProfileID model.MerchantProfileID `json:"merchant_profile_id" swaggertype:"string" format:"uuid"`
	DecisionID        model.DecisionID        `json:"decision_id" swaggertype:"string" format:"uuid"`
	Status            string                  `json:"status" enums:"pending,approved,rejected"`
	Replayed          bool                    `json:"replayed"`
}

func toResponse(result merchantcommercialtermsuc.Output) commandResult {
	return commandResult(result)
}

// commandJSON follows the Policy Maker's bounded, single-document JSON policy
// but uses the common API binder for field-oriented validation errors.
type commandJSON struct{}

func (commandJSON) Name() string { return "json" }

func (commandJSON) Bind(request *http.Request, input any) error {
	const op = "merchantcommercialtermsrs.commandJSON.Bind"

	mediaType, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return fmt.Errorf("%s: application/json is required", op)
	}

	trailing, err := serdser.DecodeStrictJSON(request.Body, input)
	if trailing || err != nil {
		return malformedCommand(op, err)
	}

	return binding.Validator.ValidateStruct(input)
}

func bind(c *gin.Context, input any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxCommandBytes)

	return serdser.Bind(c, input, commandJSON{})
}

func toProposeInput(c *gin.Context) (merchantcommercialtermsuc.ProposeInput, bool) {
	auth, ok := trustedAuth(c)
	if !ok {
		return merchantcommercialtermsuc.ProposeInput{}, false
	}

	id, ok := merchantProfileParam(c)
	if !ok {
		return merchantcommercialtermsuc.ProposeInput{}, false
	}

	var request proposeRequest
	if !bind(c, &request) {
		return merchantcommercialtermsuc.ProposeInput{}, false
	}

	return merchantcommercialtermsuc.ProposeInput{
		Auth:                   auth,
		CommandID:              request.CommandID,
		MerchantProfileID:      id,
		AgreementID:            request.AgreementID,
		FinancingPlanVersionID: request.FinancingPlanVersionID,
		Channel:                request.Channel,
		Terms:                  request.Terms.input(),
		Reason:                 request.Reason,
	}, true
}

func toReviewInput(c *gin.Context) (merchantcommercialtermsuc.ReviewInput, bool) {
	const op = "merchantcommercialtermsrs.resource.review"

	auth, ok := trustedAuth(c)
	if !ok {
		return merchantcommercialtermsuc.ReviewInput{}, false
	}

	id, ok := merchantProfileParam(c)
	if !ok {
		return merchantcommercialtermsuc.ReviewInput{}, false
	}

	proposalID, err := model.ParseDecisionID(c.Param("proposal_id"))
	if err != nil || proposalID.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("%s: valid internal proposal id is required", op)))
		return merchantcommercialtermsuc.ReviewInput{}, false
	}

	var request reviewRequest
	if !bind(c, &request) {
		return merchantcommercialtermsuc.ReviewInput{}, false
	}

	return merchantcommercialtermsuc.ReviewInput{
		Auth:              auth,
		CommandID:         request.CommandID,
		MerchantProfileID: id,
		ProposalID:        proposalID,
		Approve:           *request.Approve,
		Reason:            request.Reason,
	}, true
}

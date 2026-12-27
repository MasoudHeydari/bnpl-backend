package merchantcommercialtermsrs

import (
	"errors"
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

type proposeRequest struct {
	CommandID              uuid.UUID                      `json:"command_id" binding:"required" swaggertype:"string" format:"uuid"`
	AgreementID            model.AgreementID              `json:"agreement_id" binding:"required" swaggertype:"string" format:"uuid"`
	FinancingPlanVersionID model.FinancingPlanVersionID   `json:"financing_plan_version_id" binding:"required" swaggertype:"string" format:"uuid"`
	Channel                model.PurchaseChannel          `json:"channel" binding:"required" swaggertype:"string" enums:"online,pos,payment_link"`
	Terms                  *model.MerchantCommercialTerms `json:"terms" binding:"required"`
	Reason                 string                         `json:"reason" binding:"required,max=512"`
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

func malformedCommand(op string, err error) error {
	// Preserve the safe typed limit error so the common binder returns HTTP 413.
	// JSON decode errors may echo a caller-supplied key or value; do not log them.
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		return fmt.Errorf("%s: command exceeds size limit: %w", op, limit)
	}

	return fmt.Errorf("%s: malformed command JSON", op)
}

func bind(c *gin.Context, input any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxCommandBytes)

	return serdser.Bind(c, input, commandJSON{})
}

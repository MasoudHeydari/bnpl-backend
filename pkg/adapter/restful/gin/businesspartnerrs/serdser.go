package businesspartnerrs

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	corepagination "github.com/parstis/bnpl-backend/pkg/core/pagination"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/pagination"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/header"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnermembershipuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnerobligationuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartneruc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/installmentrepaymentuc"
)

// obligationResponse is one contract the partner stood behind. The debtor is
// identified by its legal person (credit owner); internal customer ids are
// never exposed.
type obligationResponse struct {
	ContractID                    model.ContractID                      `json:"contract_id" swaggertype:"string" format:"uuid"`
	CreditOwnerID                 model.CreditOwnerID                   `json:"credit_owner_id" swaggertype:"string" format:"uuid"`
	ContractStatus                model.ContractStatus                  `json:"contract_status" swaggertype:"string" enums:"active,canceling,defaulted,completed" example:"active"`
	Currency                      model.Currency                        `json:"currency" swaggertype:"string" example:"IRR"`
	RequestedAmountMinor          uint64                                `json:"requested_amount_minor" example:"120000000"`
	RemainingPrincipalAmountMinor uint64                                `json:"remaining_principal_amount_minor" example:"90000000"`
	ContractCreatedAt             time.Time                             `json:"contract_created_at" example:"2026-12-05T10:00:00Z"`
	MembershipID                  model.BusinessPartnerMembershipID     `json:"membership_id" swaggertype:"string" format:"uuid"`
	MembershipStatus              model.BusinessPartnerMembershipStatus `json:"membership_status" swaggertype:"string" enums:"pending,active,suspended,pending_termination,terminated" example:"terminated"`
	MembershipTerminatedAt        *time.Time                            `json:"membership_terminated_at,omitempty" example:"2026-12-05T10:00:00Z"`

	// Historical is true when the membership behind the contract is closed.
	// Historical obligations stay payable.
	Historical bool `json:"historical" example:"true"`

	// GuaranteeAgreementID is evidence of the guarantee in force when the
	// contract was created. Its current status never gates payment.
	GuaranteeAgreementID *model.AgreementID `json:"guarantee_agreement_id,omitempty" swaggertype:"string" format:"uuid"`

	// Installments are the unpaid installments in payment order. A completed
	// contract has none.
	Installments []obligationInstallmentResponse `json:"installments"`
}

type obligationInstallmentResponse struct {
	ID               model.InstallmentID     `json:"id" swaggertype:"string" format:"uuid"`
	InstallmentOrder int                     `json:"installment_order" example:"2"`
	Status           model.InstallmentStatus `json:"status" swaggertype:"string" enums:"scheduled,due,overdue" example:"due"`
	DueAt            time.Time               `json:"due_at" example:"2027-01-05T00:00:00Z"`
	Currency         model.Currency          `json:"currency" swaggertype:"string" example:"IRR"`
	TotalAmountMinor uint64                  `json:"total_amount_minor" example:"30000000"`
	PaidAmountMinor  uint64                  `json:"paid_amount_minor" example:"0"`

	// PayableAmountMinor is what a payment collects now, including
	// customer-payable charges. It is zero when payable is false.
	PayableAmountMinor uint64 `json:"payable_amount_minor" example:"30500000"`

	// Payable is false when the installment needs a financial adjustment
	// before it can be paid.
	Payable bool `json:"payable" example:"true"`
}

func toObligationResponses(obligations []businesspartnerobligationuc.Obligation) []obligationResponse {
	items := make([]obligationResponse, 0, len(obligations))
	for _, obligation := range obligations {
		items = append(items, toObligationResponse(obligation))
	}

	return items
}

func toObligationResponse(obligation businesspartnerobligationuc.Obligation) obligationResponse {
	link := obligation.Link

	installments := make([]obligationInstallmentResponse, 0, len(obligation.Installments))
	for _, item := range obligation.Installments {
		installments = append(installments, obligationInstallmentResponse{
			ID:                 item.Installment.ID,
			InstallmentOrder:   item.Installment.InstallmentOrder,
			Status:             item.Installment.Status,
			DueAt:              item.Installment.DueAt,
			Currency:           item.Installment.Currency,
			TotalAmountMinor:   item.Installment.TotalAmountMinor,
			PaidAmountMinor:    item.Installment.PaidAmountMinor,
			PayableAmountMinor: item.PayableAmountMinor,
			Payable:            item.Payable,
		})
	}

	return obligationResponse{
		ContractID:                    link.ContractID,
		CreditOwnerID:                 link.CreditOwnerID,
		ContractStatus:                link.ContractStatus,
		Currency:                      link.Currency,
		RequestedAmountMinor:          link.RequestedAmountMinor,
		RemainingPrincipalAmountMinor: link.RemainingPrincipalAmountMinor,
		ContractCreatedAt:             link.ContractCreatedAt,
		MembershipID:                  link.MembershipID,
		MembershipStatus:              link.MembershipStatus,
		MembershipTerminatedAt:        link.MembershipTerminatedAt,
		Historical:                    link.IsHistorical(),
		GuaranteeAgreementID:          link.GuaranteeAgreementID,
		Installments:                  installments,
	}
}

func obligationCursor(item obligationResponse) (string, time.Time) {
	return item.ContractID.String(), item.ContractCreatedAt
}

type payObligationRequest struct {
	Channel string `json:"channel" binding:"required" example:"gateway" enums:"gateway,bank_transfer,wallet"`
}

// payObligationResponse is the BNPL-owned payment attempt projection.
// Financial Core identifiers are never serialized on this boundary.
type payObligationResponse struct {
	Result         installmentrepaymentuc.CreatePaymentAttemptResult `json:"result" swaggertype:"string" enums:"queued,already_exists" example:"queued"`
	PaymentAttempt obligationPaymentAttemptResponse                  `json:"payment_attempt"`
}

type obligationPaymentAttemptResponse struct {
	ID            uuid.UUID                 `json:"id" format:"uuid"`
	ContractID    model.ContractID          `json:"contract_id" swaggertype:"string" format:"uuid"`
	InstallmentID model.InstallmentID       `json:"installment_id" swaggertype:"string" format:"uuid"`
	AmountMinor   uint64                    `json:"amount_minor" example:"30500000"`
	Currency      model.Currency            `json:"currency" swaggertype:"string" example:"IRR"`
	State         model.PaymentAttemptState `json:"state" swaggertype:"string" example:"created"`
	Channel       model.PaymentChannel      `json:"channel" swaggertype:"string" example:"gateway"`
	RedirectURL   *string                   `json:"redirect_url,omitempty" example:"https://pay.example/session/abc"`
	ExpiresAt     *string                   `json:"expires_at,omitempty" example:"2026-08-09T12:30:00Z"`
}

func toPayObligationResponse(output installmentrepaymentuc.CreatePaymentAttemptOutput) payObligationResponse {
	attempt := output.PaymentAttempt

	response := obligationPaymentAttemptResponse{
		ID:            attempt.ID.UUID(),
		ContractID:    attempt.ContractID,
		InstallmentID: attempt.InstallmentID,
		AmountMinor:   attempt.AmountMinor,
		Currency:      attempt.Currency,
		State:         attempt.State,
		Channel:       attempt.Channel,
		RedirectURL:   attempt.PaymentURL,
	}

	if attempt.FinancialPaymentExpiresAt != nil {
		formatted := attempt.FinancialPaymentExpiresAt.UTC().Format(time.RFC3339)
		response.ExpiresAt = &formatted
	}

	return payObligationResponse{
		Result:         output.Result,
		PaymentAttempt: response,
	}
}

func toPayObligationInput(c *gin.Context) (businesspartnerobligationuc.PayInput, bool) {
	const op = "businesspartnerrs.toPayObligationInput"

	authCtx, ok := permission.FromContext(c.Request.Context())
	if !ok || authCtx.SubjectID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: authentication context is missing", op)))

		return businesspartnerobligationuc.PayInput{}, false
	}

	partnerID, ok := partnerIDParam(c)
	if !ok {
		return businesspartnerobligationuc.PayInput{}, false
	}

	idempotencyKey := c.GetHeader(header.IdempotencyKey)
	if idempotencyKey == "" {
		serdser.SerValidationErr(c, header.IdempotencyKey, "validation.idempotency_key_header_required")

		return businesspartnerobligationuc.PayInput{}, false
	}

	contractID, err := model.ParseContractID(c.Param("contract_id"))
	if err != nil || contractID.IsZero() {
		serdser.SerValidationErr(c, "contract_id", "validation.contract_id_invalid")

		return businesspartnerobligationuc.PayInput{}, false
	}

	installmentID, err := model.ParseInstallmentID(c.Param("installment_id"))
	if err != nil || installmentID.IsZero() {
		serdser.SerValidationErr(c, "installment_id", "validation.installment_id_invalid")

		return businesspartnerobligationuc.PayInput{}, false
	}

	var req payObligationRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return businesspartnerobligationuc.PayInput{}, false
	}

	channel := model.PaymentChannel(req.Channel)
	if !channel.IsValid() {
		serdser.SerValidationErr(c, "channel", "validation.channel_invalid")

		return businesspartnerobligationuc.PayInput{}, false
	}

	return businesspartnerobligationuc.PayInput{
		BusinessPartnerID: partnerID,
		ActorSubjectID:    authCtx.SubjectID,
		TenantID:          authCtx.TenantID,
		ContextID:         authCtx.ContextID,
		ContractID:        contractID,
		InstallmentID:     installmentID,
		IdempotencyKey:    idempotencyKey,
		Channel:           channel,
	}, true
}

func subjectFromContext(c *gin.Context) (model.SubjectID, bool) {
	const op = "businesspartnerrs.subjectFromContext"

	authCtx, ok := permission.FromContext(c.Request.Context())
	if !ok || authCtx.SubjectID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: authentication context is missing", op)))

		return model.SubjectID{}, false
	}

	return authCtx.SubjectID, true
}

type createPartnerRequest struct {
	// ExternalOrganizationID is the Identity Service organization id.
	ExternalOrganizationID model.ExternalOrganizationID `json:"external_organization_id" binding:"required" swaggertype:"string" format:"uuid"`
}

type partnerResponse struct {
	ID                     model.BusinessPartnerID      `json:"id" swaggertype:"string" format:"uuid"`
	ExternalOrganizationID model.ExternalOrganizationID `json:"external_organization_id" swaggertype:"string" format:"uuid"`
	DisplayName            string                       `json:"display_name" example:"Acme Holdings"`
	Status                 model.BusinessPartnerStatus  `json:"status" swaggertype:"string" enums:"active,suspended,terminated" example:"active"`
	CreatedAt              time.Time                    `json:"created_at" example:"2026-12-05T10:00:00Z"`
	UpdatedAt              time.Time                    `json:"updated_at" example:"2026-12-05T10:00:00Z"`
}

type createPartnerResponse struct {
	Partner partnerResponse `json:"partner"`

	// Created is false when the organization was already a business partner.
	Created bool `json:"created" example:"true"`
}

type approveEligibilityRequest struct {
	// CreditOwnerID is the internal legal person receiving eligibility.
	CreditOwnerID model.CreditOwnerID `json:"credit_owner_id" binding:"required" swaggertype:"string" format:"uuid"`

	// CommandID makes the command idempotent.
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid"`
}

type eligibilityResponse struct {
	// DecisionID is the approved eligibility decision.
	DecisionID model.DecisionID `json:"decision_id" swaggertype:"string" format:"uuid"`

	// Replayed reports that the command id was already applied.
	Replayed bool `json:"replayed" example:"false"`
}

type submitMembershipRequest struct {
	// CreditOwnerID is the internal legal person joining the partner.
	CreditOwnerID model.CreditOwnerID `json:"credit_owner_id" binding:"required" swaggertype:"string" format:"uuid"`

	// EligibilityDecisionID is an approved eligibility decision for the credit owner.
	EligibilityDecisionID model.DecisionID `json:"eligibility_decision_id" binding:"required" swaggertype:"string" format:"uuid"`

	// CommandID makes submit safely replayable after the membership changes.
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid"`
}

type commandRequest struct {
	// CommandID makes the command idempotent; reuse it only to retry the same command.
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid"`
}

type transferRequest struct {
	// CreditOwnerID is the internal legal person moving to organizational scope.
	CreditOwnerID model.CreditOwnerID `json:"credit_owner_id" binding:"required" swaggertype:"string" format:"uuid"`

	// EligibilityDecisionID is an approved eligibility decision for the credit owner.
	EligibilityDecisionID model.DecisionID `json:"eligibility_decision_id" binding:"required" swaggertype:"string" format:"uuid"`

	// CommandID makes the transfer idempotent.
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid"`
}

type membershipResponse struct {
	ID                     model.BusinessPartnerMembershipID     `json:"id" swaggertype:"string" format:"uuid"`
	BusinessPartnerID      model.BusinessPartnerID               `json:"business_partner_id" swaggertype:"string" format:"uuid"`
	CreditOwnerID          model.CreditOwnerID                   `json:"credit_owner_id" swaggertype:"string" format:"uuid"`
	Status                 model.BusinessPartnerMembershipStatus `json:"status" swaggertype:"string" enums:"pending,active,suspended,pending_termination,terminated" example:"active"`
	PurchaseAllowed        bool                                  `json:"purchase_allowed" example:"true"`
	CreatedAt              time.Time                             `json:"created_at" example:"2026-12-05T10:00:00Z"`
	UpdatedAt              time.Time                             `json:"updated_at" example:"2026-12-05T10:00:00Z"`
	SuspendedAt            *time.Time                            `json:"suspended_at,omitempty" example:"2026-12-05T10:00:00Z"`
	TerminationRequestedAt *time.Time                            `json:"termination_requested_at,omitempty" example:"2026-12-05T10:00:00Z"`
	TerminatedAt           *time.Time                            `json:"terminated_at,omitempty" example:"2026-12-05T10:00:00Z"`
	LastDecisionID         *model.DecisionID                     `json:"last_decision_id,omitempty" swaggertype:"string" format:"uuid"`
}

type commandResponse struct {
	Membership membershipResponse `json:"membership"`

	// DecisionID is the decision recorded for the command, when it records one.
	DecisionID *model.DecisionID `json:"decision_id,omitempty" swaggertype:"string" format:"uuid"`

	// Replayed reports that the command id was already applied.
	Replayed bool `json:"replayed" example:"false"`
}

type listResponse struct {
	Memberships []membershipResponse `json:"memberships"`
}

func toMembershipResponse(m model.BusinessPartnerMembership) membershipResponse {
	return membershipResponse{
		ID:                     m.ID,
		BusinessPartnerID:      m.BusinessPartnerID,
		CreditOwnerID:          m.CreditOwnerID,
		Status:                 m.Status,
		PurchaseAllowed:        m.PurchaseAllowed(),
		CreatedAt:              m.CreatedAt,
		UpdatedAt:              m.UpdatedAt,
		SuspendedAt:            m.SuspendedAt,
		TerminationRequestedAt: m.TerminationRequestedAt,
		TerminatedAt:           m.TerminatedAt,
		LastDecisionID:         m.LastDecisionID,
	}
}

func toEligibilityResponse(output businesspartnermembershipuc.Output) eligibilityResponse {
	response := eligibilityResponse{Replayed: output.Replayed}
	if output.Decision != nil {
		response.DecisionID = output.Decision.ID
	}

	return response
}

func toCommandResponse(output businesspartnermembershipuc.Output) commandResponse {
	response := commandResponse{
		Membership: toMembershipResponse(output.Membership),
		Replayed:   output.Replayed,
	}

	if output.Decision != nil {
		id := output.Decision.ID
		response.DecisionID = &id
	}

	return response
}

func toPartnerResponse(partner model.BusinessPartner) partnerResponse {
	return partnerResponse{
		ID:                     partner.ID,
		ExternalOrganizationID: partner.ExternalOrganizationID,
		DisplayName:            partner.DisplayName,
		Status:                 partner.Status,
		CreatedAt:              partner.CreatedAt,
		UpdatedAt:              partner.UpdatedAt,
	}
}

func toCreatePartnerResponse(output businesspartneruc.CreateOutput) createPartnerResponse {
	return createPartnerResponse{
		Partner: toPartnerResponse(output.BusinessPartner),
		Created: output.Created,
	}
}

func respondPartnerRead(c *gin.Context, data any) {
	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeBusinessPartnerRetrieved,
		serdser.SuccessMessageBusinessPartnerRetrieved,
		data,
	)
}

func respondPartnerWrite(c *gin.Context, status int, data any) {
	code := serdser.SuccessCodeBusinessPartnerUpdated
	message := serdser.SuccessMessageBusinessPartnerUpdated

	if status == http.StatusCreated {
		code = serdser.SuccessCodeBusinessPartnerCreated
		message = serdser.SuccessMessageBusinessPartnerCreated
	}

	serdser.Ser(c, status, code, message, data)
}

func toListResponse(memberships []model.BusinessPartnerMembership) listResponse {
	items := make([]membershipResponse, 0, len(memberships))
	for _, membership := range memberships {
		items = append(items, toMembershipResponse(membership))
	}

	return listResponse{Memberships: items}
}

func respondRead(c *gin.Context, data any) {
	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeBusinessPartnerMembershipRetrieved,
		serdser.SuccessMessageBusinessPartnerMembershipRetrieved,
		data,
	)
}

func respondWrite(c *gin.Context, data any) {
	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeBusinessPartnerMembershipUpdated,
		serdser.SuccessMessageBusinessPartnerMembershipUpdated,
		data,
	)
}

func partnerIDParam(c *gin.Context) (model.BusinessPartnerID, bool) {
	id, err := model.ParseBusinessPartnerID(c.Param("id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("id")))

		return model.BusinessPartnerID{}, false
	}

	return id, true
}

func membershipIDParam(c *gin.Context) (model.BusinessPartnerMembershipID, bool) {
	id, err := model.ParseBusinessPartnerMembershipID(c.Param("membership_id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("membership_id")))

		return model.BusinessPartnerMembershipID{}, false
	}

	return id, true
}

func actorFromContext(c *gin.Context) (uuid.UUID, bool) {
	auth, ok := permission.FromContext(c.Request.Context())
	if !ok || auth.SubjectID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("authentication context missing")))

		return uuid.Nil, false
	}

	return auth.SubjectID.UUID(), true
}

func limitQuery(c *gin.Context) (uint, bool) {
	raw := c.Query("limit")
	if raw == "" {
		return 0, true
	}

	parsed, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || parsed == 0 || parsed > 1000 {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("limit")))

		return 0, false
	}

	return uint(parsed), true
}

func toApproveEligibilityInput(c *gin.Context) (businesspartnermembershipuc.ApproveEligibilityInput, bool) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return businesspartnermembershipuc.ApproveEligibilityInput{}, false
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return businesspartnermembershipuc.ApproveEligibilityInput{}, false
	}

	var req approveEligibilityRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return businesspartnermembershipuc.ApproveEligibilityInput{}, false
	}

	return businesspartnermembershipuc.ApproveEligibilityInput{
		BusinessPartnerID: partnerID,
		CreditOwnerID:     req.CreditOwnerID,
		CommandID:         req.CommandID,
		ActorID:           actor,
	}, true
}

func toCancelTerminationInput(c *gin.Context) (businesspartnermembershipuc.MembershipInput, bool) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return businesspartnermembershipuc.MembershipInput{}, false
	}

	membershipID, ok := membershipIDParam(c)
	if !ok {
		return businesspartnermembershipuc.MembershipInput{}, false
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return businesspartnermembershipuc.MembershipInput{}, false
	}

	var req commandRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return businesspartnermembershipuc.MembershipInput{}, false
	}

	return businesspartnermembershipuc.MembershipInput{
		BusinessPartnerID: partnerID,
		MembershipID:      membershipID,
		CommandID:         req.CommandID,
		ActorID:           actor,
	}, true
}

func toCommandInput(c *gin.Context) (businesspartnermembershipuc.MembershipInput, bool) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return businesspartnermembershipuc.MembershipInput{}, false
	}

	membershipID, ok := membershipIDParam(c)
	if !ok {
		return businesspartnermembershipuc.MembershipInput{}, false
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return businesspartnermembershipuc.MembershipInput{}, false
	}

	var req commandRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return businesspartnermembershipuc.MembershipInput{}, false
	}

	return businesspartnermembershipuc.MembershipInput{
		BusinessPartnerID: partnerID,
		MembershipID:      membershipID,
		CommandID:         req.CommandID,
		ActorID:           actor,
	}, true
}

func toCreatePartnerInput(c *gin.Context) (businesspartneruc.CreateInput, bool) {
	var req createPartnerRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return businesspartneruc.CreateInput{}, false
	}

	return businesspartneruc.CreateInput{
		ExternalOrganizationID: req.ExternalOrganizationID,
	}, true
}

func toListInput(c *gin.Context) (businesspartnermembershipuc.ListInput, bool) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return businesspartnermembershipuc.ListInput{}, false
	}

	limit, ok := limitQuery(c)
	if !ok {
		return businesspartnermembershipuc.ListInput{}, false
	}

	return businesspartnermembershipuc.ListInput{
		BusinessPartnerID: partnerID,
		Limit:             limit,
	}, true
}

func toListObligationsInput(c *gin.Context, access businesspartnerobligationuc.Access) (businesspartnerobligationuc.ListInput, int, bool) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return businesspartnerobligationuc.ListInput{}, 0, false
	}

	actor, ok := subjectFromContext(c)
	if !ok {
		return businesspartnerobligationuc.ListInput{}, 0, false
	}

	page, ok := pagination.ParseKeyset(c)
	if !ok {
		return businesspartnerobligationuc.ListInput{}, 0, false
	}

	fetch, limit := pagination.KeysetWindow(page)

	return businesspartnerobligationuc.ListInput{
		BusinessPartnerID: partnerID,
		Access:            access,
		ActorSubjectID:    actor,
		Page:              fetch,
	}, limit, true
}

func toSubmitInput(c *gin.Context) (businesspartnermembershipuc.SubmitInput, bool) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return businesspartnermembershipuc.SubmitInput{}, false
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return businesspartnermembershipuc.SubmitInput{}, false
	}

	var req submitMembershipRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return businesspartnermembershipuc.SubmitInput{}, false
	}

	return businesspartnermembershipuc.SubmitInput{
		BusinessPartnerID:     partnerID,
		CreditOwnerID:         req.CreditOwnerID,
		EligibilityDecisionID: req.EligibilityDecisionID,
		CommandID:             req.CommandID,
		ActorID:               actor,
	}, true
}

func toTransferInput(c *gin.Context) (businesspartnermembershipuc.TransferInput, bool) {
	partnerID, ok := partnerIDParam(c)
	if !ok {
		return businesspartnermembershipuc.TransferInput{}, false
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return businesspartnermembershipuc.TransferInput{}, false
	}

	var req transferRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return businesspartnermembershipuc.TransferInput{}, false
	}

	return businesspartnermembershipuc.TransferInput{
		BusinessPartnerID:     partnerID,
		CreditOwnerID:         req.CreditOwnerID,
		EligibilityDecisionID: req.EligibilityDecisionID,
		CommandID:             req.CommandID,
		ActorID:               actor,
	}, true
}

func toObligationPage(items []businesspartnerobligationuc.Obligation, limit int) corepagination.KeysetPage[obligationResponse] {
	return pagination.NewKeysetPage(toObligationResponses(items), limit, obligationCursor)
}

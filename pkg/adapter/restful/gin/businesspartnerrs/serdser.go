package businesspartnerrs

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnermembershipuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartneruc"
)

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
}

type commandRequest struct {
	// CommandID makes the command idempotent; reuse it only to retry the same command.
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid"`
}

type cancelTerminationRequest struct {
	// CommandID makes the command idempotent.
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid"`

	// RestoreStatus is the status the membership returns to.
	RestoreStatus model.BusinessPartnerMembershipStatus `json:"restore_status" binding:"required,oneof=active suspended" swaggertype:"string" enums:"active,suspended"`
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

func errInvalid(field string) error {
	return fmt.Errorf("invalid %s", field)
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

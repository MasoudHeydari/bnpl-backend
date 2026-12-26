package agreementrs

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/internal/buildprofile"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

// RegisterDevelopmentMaster connects the V1 workflow without altering the
// existing formal acceptance routes. Production does not mount these routes.
func RegisterDevelopmentMaster(
	router *gin.RouterGroup,
	uc *agreementuc.UseCase,
	merchant *agreementuc.MerchantAccess,
	drafts repo.MerchantOnboardingDraft,
) {
	if !buildprofile.IsDevelopment() || uc == nil || merchant == nil || drafts == nil {
		return
	}

	rs := developmentMasterResource{uc: uc, merchant: merchant, drafts: drafts}
	auth := middleware.AuthContext()
	workspace := auth.RequireMerchantWorkspace()
	allOutlets := auth.RequireAllMerchantOutlets()

	router.POST("/admin/agreements/merchant-master/issue", auth.RequireAny(permission.AgreementsManageAny), rs.issue)
	router.POST("/admin/agreements/merchant-master/:id/activate", auth.RequireAny(permission.AgreementsManageAny), rs.activate)
	router.GET("/merchant/master-agreements", auth.RequireAny(permission.AgreementsReadMerchant), workspace, allOutlets, rs.list)
	router.POST("/merchant/master-agreements/:id/accept", auth.RequireAny(permission.AgreementsAcceptMerchant), workspace, allOutlets, rs.accept)
}

type developmentMasterResource struct {
	uc       *agreementuc.UseCase
	merchant *agreementuc.MerchantAccess
	drafts   repo.MerchantOnboardingDraft
}

type issueMasterRequest struct {
	MerchantID    model.ExternalMerchantID        `json:"merchant_id" binding:"required" swaggertype:"string" format:"uuid"`
	DraftID       model.MerchantOnboardingDraftID `json:"draft_id" binding:"required" swaggertype:"string" format:"uuid"`
	DraftRevision int64                           `json:"draft_revision" binding:"required,gt=0"`
	TemplateCode  string                          `json:"template_code" binding:"required"`
}

type acceptMasterRequest struct {
	Accepted        bool                      `json:"accepted"`
	TemplateID      model.AgreementTemplateID `json:"template_id" binding:"required" swaggertype:"string" format:"uuid"`
	TemplateVersion int                       `json:"template_version" binding:"required,gt=0"`
	DocumentSHA256  string                    `json:"document_sha256" binding:"required,len=64,hexadecimal"`
}

type masterDocumentResponse struct {
	ID              model.AgreementID         `json:"id" swaggertype:"string" format:"uuid"`
	TemplateID      model.AgreementTemplateID `json:"template_id" swaggertype:"string" format:"uuid"`
	TemplateVersion int                       `json:"template_version"`
	DocumentSHA256  string                    `json:"document_sha256"`
	Status          model.AgreementStatus     `json:"status" swaggertype:"string"`
	DocumentPath    string                    `json:"document_path"`
}

type masterReceiptResponse struct {
	CommandID       uuid.UUID                 `json:"command_id" swaggertype:"string" format:"uuid"`
	AgreementID     model.AgreementID         `json:"agreement_id" swaggertype:"string" format:"uuid"`
	TemplateID      model.AgreementTemplateID `json:"template_id" swaggertype:"string" format:"uuid"`
	TemplateVersion int                       `json:"template_version"`
	DocumentSHA256  string                    `json:"document_sha256"`
	AcknowledgedAt  time.Time                 `json:"acknowledged_at"`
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

func masterDocument(a model.Agreement) masterDocumentResponse {
	return masterDocumentResponse{
		ID: a.ID, TemplateID: a.TemplateID, TemplateVersion: a.TemplateVersion,
		DocumentSHA256: a.DocumentSHA256, Status: a.Status,
		DocumentPath: "/api/v1/merchant/agreements/" + a.ID.String() + "/document",
	}
}

// issue issues an immutable Master PDF from an exact sealed draft.
//
//	@Summary		Issue an initial Merchant Master (Development only)
//	@Description	Requires bnpl:agreements:manage:any. Stores an actual PDF and opens explicit acknowledgment. Does not accept or activate the agreement.
//	@Tags			Merchant Master Development
//	@Accept			json
//	@Produce		json
//	@Param			Idempotency-Key	header	string	true	"Stable command UUID"	format(uuid)
//	@Param			request	body	issueMasterRequest	true	"Exact sealed draft and template"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID from the gateway"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:agreements:manage:any)
//	@Param			X-Trace-Id	header	string	false	"Optional trace identifier"
//	@Param			X-Request-Id	header	string	false	"Optional request identifier"
//	@Param			X-Correlation-Id	header	string	false	"Optional correlation identifier"
//	@Success		201	{object}	masterIssueEnvelope
//	@Success		200	{object}	masterIssueEnvelope
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Failure		503	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		200	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		200	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		201	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		201	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		201	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		400	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		400	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		400	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		404	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		404	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		404	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		409	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		409	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		409	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		503	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		503	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		503	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Security		PermissionAuth
//	@Router			/api/v1/admin/agreements/merchant-master/issue [post]
func (rs developmentMasterResource) issue(c *gin.Context) {
	var req issueMasterRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	out, err := rs.uc.GenerateMerchantMaster(c.Request.Context(), rs.drafts, agreementuc.GenerateMerchantMasterInput{
		CommandID: command, MerchantID: req.MerchantID, DraftID: req.DraftID,
		DraftRevision: req.DraftRevision, TemplateCode: req.TemplateCode,
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	status := http.StatusCreated
	if out.Replayed {
		status = http.StatusOK
	}
	respondWrite(c, status, masterDocument(out.Agreement))
}

// list returns offered V1 Master PDFs in the authenticated Merchant workspace.
//
//	@Summary		List my issued Master agreements (Development only)
//	@Description	Requires bnpl:agreements:read:merchant and merchant-wide workspace. Follow document_path to download the exact PDF.
//	@Tags			Merchant Master Development
//	@Produce		json
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID from the gateway"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:agreements:read:merchant)
//	@Param			X-Trace-Id	header	string	false	"Optional trace identifier"
//	@Param			X-Request-Id	header	string	false	"Optional request identifier"
//	@Param			X-Correlation-Id	header	string	false	"Optional correlation identifier"
//	@Success		200	{object}	masterListEnvelope
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		200	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		200	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Security		PermissionAuth
//	@Router			/api/v1/merchant/master-agreements [get]
func (rs developmentMasterResource) list(c *gin.Context) {
	merchantID, ok := merchantFromContext(c)
	if !ok {
		return
	}

	items, err := rs.merchant.ListMaster(c.Request.Context(), merchantID)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	out := make([]masterDocumentResponse, 0, len(items))
	for _, item := range items {
		out = append(out, masterDocument(item))
	}

	respondRead(c, out)
}

// accept records the actor's explicit acknowledgment of the exact document.
//
//	@Summary		Acknowledge my issued Master PDF (Development only)
//	@Description	Requires bnpl:agreements:accept:merchant and merchant-wide workspace. Returns the same receipt on command replay; never activates the agreement.
//	@Tags			Merchant Master Development
//	@Accept			json
//	@Produce		json
//	@Param			id	path	string	true	"Agreement UUID"	format(uuid)
//	@Param			Idempotency-Key	header	string	true	"Stable command UUID"	format(uuid)
//	@Param			request	body	acceptMasterRequest	true	"Explicit acknowledgment of the exact issued PDF"
//	@Param			x-auth-subject-id	header	string	true	"Authenticated subject UUID from the gateway"	format(uuid)
//	@Param			x-auth-tenant-id	header	string	true	"Authenticated tenant UUID"	format(uuid)
//	@Param			x-auth-context-id	header	string	true	"Authenticated business context UUID"	format(uuid)
//	@Param			x-auth-permissions	header	string	true	"Comma-separated gateway permissions"	example(bnpl:agreements:accept:merchant)
//	@Param			X-Trace-Id	header	string	false	"Optional trace identifier"
//	@Param			X-Request-Id	header	string	false	"Optional request identifier"
//	@Param			X-Correlation-Id	header	string	false	"Optional correlation identifier"
//	@Success		200	{object}	masterReceiptEnvelope
//	@Failure		400	{object}	serdser.ErrorResponse
//	@Failure		403	{object}	serdser.ErrorResponse
//	@Failure		404	{object}	serdser.ErrorResponse
//	@Failure		409	{object}	serdser.ErrorResponse
//	@Failure		401	{object}	serdser.ErrorResponse
//	@Failure		500	{object}	serdser.ErrorResponse
//	@Failure		503	{object}	serdser.ErrorResponse
//	@Header		200	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		200	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		200	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		400	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		400	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		400	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		401	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		403	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		404	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		404	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		404	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		409	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		409	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		409	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		500	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Header		503	{string}	X-Trace-Id	"Returned by the trace middleware"
//	@Header		503	{string}	X-Request-Id	"Returned by the trace middleware"
//	@Header		503	{string}	X-Correlation-Id	"Returned by the trace middleware"
//	@Security		PermissionAuth
//	@Router			/api/v1/merchant/master-agreements/{id}/accept [post]
func (rs developmentMasterResource) accept(c *gin.Context) {
	merchantID, ok := merchantFromContext(c)
	if !ok {
		return
	}

	id, ok := agreementIDParam(c, "id")
	if !ok {
		return
	}

	var req acceptMasterRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return
	}

	r, err := rs.merchant.RecordMerchantMasterConsent(c.Request.Context(), merchantID, command, model.PointTermsAcknowledgment{
		AgreementID: id, Accepted: req.Accepted, TemplateID: req.TemplateID, TemplateVersion: req.TemplateVersion,
		DocumentSHA256: req.DocumentSHA256,
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	serdser.Ser(c, http.StatusOK, serdser.SuccessCodeAgreementAccepted, serdser.SuccessMessageAgreementAccepted, masterReceiptResponse{
		CommandID: r.CommandID, AgreementID: r.Agreement.ID, TemplateID: r.Agreement.TemplateID,
		TemplateVersion: r.Agreement.TemplateVersion, DocumentSHA256: r.Agreement.DocumentSHA256,
		AcknowledgedAt: r.AcknowledgedAt,
	})
}

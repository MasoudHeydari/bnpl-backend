package agreementrs

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/middleware"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

func (rs *resource) registerSigningAuthorities(router *gin.RouterGroup) {
	auth := middleware.AuthContext()
	read := auth.RequireAny(permission.SigningAuthoritiesReadAny)
	submit := auth.RequireAny(permission.SigningAuthoritiesManageAny)
	review := auth.RequireAny(permission.SigningAuthoritiesReviewAny)
	router.GET("/admin/signingauthorities", read, rs.listSigningAuthorities)
	router.POST("/admin/signingauthorities", submit, rs.submitSigningAuthority)
	router.GET("/admin/signingauthorities/:authority_id", read, rs.getSigningAuthority)
	router.GET("/admin/signingauthorities/:authority_id/document", read, rs.signingAuthorityDocument)
	router.POST("/admin/signingauthorities/:authority_id/:action", review, rs.reviewSigningAuthority)
}

type submitAuthorityRequest struct {
	CommandID         uuid.UUID                 `json:"command_id" binding:"required"`
	Signer            model.SubjectID           `json:"signer_subject_id" swaggertype:"string" format:"uuid"`
	PartyType         model.AgreementPartyType  `json:"party_type"`
	PartyID           uuid.UUID                 `json:"party_id" binding:"required" swaggertype:"string" format:"uuid"`
	Scope             model.SigningScope        `json:"scope"`
	Title             string                    `json:"title"`
	ValidFrom         time.Time                 `json:"valid_from"`
	ValidTo           *time.Time                `json:"valid_to"`
	EvidenceSource    string                    `json:"evidence_source"`
	EvidenceReference string                    `json:"evidence_reference"`
	EvidencePDF       []byte                    `json:"evidence_pdf_base64"`
	SupersedesID      *model.SigningAuthorityID `json:"supersedes_id" swaggertype:"string" format:"uuid"`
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

type reviewAuthorityRequest struct {
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid"`
}

// submitSigningAuthority handles POST /api/v1/admin/signingauthorities.
//
//	@Summary Submit a signing authority version
//	@Description Stores bounded PDF evidence privately, hashes it on the server and creates a pending review record. A valid predecessor may be named to propose a revised version.
//	@Description Requires bnpl:signingauthorities:manage:any.
//	@Tags Signing Authorities
//	@Accept json
//	@Produce json
//	@Param request body submitAuthorityRequest true "Proposed signer, scope and PDF evidence"
//	@Param x-auth-subject-id header string true "Authenticated subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Authenticated tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Authenticated security context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Comma-separated permissions supplied by the gateway" example(bnpl:signingauthorities:manage:any)
//	@Param X-Trace-Id header string false "Request trace ID"
//	@Param X-Request-Id header string false "Request ID"
//	@Param X-Correlation-Id header string false "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Success 201 {object} AuthoritySuccessSchema
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 409 {object} serdser.ErrorResponse
//	@Failure 422 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Failure 503 {object} serdser.ErrorResponse
//	@Header 201 {string} X-Trace-Id "Request trace ID"
//	@Header 201 {string} X-Request-Id "Request ID"
//	@Header 201 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 400 {string} X-Trace-Id "Request trace ID"
//	@Header 400 {string} X-Request-Id "Request ID"
//	@Header 400 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 401 {string} X-Trace-Id "Request trace ID"
//	@Header 401 {string} X-Request-Id "Request ID"
//	@Header 401 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 403 {string} X-Trace-Id "Request trace ID"
//	@Header 403 {string} X-Request-Id "Request ID"
//	@Header 403 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 404 {string} X-Trace-Id "Request trace ID"
//	@Header 404 {string} X-Request-Id "Request ID"
//	@Header 404 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 409 {string} X-Trace-Id "Request trace ID"
//	@Header 409 {string} X-Request-Id "Request ID"
//	@Header 409 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 422 {string} X-Trace-Id "Request trace ID"
//	@Header 422 {string} X-Request-Id "Request ID"
//	@Header 422 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 500 {string} X-Trace-Id "Request trace ID"
//	@Header 500 {string} X-Request-Id "Request ID"
//	@Header 500 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 503 {string} X-Trace-Id "Request trace ID"
//	@Header 503 {string} X-Request-Id "Request ID"
//	@Header 503 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//
// @Security PermissionAuth
//
//	@Router /api/v1/admin/signingauthorities [post]
func (rs *resource) submitSigningAuthority(c *gin.Context) {
	const maxJSON = (agreementuc.MaxSigningAuthorityEvidenceBytes+2)/3*4 + 128<<10
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxJSON)
	var body submitAuthorityRequest
	if !serdser.Bind(c, &body, binding.JSON) {
		return
	}

	out, err := rs.uc.SubmitSigningAuthority(c.Request.Context(), agreementuc.SubmitAuthorityInput{
		CommandID: body.CommandID, Signer: body.Signer, PartyType: body.PartyType, PartyID: body.PartyID, Scope: body.Scope,
		Title: body.Title, ValidFrom: body.ValidFrom, ValidTo: body.ValidTo, EvidenceSource: body.EvidenceSource,
		EvidenceReference: body.EvidenceReference, EvidenceDocument: body.EvidencePDF, SupersedesID: body.SupersedesID,
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondWrite(c, http.StatusCreated, out)
}

// listSigningAuthorities handles GET /api/v1/admin/signingauthorities.
//
//	@Summary List signing authority history
//	@Description Returns every version for the requested merchant profile or business partner. An empty result is 200.
//	@Description Requires bnpl:signingauthorities:read:any.
//	@Tags Signing Authorities
//	@Produce json
//	@Param party_type query string true "Authority party type" Enums(merchant,business_partner)
//	@Param party_id query string true "Internal party UUID" format(uuid)
//	@Param x-auth-subject-id header string true "Authenticated subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Authenticated tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Authenticated security context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Comma-separated permissions supplied by the gateway" example(bnpl:signingauthorities:read:any)
//	@Param X-Trace-Id header string false "Request trace ID"
//	@Param X-Request-Id header string false "Request ID"
//	@Param X-Correlation-Id header string false "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Success 200 {object} AuthorityListSuccessSchema
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Header 200 {string} X-Trace-Id "Request trace ID"
//	@Header 200 {string} X-Request-Id "Request ID"
//	@Header 200 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 400 {string} X-Trace-Id "Request trace ID"
//	@Header 400 {string} X-Request-Id "Request ID"
//	@Header 400 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 401 {string} X-Trace-Id "Request trace ID"
//	@Header 401 {string} X-Request-Id "Request ID"
//	@Header 401 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 403 {string} X-Trace-Id "Request trace ID"
//	@Header 403 {string} X-Request-Id "Request ID"
//	@Header 403 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 500 {string} X-Trace-Id "Request trace ID"
//	@Header 500 {string} X-Request-Id "Request ID"
//	@Header 500 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//
// @Security PermissionAuth
//
//	@Router /api/v1/admin/signingauthorities [get]
func (rs *resource) listSigningAuthorities(c *gin.Context) {
	partyID, err := uuid.Parse(c.Query("party_id"))
	if err != nil {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("party_id")))
		return
	}

	out, err := rs.uc.ListSigningAuthorityHistory(c.Request.Context(), model.AgreementPartyType(c.Query("party_type")), partyID)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondRead(c, out)
}

func authorityIDParam(c *gin.Context) (model.SigningAuthorityID, bool) {
	id, err := model.ParseSigningAuthorityID(c.Param("authority_id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("authority_id")))
		return model.SigningAuthorityID{}, false
	}

	return id, true
}

// getSigningAuthority handles GET /api/v1/admin/signingauthorities/{authority_id}.
//
//	@Summary Get a signing authority version
//	@Description Returns the specified version, with validation and approval provenance but no private storage key.
//	@Description Requires bnpl:signingauthorities:read:any.
//	@Tags Signing Authorities
//	@Produce json
//	@Param authority_id path string true "Signing authority version UUID" format(uuid)
//	@Param x-auth-subject-id header string true "Authenticated subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Authenticated tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Authenticated security context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Comma-separated permissions supplied by the gateway" example(bnpl:signingauthorities:read:any)
//	@Param X-Trace-Id header string false "Request trace ID"
//	@Param X-Request-Id header string false "Request ID"
//	@Param X-Correlation-Id header string false "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Success 200 {object} AuthoritySuccessSchema
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Header 200 {string} X-Trace-Id "Request trace ID"
//	@Header 200 {string} X-Request-Id "Request ID"
//	@Header 200 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 400 {string} X-Trace-Id "Request trace ID"
//	@Header 400 {string} X-Request-Id "Request ID"
//	@Header 400 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 401 {string} X-Trace-Id "Request trace ID"
//	@Header 401 {string} X-Request-Id "Request ID"
//	@Header 401 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 403 {string} X-Trace-Id "Request trace ID"
//	@Header 403 {string} X-Request-Id "Request ID"
//	@Header 403 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 404 {string} X-Trace-Id "Request trace ID"
//	@Header 404 {string} X-Request-Id "Request ID"
//	@Header 404 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 500 {string} X-Trace-Id "Request trace ID"
//	@Header 500 {string} X-Request-Id "Request ID"
//	@Header 500 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//
// @Security PermissionAuth
//
//	@Router /api/v1/admin/signingauthorities/{authority_id} [get]
func (rs *resource) getSigningAuthority(c *gin.Context) {
	id, ok := authorityIDParam(c)
	if !ok {
		return
	}

	out, err := rs.uc.GetSigningAuthority(c.Request.Context(), id)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondRead(c, out)
}

// reviewSigningAuthority handles POST /api/v1/admin/signingauthorities/{authority_id}/{action}.
//
//	@Summary Review or change a signing authority
//	@Description	Validates file integrity and records reviewer action. Approval requires prior validation and a reviewer distinct from both the submitter and validator. Replaced
//	@Description	and revoked versions remain available in history.
//	@Description Requires bnpl:signingauthorities:review:any.
//	@Tags Signing Authorities
//	@Accept json
//	@Produce json
//	@Param authority_id path string true "Signing authority version UUID" format(uuid)
//	@Param action path string true "Lifecycle action" Enums(validate,approve,reject,revoke,expire)
//	@Param request body reviewAuthorityRequest true "Idempotent command"
//	@Param x-auth-subject-id header string true "Authenticated subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Authenticated tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Authenticated security context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Comma-separated permissions supplied by the gateway" example(bnpl:signingauthorities:review:any)
//	@Param X-Trace-Id header string false "Request trace ID"
//	@Param X-Request-Id header string false "Request ID"
//	@Param X-Correlation-Id header string false "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Success 200 {object} AuthoritySuccessSchema
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 409 {object} serdser.ErrorResponse
//	@Failure 422 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Failure 503 {object} serdser.ErrorResponse
//	@Header 200 {string} X-Trace-Id "Request trace ID"
//	@Header 200 {string} X-Request-Id "Request ID"
//	@Header 200 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 400 {string} X-Trace-Id "Request trace ID"
//	@Header 400 {string} X-Request-Id "Request ID"
//	@Header 400 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 401 {string} X-Trace-Id "Request trace ID"
//	@Header 401 {string} X-Request-Id "Request ID"
//	@Header 401 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 403 {string} X-Trace-Id "Request trace ID"
//	@Header 403 {string} X-Request-Id "Request ID"
//	@Header 403 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 404 {string} X-Trace-Id "Request trace ID"
//	@Header 404 {string} X-Request-Id "Request ID"
//	@Header 404 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 409 {string} X-Trace-Id "Request trace ID"
//	@Header 409 {string} X-Request-Id "Request ID"
//	@Header 409 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 422 {string} X-Trace-Id "Request trace ID"
//	@Header 422 {string} X-Request-Id "Request ID"
//	@Header 422 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 500 {string} X-Trace-Id "Request trace ID"
//	@Header 500 {string} X-Request-Id "Request ID"
//	@Header 500 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 503 {string} X-Trace-Id "Request trace ID"
//	@Header 503 {string} X-Request-Id "Request ID"
//	@Header 503 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//
// @Security PermissionAuth
//
//	@Router /api/v1/admin/signingauthorities/{authority_id}/{action} [post]
func (rs *resource) reviewSigningAuthority(c *gin.Context) {
	id, ok := authorityIDParam(c)
	if !ok {
		return
	}

	var body reviewAuthorityRequest
	if !serdser.Bind(c, &body, binding.JSON) {
		return
	}

	out, err := rs.uc.ReviewSigningAuthority(c.Request.Context(), agreementuc.ReviewAuthorityInput{
		AuthorityID: id, CommandID: body.CommandID, Action: agreementuc.SigningAuthorityAction(c.Param("action")),
	})
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	respondWrite(c, http.StatusOK, out)
}

// signingAuthorityDocument handles GET /api/v1/admin/signingauthorities/{authority_id}/document.
//
//	@Summary Download signing authority evidence
//	@Description Downloads the exact private supporting PDF if bytes match the version digest. No public object URL, cache, or storage key is returned.
//	@Description Requires bnpl:signingauthorities:read:any.
//	@Tags Signing Authorities
//	@Produce application/pdf
//	@Param authority_id path string true "Signing authority version UUID" format(uuid)
//	@Param x-auth-subject-id header string true "Authenticated subject UUID" format(uuid)
//	@Param x-auth-tenant-id header string true "Authenticated tenant UUID" format(uuid)
//	@Param x-auth-context-id header string true "Authenticated security context UUID" format(uuid)
//	@Param x-auth-permissions header string true "Comma-separated permissions supplied by the gateway" example(bnpl:signingauthorities:read:any)
//	@Param X-Trace-Id header string false "Request trace ID"
//	@Param X-Request-Id header string false "Request ID"
//	@Param X-Correlation-Id header string false "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Success 200 {file} file
//	@Failure 400 {object} serdser.ErrorResponse
//	@Failure 401 {object} serdser.ErrorResponse
//	@Failure 403 {object} serdser.ErrorResponse
//	@Failure 404 {object} serdser.ErrorResponse
//	@Failure 500 {object} serdser.ErrorResponse
//	@Failure 503 {object} serdser.ErrorResponse
//	@Header 200 {string} X-Trace-Id "Request trace ID"
//	@Header 200 {string} X-Request-Id "Request ID"
//	@Header 200 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 400 {string} X-Trace-Id "Request trace ID"
//	@Header 400 {string} X-Request-Id "Request ID"
//	@Header 400 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 401 {string} X-Trace-Id "Request trace ID"
//	@Header 401 {string} X-Request-Id "Request ID"
//	@Header 401 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 403 {string} X-Trace-Id "Request trace ID"
//	@Header 403 {string} X-Request-Id "Request ID"
//	@Header 403 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 404 {string} X-Trace-Id "Request trace ID"
//	@Header 404 {string} X-Request-Id "Request ID"
//	@Header 404 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 500 {string} X-Trace-Id "Request trace ID"
//	@Header 500 {string} X-Request-Id "Request ID"
//	@Header 500 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 503 {string} X-Trace-Id "Request trace ID"
//	@Header 503 {string} X-Request-Id "Request ID"
//	@Header 503 {string} X-Correlation-Id "Request correlation ID; not the server-generated acceptance evidence ID"
//	@Header 200 {string} Cache-Control "Private, no-store"
//	@Header 200 {string} X-Document-Sha256 "Verified SHA-256 digest"
//
// @Security PermissionAuth
//
//	@Router /api/v1/admin/signingauthorities/{authority_id}/document [get]
func (rs *resource) signingAuthorityDocument(c *gin.Context) {
	id, ok := authorityIDParam(c)
	if !ok {
		return
	}

	content, sha, err := rs.uc.GetSigningAuthorityDocument(c.Request.Context(), id)
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="signing-authority-%s.pdf"`, id))
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Document-Sha256", sha)
	c.Data(http.StatusOK, "application/pdf", content)
}

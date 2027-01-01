package agreementrs

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
)

type issueMasterRequest struct {
	MerchantID    model.ExternalMerchantID        `json:"external_merchant_id" binding:"required" swaggertype:"string" format:"uuid"`
	DraftID       model.MerchantOnboardingDraftID `json:"application_id" binding:"required" swaggertype:"string" format:"uuid"`
	DraftRevision int64                           `json:"expected_draft_revision" binding:"required,gt=0"`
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

func masterDocument(a model.Agreement) masterDocumentResponse {
	return masterDocumentResponse{
		ID: a.ID, TemplateID: a.TemplateID, TemplateVersion: a.TemplateVersion,
		DocumentSHA256: a.DocumentSHA256, Status: a.Status,
		DocumentPath: "/api/v1/merchant/agreements/" + a.ID.String() + "/document",
	}
}

type activateMasterRequest struct {
	ConsentCommandID uuid.UUID `json:"consent_command_id" binding:"required" swaggertype:"string" format:"uuid"`
}

type templatePreviewRequest struct {
	AgreementType model.AgreementType `json:"agreement_type" binding:"required" swaggertype:"string" enums:"merchant_cooperation,merchant_master,acceptance_point_commercial_annex"`
	TemplateCode  string              `json:"template_code" binding:"required,max=64"`
	Version       int                 `json:"version" binding:"required,min=1"`
	HTMLBody      string              `json:"html_body" binding:"required,max=524288"`
}

type artifactInspectionResponse struct {
	Status           string `json:"status"`
	OlderReservation bool   `json:"older_reservation"`
}

type reservePointAnnexRequest struct {
	MerchantProfileID model.MerchantProfileID         `json:"merchant_profile_id" binding:"required" swaggertype:"string" format:"uuid"`
	PointID           model.MerchantAcceptancePointID `json:"acceptance_point_id" binding:"required" swaggertype:"string" format:"uuid"`
	MasterID          model.AgreementID               `json:"master_agreement_id" binding:"required" swaggertype:"string" format:"uuid"`
	PlanID            model.FinancingPlanID           `json:"financing_plan_id" binding:"required" swaggertype:"string" format:"uuid"`
	PlanVersionID     model.FinancingPlanVersionID    `json:"financing_plan_version_id" binding:"required" swaggertype:"string" format:"uuid"`
	ExpectedApproval  int64                           `json:"expected_approval_revision" binding:"required,gt=0"`
	TemplateCode      string                          `json:"template_code" binding:"required"`
}

type pointAnnexDraftResponse struct {
	ID model.AgreementID `json:"id" swaggertype:"string" format:"uuid"`
}

// createTemplateRequest is the body of a draft template creation.
type createTemplateRequest struct {
	// Code is the unique stable machine code of the template.
	Code string `json:"code" binding:"required,max=64" example:"merchant_cooperation_fa"`

	// AgreementType is the legal purpose of agreements built from the template.
	AgreementType model.AgreementType `json:"agreement_type" binding:"required" swaggertype:"string" enums:"merchant_cooperation,organizational_credit_guarantee,merchant_master,acceptance_point_commercial_annex" example:"merchant_cooperation"`

	// Name is the human-readable template name.
	Name string `json:"name" binding:"required,max=200" example:"Merchant cooperation agreement"`
}

// createVersionRequest is the body of a draft template version creation.
type createVersionRequest struct {
	// HTMLBody is the html/template source rendered with the agreement data.
	HTMLBody string `json:"html_body" binding:"required,max=524288" example:"<html><body><h1>{{.Agreement.ID}}</h1></body></html>"`
}

// activateTemplateRequest selects the published version to make current.
type activateTemplateRequest struct {
	// Version is the published version number to make current.
	Version int `json:"version" binding:"required,min=1" example:"1"`
}

type merchantTermsRequest struct {
	PlanIDs          []model.FinancingPlanID `json:"financing_plan_ids"`
	Channels         []model.PurchaseChannel `json:"purchase_channels"`
	CommissionMinBPS *model.RateBPS          `json:"commission_min_bps,omitempty"`
	CommissionMaxBPS *model.RateBPS          `json:"commission_max_bps,omitempty"`
} // @name agreementrs.MerchantTermsRequestSchema

func (r merchantTermsRequest) input() agreementuc.MerchantTermsProposal {
	return agreementuc.MerchantTermsProposal{
		PlanIDs: r.PlanIDs, Channels: r.Channels,
		CommissionMinBPS: r.CommissionMinBPS, CommissionMaxBPS: r.CommissionMaxBPS,
	}
}

// generateRequest is the body of an agreement generation.
type generateRequest struct {
	// CommandID makes the generation idempotent.
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid" example:"0d5f2d0e-3b0c-4b1e-9a77-6b2f4c1f9a10"`

	// TemplateCode selects the active template; its current version is used.
	TemplateCode string `json:"template_code" binding:"required,max=64" example:"merchant_cooperation_fa"`

	// AgreementType is the legal purpose; it must match the template.
	AgreementType model.AgreementType `json:"agreement_type" binding:"required" swaggertype:"string" enums:"merchant_cooperation,organizational_credit_guarantee" example:"merchant_cooperation"`

	// ChangeKind names the legal relation; defaults to initial only.
	ChangeKind model.AgreementChangeKind `json:"change_kind,omitempty" swaggertype:"string" enums:"initial,renewal,replacement,addendum"`
	// PredecessorID is required for a renewal, replacement, or addendum.
	PredecessorID *model.AgreementID `json:"predecessor_agreement_id,omitempty" swaggertype:"string" format:"uuid"`

	// MerchantProfileID is the BNPL merchant profile of a merchant agreement.
	MerchantProfileID *model.MerchantProfileID `json:"merchant_profile_id,omitempty" swaggertype:"string" format:"uuid"`

	// BusinessPartnerID is the business partner of a guarantee agreement.
	BusinessPartnerID *model.BusinessPartnerID `json:"business_partner_id,omitempty" swaggertype:"string" format:"uuid"`

	// MerchantTerms selects plans/channels and optional accepted commission bounds.
	MerchantTerms merchantTermsRequest `json:"merchant_terms,omitempty"`

	// GuaranteedLimitMinor is the guarantee ceiling in minor units; positive for guarantee agreements and zero otherwise.
	GuaranteedLimitMinor uint64 `json:"guaranteed_limit_amount_minor,omitempty" example:"500000000"`

	// GuaranteedLimitCurrency is the guarantee currency; it defaults to IRR.
	GuaranteedLimitCurrency model.Currency `json:"guaranteed_limit_currency,omitempty" swaggertype:"string" example:"IRR"`

	// ValidFrom is the optional start of the validity window.
	ValidFrom *time.Time `json:"valid_from,omitempty" example:"2026-12-05T00:00:00Z"`

	// ValidTo is the optional end of the validity window.
	ValidTo *time.Time `json:"valid_until,omitempty" example:"2027-12-05T00:00:00Z"`

	// RequiredAcceptanceCount is the number of distinct signers required.
	RequiredAcceptanceCount int `json:"required_acceptance_count" binding:"required,min=1,max=20" example:"1"`
}

func (r generateRequest) input(actor model.SubjectID) agreementuc.GenerateInput {
	return agreementuc.GenerateInput{
		CommandID:               r.CommandID,
		TemplateCode:            r.TemplateCode,
		AgreementType:           r.AgreementType,
		ChangeKind:              r.ChangeKind,
		PredecessorID:           r.PredecessorID,
		MerchantProfileID:       r.MerchantProfileID,
		BusinessPartnerID:       r.BusinessPartnerID,
		MerchantTerms:           r.MerchantTerms.input(),
		GuaranteedLimitMinor:    r.GuaranteedLimitMinor,
		GuaranteedLimitCurrency: r.GuaranteedLimitCurrency,
		ValidFrom:               r.ValidFrom,
		ValidTo:                 r.ValidTo,
		RequiredAcceptanceCount: r.RequiredAcceptanceCount,
		Actor:                   actor,
	}
}

// lifecycleRequest is the body of an expire or terminate command.
type lifecycleRequest struct {
	// CommandID makes the command idempotent.
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid" example:"5c8a4b61-2f3d-4e0a-b1c7-0a9d8e7f6b5a"`

	// ReasonCodes are optional stable upper-snake-case reason codes recorded on the Decision.
	ReasonCodes []string `json:"reason_codes,omitempty" binding:"max=20" example:"CONTRACT_ENDED"`
}

// acceptRequest is the body of a signer acceptance. It names the exact
// document the signer saw; a mismatch with the stored document is rejected.
type acceptRequest struct {
	// CommandID makes the acceptance idempotent.
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid" example:"9b1c2d3e-4f5a-4b6c-8d7e-0f1a2b3c4d5e"`

	// DocumentSHA256 is the digest of the document the signer saw.
	DocumentSHA256 string `json:"document_sha256" binding:"required,len=64,hexadecimal" example:"9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"`

	// TemplateVersion is the template version of the document the signer saw.
	TemplateVersion int `json:"template_version" binding:"required,min=1" example:"1"`
}

type templateResponse struct {
	ID             model.AgreementTemplateID     `json:"id" swaggertype:"string" format:"uuid" example:"7f3d9a10-2b4c-4e5f-9a6b-1c2d3e4f5a6b"`
	Code           string                        `json:"code" example:"merchant_cooperation_fa"`
	AgreementType  model.AgreementType           `json:"agreement_type" swaggertype:"string" enums:"merchant_cooperation,organizational_credit_guarantee,merchant_master,acceptance_point_commercial_annex" example:"merchant_cooperation"`
	Name           string                        `json:"name" example:"Merchant cooperation agreement"`
	Status         model.AgreementTemplateStatus `json:"status" swaggertype:"string" enums:"draft,active,retired" example:"active"`
	CurrentVersion int                           `json:"current_version" example:"1"`
	CreatedBy      model.SubjectID               `json:"created_by" swaggertype:"string" format:"uuid"`
	CreatedAt      time.Time                     `json:"created_at" example:"2026-12-05T10:00:00Z"`
	UpdatedAt      time.Time                     `json:"updated_at" example:"2026-12-05T10:05:00Z"`
}

type versionResponse struct {
	ID          model.AgreementTemplateVersionID `json:"id" swaggertype:"string" format:"uuid" example:"1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"`
	TemplateID  model.AgreementTemplateID        `json:"template_id" swaggertype:"string" format:"uuid"`
	Version     int                              `json:"version" example:"1"`
	HTMLBody    string                           `json:"html_body,omitempty" example:"<html><body></body></html>"`
	PublishedAt *time.Time                       `json:"published_at,omitempty" example:"2026-12-05T10:05:00Z"`
	PublishedBy *model.SubjectID                 `json:"published_by,omitempty" swaggertype:"string" format:"uuid"`
	CreatedBy   model.SubjectID                  `json:"created_by" swaggertype:"string" format:"uuid"`
	CreatedAt   time.Time                        `json:"created_at" example:"2026-12-05T10:00:00Z"`
}

type templateDetailResponse struct {
	Template templateResponse  `json:"template"`
	Versions []versionResponse `json:"versions"`
}

type agreementResponse struct {
	ID                model.AgreementID         `json:"id" swaggertype:"string" format:"uuid" example:"2b3c4d5e-6f7a-4b8c-9d0e-1f2a3b4c5d6e"`
	AgreementType     model.AgreementType       `json:"agreement_type" swaggertype:"string" enums:"merchant_cooperation,organizational_credit_guarantee" example:"merchant_cooperation"`
	TemplateID        model.AgreementTemplateID `json:"template_id" swaggertype:"string" format:"uuid"`
	TemplateVersion   int                       `json:"template_version" example:"1"`
	PartyType         model.AgreementPartyType  `json:"party_type" swaggertype:"string" enums:"merchant,business_partner" example:"merchant"`
	MerchantProfileID *model.MerchantProfileID  `json:"merchant_profile_id,omitempty" swaggertype:"string" format:"uuid"`
	BusinessPartnerID *model.BusinessPartnerID  `json:"business_partner_id,omitempty" swaggertype:"string" format:"uuid"`
	Status            model.AgreementStatus     `json:"status" swaggertype:"string" enums:"draft,pending_acceptance,active,suspended,expired,terminated,superseded" example:"pending_acceptance"`
	ChangeKind        model.AgreementChangeKind `json:"change_kind" swaggertype:"string" enums:"initial,renewal,replacement,addendum"`
	PredecessorID     *model.AgreementID        `json:"predecessor_agreement_id,omitempty" swaggertype:"string" format:"uuid"`
	GoverningSince    *time.Time                `json:"governing_since,omitempty"`
	SupersededAt      *time.Time                `json:"superseded_at,omitempty"`

	PartySnapshot           json.RawMessage   `json:"party_snapshot" swaggertype:"object"`
	TermsSnapshot           json.RawMessage   `json:"terms_snapshot" swaggertype:"object"`
	GuaranteedLimitMinor    uint64            `json:"guaranteed_limit_amount_minor" example:"0"`
	GuaranteedLimitCurrency model.Currency    `json:"guaranteed_limit_currency" swaggertype:"string" example:"IRR"`
	DocumentSHA256          string            `json:"document_sha256" example:"9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"`
	DocumentContentType     string            `json:"document_content_type" example:"application/pdf"`
	ValidFrom               *time.Time        `json:"valid_from,omitempty" example:"2026-12-05T00:00:00Z"`
	ValidTo                 *time.Time        `json:"valid_until,omitempty" example:"2027-12-05T00:00:00Z"`
	RequiredAcceptanceCount int               `json:"required_acceptance_count" example:"1"`
	LastDecisionID          *model.DecisionID `json:"last_decision_id,omitempty" swaggertype:"string" format:"uuid"`
	CreatedBy               *model.SubjectID  `json:"created_by,omitempty" swaggertype:"string" format:"uuid"`
	CreatedAt               time.Time         `json:"created_at" example:"2026-12-05T10:00:00Z"`
	UpdatedAt               time.Time         `json:"updated_at" example:"2026-12-05T10:05:00Z"`
}

type acceptanceResponse struct {
	ID                 model.AgreementAcceptanceID `json:"id" swaggertype:"string" format:"uuid" example:"3c4d5e6f-7a8b-4c9d-8e0f-2a3b4c5d6e7f"`
	AgreementID        model.AgreementID           `json:"agreement_id" swaggertype:"string" format:"uuid"`
	SignerSubjectID    model.SubjectID             `json:"signer_subject_id" swaggertype:"string" format:"uuid"`
	SigningAuthorityID model.SigningAuthorityID    `json:"signing_authority_id" swaggertype:"string" format:"uuid"`
	DocumentSHA256     string                      `json:"document_sha256" example:"9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"`
	TemplateVersion    int                         `json:"template_version" example:"1"`
	AcceptedAt         time.Time                   `json:"accepted_at" example:"2026-12-05T10:10:00Z"`
}

type detailResponse struct {
	Agreement   agreementResponse    `json:"agreement"`
	Acceptances []acceptanceResponse `json:"acceptances"`
}

type outputResponse struct {
	Agreement  agreementResponse   `json:"agreement"`
	Acceptance *acceptanceResponse `json:"acceptance,omitempty"`
	DecisionID *model.DecisionID   `json:"decision_id,omitempty" swaggertype:"string" format:"uuid"`
	Replayed   bool                `json:"replayed" example:"false"`
}

func toTemplateResponse(template model.AgreementTemplate) templateResponse {
	return templateResponse{
		ID:             template.ID,
		Code:           template.Code,
		AgreementType:  template.AgreementType,
		Name:           template.Name,
		Status:         template.Status,
		CurrentVersion: template.CurrentVersion,
		CreatedBy:      template.CreatedBy,
		CreatedAt:      template.CreatedAt,
		UpdatedAt:      template.UpdatedAt,
	}
}

func toTemplateResponses(templates []model.AgreementTemplate) []templateResponse {
	items := make([]templateResponse, 0, len(templates))
	for _, template := range templates {
		items = append(items, toTemplateResponse(template))
	}

	return items
}

func toVersionResponse(version model.AgreementTemplateVersion, includeBody bool) versionResponse {
	response := versionResponse{
		ID:          version.ID,
		TemplateID:  version.TemplateID,
		Version:     version.Version,
		PublishedAt: version.PublishedAt,
		PublishedBy: version.PublishedBy,
		CreatedBy:   version.CreatedBy,
		CreatedAt:   version.CreatedAt,
	}

	if includeBody {
		response.HTMLBody = version.HTMLBody
	}

	return response
}

func toTemplateDetailResponse(
	template model.AgreementTemplate,
	versions []model.AgreementTemplateVersion,
) templateDetailResponse {
	items := make([]versionResponse, 0, len(versions))
	for _, version := range versions {
		items = append(items, toVersionResponse(version, false))
	}

	return templateDetailResponse{
		Template: toTemplateResponse(template),
		Versions: items,
	}
}

// agreementPartyProjection keeps the new legal evidence in the protected
// document workflow; neither merchant nor admin list/detail serializes it.
func agreementPartyProjection(agreement model.Agreement) json.RawMessage {
	if agreement.AgreementType != model.MerchantCooperationAgreementType {
		return jsonObjectOrEmpty(agreement.PartySnapshot)
	}

	var snapshot model.AgreementPartySnapshot
	err := json.Unmarshal(agreement.PartySnapshot, &snapshot)
	if err != nil || snapshot.Counterparty.MerchantLegal != nil {
		return json.RawMessage(`{}`)
	}

	return jsonObjectOrEmpty(agreement.PartySnapshot)
}

// toAgreementResponse maps an agreement. The admin view adds the operator
// attribution fields that merchants and partners never need.
func toAgreementResponse(agreement model.Agreement, admin bool) agreementResponse {
	response := agreementResponse{
		ID:                      agreement.ID,
		AgreementType:           agreement.AgreementType,
		TemplateID:              agreement.TemplateID,
		TemplateVersion:         agreement.TemplateVersion,
		PartyType:               agreement.PartyType,
		MerchantProfileID:       agreement.MerchantProfileID,
		BusinessPartnerID:       agreement.BusinessPartnerID,
		Status:                  agreement.Status,
		ChangeKind:              agreement.ChangeKind,
		PredecessorID:           agreement.PredecessorID,
		GoverningSince:          agreement.GoverningSince,
		SupersededAt:            agreement.SupersededAt,
		PartySnapshot:           agreementPartyProjection(agreement),
		TermsSnapshot:           jsonObjectOrEmpty(agreement.TermsSnapshot),
		GuaranteedLimitMinor:    agreement.GuaranteedLimitMinor,
		GuaranteedLimitCurrency: agreement.GuaranteedLimitCurrency,
		DocumentSHA256:          agreement.DocumentSHA256,
		DocumentContentType:     agreement.DocumentContentType,
		ValidFrom:               agreement.ValidFrom,
		ValidTo:                 agreement.ValidTo,
		RequiredAcceptanceCount: agreement.RequiredAcceptanceCount,
		CreatedAt:               agreement.CreatedAt,
		UpdatedAt:               agreement.UpdatedAt,
	}

	if admin {
		createdBy := agreement.CreatedBy
		response.CreatedBy = &createdBy
		response.LastDecisionID = agreement.LastDecisionID
	}

	return response
}

func toAgreementResponses(agreements []model.Agreement, admin bool) []agreementResponse {
	items := make([]agreementResponse, 0, len(agreements))
	for _, agreement := range agreements {
		items = append(items, toAgreementResponse(agreement, admin))
	}

	return items
}

func toAcceptanceResponse(acceptance model.AgreementAcceptance) acceptanceResponse {
	return acceptanceResponse{
		ID:                 acceptance.ID,
		AgreementID:        acceptance.AgreementID,
		SignerSubjectID:    acceptance.SignerSubjectID,
		SigningAuthorityID: acceptance.SigningAuthorityID,
		DocumentSHA256:     acceptance.DocumentSHA256,
		TemplateVersion:    acceptance.TemplateVersion,
		AcceptedAt:         acceptance.AcceptedAt,
	}
}

func toDetailResponse(detail agreementuc.Detail, admin bool) detailResponse {
	acceptances := make([]acceptanceResponse, 0, len(detail.Acceptances))
	for _, acceptance := range detail.Acceptances {
		acceptances = append(acceptances, toAcceptanceResponse(acceptance))
	}

	return detailResponse{
		Agreement:   toAgreementResponse(detail.Agreement, admin),
		Acceptances: acceptances,
	}
}

func toOutputResponse(output agreementuc.Output, admin bool) outputResponse {
	response := outputResponse{
		Agreement: toAgreementResponse(output.Agreement, admin),
		Replayed:  output.Replayed,
	}

	if output.Acceptance != nil {
		acceptance := toAcceptanceResponse(*output.Acceptance)
		response.Acceptance = &acceptance
	}

	if output.Decision != nil {
		decisionID := output.Decision.ID
		response.DecisionID = &decisionID
	}

	return response
}

func jsonObjectOrEmpty(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`{}`)
	}

	return raw
}

func respondRead(c *gin.Context, data any) {
	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeAgreementRetrieved,
		serdser.SuccessMessageAgreementRetrieved,
		data,
	)
}

func respondWrite(c *gin.Context, status int, data any) {
	serdser.Ser(
		c,
		status,
		serdser.SuccessCodeAgreementConfigured,
		serdser.SuccessMessageAgreementConfigured,
		data,
	)
}

func respondAccept(c *gin.Context, data outputResponse) {
	serdser.Ser(
		c,
		http.StatusOK,
		serdser.SuccessCodeAgreementAccepted,
		serdser.SuccessMessageAgreementAccepted,
		data,
	)
}

// respondDocument writes the stored PDF bytes without any envelope. The
// content is the immutable document; it is never cached by intermediaries.
func respondDocument(c *gin.Context, document agreementuc.Document) {
	contentType := document.ContentType
	if contentType == "" {
		contentType = "application/pdf"
	}

	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="agreement-%s.pdf"`, document.Agreement.ID))
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Document-Sha256", document.SHA256)
	c.Data(http.StatusOK, contentType, document.Content)
}

func templateIDParam(c *gin.Context) (model.AgreementTemplateID, bool) {
	id, err := model.ParseAgreementTemplateID(c.Param("template_id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("template_id")))

		return model.AgreementTemplateID{}, false
	}

	return id, true
}

func versionParam(c *gin.Context) (int, bool) {
	version, err := strconv.Atoi(c.Param("version"))
	if err != nil || version <= 0 {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("version")))

		return 0, false
	}

	return version, true
}

func agreementIDParam(c *gin.Context, name string) (model.AgreementID, bool) {
	id, err := model.ParseAgreementID(c.Param(name))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid(name)))

		return model.AgreementID{}, false
	}

	return id, true
}

func partnerIDParam(c *gin.Context) (model.BusinessPartnerID, bool) {
	id, err := model.ParseBusinessPartnerID(c.Param("business_partner_id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("business_partner_id")))

		return model.BusinessPartnerID{}, false
	}

	return id, true
}

func templateFilterFromQuery(c *gin.Context) (repo.AgreementTemplateListFilter, bool) {
	filter := repo.AgreementTemplateListFilter{
		AgreementType: model.AgreementType(c.Query("agreement_type")),
		Status:        model.AgreementTemplateStatus(c.Query("status")),
	}

	if filter.AgreementType != "" && !filter.AgreementType.IsValid() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("agreement_type")))

		return repo.AgreementTemplateListFilter{}, false
	}

	if filter.Status != "" && !filter.Status.IsValid() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("status")))

		return repo.AgreementTemplateListFilter{}, false
	}

	return filter, true
}

func statusFromQuery(c *gin.Context) (model.AgreementStatus, bool) {
	status := model.AgreementStatus(c.Query("status"))
	if status != "" && !status.IsValid() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("status")))

		return "", false
	}

	return status, true
}

func agreementFilterFromQuery(c *gin.Context) (repo.AgreementListFilter, bool) {
	status, ok := statusFromQuery(c)
	if !ok {
		return repo.AgreementListFilter{}, false
	}

	filter := repo.AgreementListFilter{
		AgreementType: model.AgreementType(c.Query("agreement_type")),
		Status:        status,
	}

	if filter.AgreementType != "" && !filter.AgreementType.IsValid() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("agreement_type")))

		return repo.AgreementListFilter{}, false
	}

	if raw := c.Query("merchant_profile_id"); raw != "" {
		id, err := model.ParseMerchantProfileID(raw)
		if err != nil || id.IsZero() {
			serdser.SerErr(c, cerr.InvalidArgument(errInvalid("merchant_profile_id")))

			return repo.AgreementListFilter{}, false
		}

		filter.MerchantProfileID = &id
	}

	if raw := c.Query("business_partner_id"); raw != "" {
		id, err := model.ParseBusinessPartnerID(raw)
		if err != nil || id.IsZero() {
			serdser.SerErr(c, cerr.InvalidArgument(errInvalid("business_partner_id")))

			return repo.AgreementListFilter{}, false
		}

		filter.BusinessPartnerID = &id
	}

	return filter, true
}

// authFromContext returns the trusted gateway authentication context.
func authFromContext(c *gin.Context) (permission.AuthContext, bool) {
	const op = "agreementrs.authFromContext"

	auth, ok := permission.FromContext(c.Request.Context())
	if !ok || auth.SubjectID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: authentication context missing", op)))

		return permission.AuthContext{}, false
	}

	return auth, true
}

// actorFromContext returns the authenticated subject recorded as the actor or
// signer. It never comes from a request body.
func actorFromContext(c *gin.Context) (model.SubjectID, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return model.SubjectID{}, false
	}

	return auth.SubjectID, true
}

// merchantFromContext returns the Merchant Service merchant resolved by the
// gateway for this request. The agreement signer stays the authenticated
// subject; the merchant is never read from the path or body.
func merchantFromContext(c *gin.Context) (model.ExternalMerchantID, bool) {
	const op = "agreementrs.merchantFromContext"

	workspace, ok := permission.MerchantWorkspaceFromContext(c.Request.Context())
	if !ok || workspace.MerchantID.IsZero() {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("%s: merchant workspace missing", op)))

		return model.ExternalMerchantID{}, false
	}

	return workspace.MerchantID, true
}

func lifecycleInput(c *gin.Context) (agreementuc.LifecycleInput, bool) {
	auth, ok := authFromContext(c)
	if !ok {
		return agreementuc.LifecycleInput{}, false
	}

	agreementID, ok := agreementIDParam(c, "agreement_id")
	if !ok {
		return agreementuc.LifecycleInput{}, false
	}

	var req lifecycleRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return agreementuc.LifecycleInput{}, false
	}

	return agreementuc.LifecycleInput{
		CommandID:   req.CommandID,
		AgreementID: agreementID,
		Actor:       auth.SubjectID,
		TenantID:    auth.TenantID,
		ContextID:   auth.ContextID,
		ReasonCodes: req.ReasonCodes,
	}, true
}

func acceptInput(c *gin.Context, agreementID model.AgreementID) (agreementuc.AcceptInput, bool) {
	signer, ok := actorFromContext(c)
	if !ok {
		return agreementuc.AcceptInput{}, false
	}

	var req acceptRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return agreementuc.AcceptInput{}, false
	}

	return agreementuc.AcceptInput{
		CommandID:       req.CommandID,
		AgreementID:     agreementID,
		Signer:          signer,
		DocumentSHA256:  req.DocumentSHA256,
		TemplateVersion: req.TemplateVersion,
	}, true
}

type submitAuthorityRequest struct {
	CommandID         uuid.UUID                 `json:"command_id" binding:"required"`
	Signer            model.SubjectID           `json:"signer_subject_id" swaggertype:"string" format:"uuid"`
	PartyType         model.AgreementPartyType  `json:"party_type"`
	PartyID           uuid.UUID                 `json:"party_id" binding:"required" swaggertype:"string" format:"uuid"`
	Scope             model.SigningScope        `json:"scope"`
	Title             string                    `json:"title"`
	ValidFrom         time.Time                 `json:"valid_from"`
	ValidTo           *time.Time                `json:"valid_until"`
	EvidenceSource    string                    `json:"evidence_source"`
	EvidenceReference string                    `json:"evidence_reference"`
	EvidencePDF       []byte                    `json:"evidence_pdf_base64"`
	SupersedesID      *model.SigningAuthorityID `json:"supersedes_signing_authority_id" swaggertype:"string" format:"uuid"`
}

type reviewAuthorityRequest struct {
	CommandID uuid.UUID `json:"command_id" binding:"required" swaggertype:"string" format:"uuid"`
}

func authorityIDParam(c *gin.Context) (model.SigningAuthorityID, bool) {
	id, err := model.ParseSigningAuthorityID(c.Param("signing_authority_id"))
	if err != nil || id.IsZero() {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("signing_authority_id")))
		return model.SigningAuthorityID{}, false
	}

	return id, true
}

func toActivateMasterInput(c *gin.Context) (agreementuc.ActivateMerchantMasterInput, bool) {
	id, ok := agreementIDParam(c, "agreement_id")
	if !ok {
		return agreementuc.ActivateMerchantMasterInput{}, false
	}

	var req activateMasterRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return agreementuc.ActivateMerchantMasterInput{}, false
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return agreementuc.ActivateMerchantMasterInput{}, false
	}

	return agreementuc.ActivateMerchantMasterInput{
		CommandID: command, AgreementID: id, ConsentCommandID: req.ConsentCommandID,
	}, true
}

func toActivatePointAnnexInput(c *gin.Context) (agreementuc.ActivatePointAnnexInput, bool) {
	id, ok := agreementIDParam(c, "agreement_id")
	if !ok {
		return agreementuc.ActivatePointAnnexInput{}, false
	}

	var req activateMasterRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return agreementuc.ActivatePointAnnexInput{}, false
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return agreementuc.ActivatePointAnnexInput{}, false
	}

	return agreementuc.ActivatePointAnnexInput{
		CommandID: command, AgreementID: id, ConsentCommandID: req.ConsentCommandID,
	}, true
}

func toActivateTemplateInput(c *gin.Context) (agreementuc.ActivateTemplateInput, bool) {
	templateID, ok := templateIDParam(c)
	if !ok {
		return agreementuc.ActivateTemplateInput{}, false
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return agreementuc.ActivateTemplateInput{}, false
	}

	var req activateTemplateRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return agreementuc.ActivateTemplateInput{}, false
	}

	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return agreementuc.ActivateTemplateInput{}, false
	}

	auth, _ := permission.FromContext(c.Request.Context())

	return agreementuc.ActivateTemplateInput{
		CommandID:  commandID,
		Scope:      auth,
		Actor:      actor,
		TemplateID: templateID,
		Version:    req.Version,
	}, true
}

func toCreateTemplateInput(c *gin.Context) (agreementuc.CreateTemplateInput, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return agreementuc.CreateTemplateInput{}, false
	}

	var req createTemplateRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return agreementuc.CreateTemplateInput{}, false
	}

	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return agreementuc.CreateTemplateInput{}, false
	}

	auth, _ := permission.FromContext(c.Request.Context())

	return agreementuc.CreateTemplateInput{
		CommandID:     commandID,
		Scope:         auth,
		Code:          req.Code,
		AgreementType: req.AgreementType,
		Name:          req.Name,
		Actor:         actor,
	}, true
}

func toCreateVersionInput(c *gin.Context) (agreementuc.CreateVersionInput, bool) {
	templateID, ok := templateIDParam(c)
	if !ok {
		return agreementuc.CreateVersionInput{}, false
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return agreementuc.CreateVersionInput{}, false
	}

	var req createVersionRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return agreementuc.CreateVersionInput{}, false
	}

	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return agreementuc.CreateVersionInput{}, false
	}

	auth, _ := permission.FromContext(c.Request.Context())

	return agreementuc.CreateVersionInput{
		CommandID:  commandID,
		Scope:      auth,
		TemplateID: templateID,
		HTMLBody:   req.HTMLBody,
		Actor:      actor,
	}, true
}

func toIssueMasterInput(c *gin.Context) (agreementuc.GenerateMerchantMasterInput, bool) {
	var req issueMasterRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return agreementuc.GenerateMerchantMasterInput{}, false
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return agreementuc.GenerateMerchantMasterInput{}, false
	}

	return agreementuc.GenerateMerchantMasterInput{
		CommandID: command, MerchantID: req.MerchantID, DraftID: req.DraftID,
		DraftRevision: req.DraftRevision, TemplateCode: req.TemplateCode,
	}, true
}

func toIssuePointAnnexInput(c *gin.Context) (agreementuc.IssuePointAnnexInput, bool) {
	id, ok := agreementIDParam(c, "agreement_id")
	if !ok {
		return agreementuc.IssuePointAnnexInput{}, false
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return agreementuc.IssuePointAnnexInput{}, false
	}

	return agreementuc.IssuePointAnnexInput{CommandID: command, DraftID: id}, true
}

func toPreviewTemplateInput(c *gin.Context) (agreementuc.TemplatePreviewInput, bool) {
	const op = "agreementrs.resource.previewTemplate"
	var in templatePreviewRequest
	// Bound the incoming JSON before binding, including whitespace and escaped
	// data. The use case still bounds the decoded template and rendered HTML.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
	if err := c.ShouldBindWith(&in, binding.JSON); err != nil {
		serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("%s: invalid template preview input", op)))
		return agreementuc.TemplatePreviewInput{}, false
	}

	return agreementuc.TemplatePreviewInput{
		Type: in.AgreementType, TemplateCode: in.TemplateCode, Version: in.Version, HTMLBody: in.HTMLBody,
	}, true
}

func toPublishVersionInput(c *gin.Context) (agreementuc.PublishVersionInput, bool) {
	templateID, ok := templateIDParam(c)
	if !ok {
		return agreementuc.PublishVersionInput{}, false
	}

	version, ok := versionParam(c)
	if !ok {
		return agreementuc.PublishVersionInput{}, false
	}

	actor, ok := actorFromContext(c)
	if !ok {
		return agreementuc.PublishVersionInput{}, false
	}

	commandID, ok := serdser.RequireCommandID(c)
	if !ok {
		return agreementuc.PublishVersionInput{}, false
	}

	auth, _ := permission.FromContext(c.Request.Context())

	return agreementuc.PublishVersionInput{
		CommandID:  commandID,
		Scope:      auth,
		TemplateID: templateID,
		Version:    version,
		Actor:      actor,
	}, true
}

func toReservePointAnnexInput(c *gin.Context) (agreementuc.ReservePointAnnexDraftInput, bool) {
	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return agreementuc.ReservePointAnnexDraftInput{}, false
	}

	var req reservePointAnnexRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return agreementuc.ReservePointAnnexDraftInput{}, false
	}

	return agreementuc.ReservePointAnnexDraftInput{
		CommandID: command, TemplateCode: req.TemplateCode, MasterID: req.MasterID, ExpectedApproval: req.ExpectedApproval,
		Scope: model.PointEligibilityScope{
			MerchantProfileID: req.MerchantProfileID, AcceptancePointID: req.PointID, PlanID: req.PlanID, PlanVersionID: req.PlanVersionID,
		},
	}, true
}

func toReviewSigningAuthorityInput(c *gin.Context) (agreementuc.ReviewAuthorityInput, bool) {
	id, ok := authorityIDParam(c)
	if !ok {
		return agreementuc.ReviewAuthorityInput{}, false
	}

	var body reviewAuthorityRequest
	if !serdser.Bind(c, &body, binding.JSON) {
		return agreementuc.ReviewAuthorityInput{}, false
	}

	return agreementuc.ReviewAuthorityInput{
		AuthorityID: id, CommandID: body.CommandID, Action: agreementuc.SigningAuthorityAction(c.Param("action")),
	}, true
}

func toSubmitSigningAuthorityInput(c *gin.Context) (agreementuc.SubmitAuthorityInput, bool) {
	const maxJSON = (agreementuc.MaxSigningAuthorityEvidenceBytes+2)/3*4 + 128<<10
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxJSON)
	var body submitAuthorityRequest
	if !serdser.Bind(c, &body, binding.JSON) {
		return agreementuc.SubmitAuthorityInput{}, false
	}

	return agreementuc.SubmitAuthorityInput{
		CommandID: body.CommandID, Signer: body.Signer, PartyType: body.PartyType, PartyID: body.PartyID, Scope: body.Scope,
		Title: body.Title, ValidFrom: body.ValidFrom, ValidTo: body.ValidTo, EvidenceSource: body.EvidenceSource,
		EvidenceReference: body.EvidenceReference, EvidenceDocument: body.EvidencePDF, SupersedesID: body.SupersedesID,
	}, true
}

func toConsentInput(c *gin.Context) (model.ExternalMerchantID, uuid.UUID, model.PointTermsAcknowledgment, bool) {
	merchantID, ok := merchantFromContext(c)
	if !ok {
		return model.ExternalMerchantID{}, uuid.Nil, model.PointTermsAcknowledgment{}, false
	}

	id, ok := agreementIDParam(c, "agreement_id")
	if !ok {
		return model.ExternalMerchantID{}, uuid.Nil, model.PointTermsAcknowledgment{}, false
	}

	var req acceptMasterRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return model.ExternalMerchantID{}, uuid.Nil, model.PointTermsAcknowledgment{}, false
	}

	command, ok := serdser.RequireCommandID(c)
	if !ok {
		return model.ExternalMerchantID{}, uuid.Nil, model.PointTermsAcknowledgment{}, false
	}

	return merchantID, command, model.PointTermsAcknowledgment{
		AgreementID: id, Accepted: req.Accepted, TemplateID: req.TemplateID, TemplateVersion: req.TemplateVersion,
		DocumentSHA256: req.DocumentSHA256,
	}, true
}

func toMasterReceiptResponse(r model.MerchantOnboardingConsent) masterReceiptResponse {
	return masterReceiptResponse{
		CommandID: r.CommandID, AgreementID: r.Agreement.ID, TemplateID: r.Agreement.TemplateID,
		TemplateVersion: r.Agreement.TemplateVersion, DocumentSHA256: r.Agreement.DocumentSHA256,
		AcknowledgedAt: r.AcknowledgedAt,
	}
}

func toPointAnnexDraftResponse(out agreementuc.ReservePointAnnexDraftOutput) pointAnnexDraftResponse {
	return pointAnnexDraftResponse{ID: out.ID}
}

func toArtifactInspectionResponse(out agreementuc.ArtifactInspection) artifactInspectionResponse {
	return artifactInspectionResponse{Status: string(out.Status), OlderReservation: out.OlderReservation}
}

func toMasterDocuments(items []model.Agreement) []masterDocumentResponse {
	out := make([]masterDocumentResponse, 0, len(items))
	for _, item := range items {
		out = append(out, masterDocument(item))
	}
	return out
}

type signingAuthorityResponse struct {
	ID                model.SigningAuthorityID     `json:"id"`
	SubjectID         model.SubjectID              `json:"signer_subject_id"`
	PartyType         model.AgreementPartyType     `json:"party_type"`
	PartyID           uuid.UUID                    `json:"party_id"`
	Title             string                       `json:"title" i18n:"verbatim"`
	AuthorityScope    string                       `json:"authority_scope"`
	Scope             json.RawMessage              `json:"scope" swaggertype:"object"`
	EvidenceSHA256    string                       `json:"evidence_sha256,omitempty"`
	EvidenceSource    string                       `json:"evidence_source,omitempty"`
	SubmittedBy       *model.SubjectID             `json:"submitted_by,omitempty"`
	ValidatedBy       *model.SubjectID             `json:"validated_by,omitempty"`
	ValidatedAt       *time.Time                   `json:"validated_at,omitempty"`
	SupersedesID      *model.SigningAuthorityID    `json:"supersedes_signing_authority_id,omitempty"`
	ValidFrom         time.Time                    `json:"valid_from"`
	ValidTo           *time.Time                   `json:"valid_until,omitempty"`
	EvidenceReference string                       `json:"evidence_reference"`
	Status            model.SigningAuthorityStatus `json:"status"`
	ReviewedBy        *model.SubjectID             `json:"reviewed_by,omitempty"`
	ReviewedAt        *time.Time                   `json:"reviewed_at,omitempty"`
	LastDecisionID    *model.DecisionID            `json:"last_decision_id,omitempty"`
	CreatedAt         time.Time                    `json:"created_at"`
	UpdatedAt         time.Time                    `json:"updated_at"`
}

func toSigningAuthorityResponse(out model.SigningAuthority) signingAuthorityResponse {
	return signingAuthorityResponse{
		ID:                out.ID,
		SubjectID:         out.SubjectID,
		PartyType:         out.PartyType,
		PartyID:           out.PartyID,
		Title:             out.Title,
		AuthorityScope:    out.AuthorityScope,
		Scope:             out.Scope,
		EvidenceSHA256:    out.EvidenceSHA256,
		EvidenceSource:    out.EvidenceSource,
		SubmittedBy:       out.SubmittedBy,
		ValidatedBy:       out.ValidatedBy,
		ValidatedAt:       out.ValidatedAt,
		SupersedesID:      out.SupersedesID,
		ValidFrom:         out.ValidFrom,
		ValidTo:           out.ValidTo,
		EvidenceReference: out.EvidenceReference,
		Status:            out.Status,
		ReviewedBy:        out.ReviewedBy,
		ReviewedAt:        out.ReviewedAt,
		LastDecisionID:    out.LastDecisionID,
		CreatedAt:         out.CreatedAt,
		UpdatedAt:         out.UpdatedAt,
	}
}

func toSigningAuthorityResponses(out []model.SigningAuthority) []signingAuthorityResponse {
	if out == nil {
		return nil
	}
	return serdser.MapSlice(out, toSigningAuthorityResponse)
}

func toGenerateInput(c *gin.Context) (agreementuc.GenerateInput, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return agreementuc.GenerateInput{}, false
	}

	var req generateRequest
	if !serdser.Bind(c, &req, binding.JSON) {
		return agreementuc.GenerateInput{}, false
	}

	return req.input(actor), true
}

func signingAuthorityHistoryParams(c *gin.Context) (model.AgreementPartyType, uuid.UUID, bool) {
	partyID, err := uuid.Parse(c.Query("party_id"))
	if err != nil {
		serdser.SerErr(c, cerr.InvalidArgument(errInvalid("party_id")))
		return "", uuid.Nil, false
	}

	return model.AgreementPartyType(c.Query("party_type")), partyID, true
}

func artifactInspectionParams(c *gin.Context) (model.AgreementID, time.Time, bool) {
	const op = "agreementrs.resource.inspectArtifact"
	id, ok := agreementIDParam(c, "agreement_id")
	if !ok {
		return model.AgreementID{}, time.Time{}, false
	}

	var olderThan time.Time
	if raw, present := c.GetQuery("older_than"); present {
		var err error
		olderThan, err = time.Parse(time.RFC3339, raw)
		if err != nil {
			serdser.SerErr(c, cerr.InvalidArgument(fmt.Errorf("%s: older_than must be RFC3339", op)))
			return model.AgreementID{}, time.Time{}, false
		}
	}
	return id, olderThan, true
}

package policymanagementrs

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantprovisioning"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/gin/serdser"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

func result(c *gin.Context, data any, err error, write bool) {
	if err != nil {
		serdser.SerErr(c, err)
		return
	}

	if write {
		serdser.Ser(c, http.StatusOK, serdser.SuccessCodePolicyConfigured, serdser.SuccessMessagePolicyConfigured, data)
		return
	}

	serdser.Ser(c, http.StatusOK, serdser.SuccessCodePolicyRetrieved, serdser.SuccessMessagePolicyRetrieved, data)
}

func actor(c *gin.Context) (uuid.UUID, bool) {
	a, ok := permission.FromContext(c.Request.Context())
	if !ok {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("missing authentication context")))
		return uuid.Nil, false
	}

	id, err := uuid.Parse(a.SubjectID.String())
	if err != nil || id == uuid.Nil {
		serdser.SerErr(c, cerr.Unauthorized(fmt.Errorf("invalid actor")))
		return uuid.Nil, false
	}

	return id, true
}

func id(c *gin.Context, key string) (uuid.UUID, bool) {
	v, err := uuid.Parse(c.Param(key))
	if err != nil || v == uuid.Nil {
		invalid(c, fmt.Errorf("invalid %s", key))
		return uuid.Nil, false
	}

	return v, true
}

func page(c *gin.Context) (uuid.UUID, int, bool) {
	n, err := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if err != nil || n < 1 || n > 100 {
		invalid(c, fmt.Errorf("invalid limit"))
		return uuid.Nil, 0, false
	}

	var after uuid.UUID
	if raw := c.Query("after_id"); raw != "" {
		after, err = uuid.Parse(raw)
		if err != nil {
			invalid(c, fmt.Errorf("invalid after_id"))
			return uuid.Nil, 0, false
		}
	}

	return after, n, true
}

func bind(c *gin.Context, out any) bool {
	media, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || media != "application/json" {
		invalid(c, fmt.Errorf("application/json required"))
		return false
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 96<<10)
	trailing, err := serdser.DecodeStrictJSON(c.Request.Body, out)
	if trailing {
		invalid(c, fmt.Errorf("trailing JSON data"))
		return false
	}

	if err != nil {
		invalid(c, err)
		return false
	}

	return true
}

type definitionRequest struct {
	ID     uuid.UUID `json:"policy_id"`
	Family string    `json:"family_code"`
	Code   string    `json:"code"`
	Name   string    `json:"name"`
} // @name policymanagementrs.DefinitionRequestSchema

func toDefinitionInput(in definitionRequest) policymanagementuc.DefinitionInput {
	return policymanagementuc.DefinitionInput{
		ID:     in.ID,
		Family: in.Family,
		Code:   in.Code,
		Name:   in.Name,
	}
}

type versionRequest struct {
	CommandID        uuid.UUID       `json:"command_id,omitempty"`
	ID               uuid.UUID       `json:"policy_version_id"`
	Version          int             `json:"version"`
	Configuration    json.RawMessage `json:"configuration" swaggertype:"object"`
	Conditions       json.RawMessage `json:"conditions" swaggertype:"object"`
	ExpectedRevision int             `json:"expected_revision,omitempty"`
} // @name policymanagementrs.VersionRequestSchema

func toVersionInput(in versionRequest) policymanagementuc.VersionInput {
	return policymanagementuc.VersionInput{
		CommandID:        in.CommandID,
		ID:               in.ID,
		Version:          in.Version,
		Configuration:    in.Configuration,
		Conditions:       in.Conditions,
		ExpectedRevision: in.ExpectedRevision,
	}
}

type publishRequest struct {
	CommandID        uuid.UUID `json:"command_id,omitempty"`
	ExpectedRevision int       `json:"expected_revision"`
	Reason           string    `json:"reason"`
} // @name policymanagementrs.PublishRequestSchema

func toPublishInput(in publishRequest) policymanagementuc.PublishInput {
	return policymanagementuc.PublishInput{
		CommandID:        in.CommandID,
		ExpectedRevision: in.ExpectedRevision,
		Reason:           in.Reason,
	}
}

type assignmentRequest struct {
	Scope      string     `json:"scope,omitempty"`
	SubjectID  string     `json:"subject_id,omitempty"`
	ID         uuid.UUID  `json:"assignment_id"`
	VersionID  uuid.UUID  `json:"policy_version_id"`
	Priority   int        `json:"priority"`
	ValidFrom  time.Time  `json:"valid_from"`
	ValidUntil *time.Time `json:"valid_until,omitempty"`
	Reason     string     `json:"reason"`
} // @name policymanagementrs.AssignmentRequestSchema

func toAssignmentInput(in assignmentRequest) policymanagementuc.AssignmentInput {
	return policymanagementuc.AssignmentInput{
		Scope:      in.Scope,
		SubjectID:  in.SubjectID,
		ID:         in.ID,
		VersionID:  in.VersionID,
		Priority:   in.Priority,
		ValidFrom:  in.ValidFrom,
		ValidUntil: in.ValidUntil,
		Reason:     in.Reason,
	}
}

type reorderRequest struct {
	CommandID uuid.UUID `json:"command_id"`
	Family    string    `json:"family_code"`
	// Scope defaults to "global" when empty.
	Scope string `json:"scope,omitempty"`
	// SubjectID defaults to "*" for the global scope.
	SubjectID string               `json:"subject_id,omitempty"`
	Reason    string               `json:"reason"`
	Items     []reorderItemRequest `json:"items"`
} // @name policymanagementrs.ReorderRequestSchema

type expireRequest struct {
	CommandID  uuid.UUID `json:"command_id,omitempty"`
	ValidUntil time.Time `json:"valid_until"`
	Reason     string    `json:"reason"`
} // @name policymanagementrs.ExpireRequestSchema

func toExpireInput(in expireRequest) policymanagementuc.ExpireInput {
	return policymanagementuc.ExpireInput{
		CommandID:  in.CommandID,
		ValidUntil: in.ValidUntil,
		Reason:     in.Reason,
	}
}

type validateRequest struct {
	Configuration json.RawMessage `json:"configuration" swaggertype:"object"`
	Conditions    json.RawMessage `json:"conditions" swaggertype:"object"`
} // @name policymanagementrs.ValidateRequestSchema

func toValidateInput(in validateRequest) policymanagementuc.ValidateInput {
	return policymanagementuc.ValidateInput{
		Configuration: in.Configuration,
		Conditions:    in.Conditions,
	}
}

type simulationRequest struct {
	Facts         map[string]json.RawMessage   `json:"facts,omitempty" swaggertype:"object"`
	Configuration json.RawMessage              `json:"configuration" swaggertype:"object"`
	Conditions    json.RawMessage              `json:"conditions" swaggertype:"object"`
	Declaration   simulationDeclarationRequest `json:"declaration"`
} // @name policymanagementrs.SimulationRequestSchema

type runtimeSimulationRequest struct {
	Facts map[string]json.RawMessage `json:"facts,omitempty" swaggertype:"object"`
	// EvaluationAt selects which assignment intervals are effective. Zero uses
	// the injected clock.
	EvaluationAt time.Time `json:"evaluation_at,omitempty"`
	// Scopes are the applicable partitions from trusted domain facts.
	Scopes []runtimeScopeRequest `json:"scopes,omitempty"`
	// Draft overlays one hypothetical unpublished assignment into Scope/Subject.
	Draft *runtimeSimulationDraftRequest `json:"draft,omitempty"`
} // @name policymanagementrs.RuntimeSimulationRequestSchema

type reorderItemRequest struct {
	AssignmentID  uuid.UUID `json:"assignment_id"`
	ReplacementID uuid.UUID `json:"replacement_assignment_id"`
	Priority      int       `json:"priority"`
} // @name policymanagementrs.ReorderItemRequestSchema

type simulationDeclarationRequest struct {
	MaxAmountMinor  uint64         `json:"max_amount_minor"`
	MaxTenureMonths uint           `json:"max_tenure_months"`
	Currency        model.Currency `json:"currency"`
}

type runtimeSimulationDraftRequest struct {
	Scope         string          `json:"scope"`
	SubjectID     string          `json:"subject_id"`
	Priority      int             `json:"priority"`
	Configuration json.RawMessage `json:"configuration" swaggertype:"object"`
	Conditions    json.RawMessage `json:"conditions" swaggertype:"object"`
} // @name policymanagementrs.RuntimeSimulationDraftRequestSchema

type runtimeScopeRequest struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

func toReorderInput(in reorderRequest) policymanagementuc.ReorderInput {
	var items []policymanagementuc.ReorderItem
	if in.Items != nil {
		items = make([]policymanagementuc.ReorderItem, len(in.Items))
		for i, item := range in.Items {
			items[i] = policymanagementuc.ReorderItem{AssignmentID: item.AssignmentID, ReplacementID: item.ReplacementID, Priority: item.Priority}
		}
	}
	return policymanagementuc.ReorderInput{CommandID: in.CommandID, Family: in.Family, Scope: in.Scope, SubjectID: in.SubjectID, Reason: in.Reason, Items: items}
}

func toSimulationInput(in simulationRequest) policymanagementuc.SimulationInput {
	return policymanagementuc.SimulationInput{Facts: in.Facts, Configuration: in.Configuration, Conditions: in.Conditions, Declaration: policymanagementuc.SimulationDeclaration{MaxAmountMinor: in.Declaration.MaxAmountMinor, MaxTenureMonths: in.Declaration.MaxTenureMonths, Currency: in.Declaration.Currency}}
}

func toRuntimeSimulationInput(in runtimeSimulationRequest) policymanagementuc.RuntimeSimulationInput {
	var scopes []dynamicpolicy.Scope
	if in.Scopes != nil {
		scopes = make([]dynamicpolicy.Scope, len(in.Scopes))
		for i, scope := range in.Scopes {
			scopes[i] = dynamicpolicy.Scope{Type: scope.Type, ID: scope.ID}
		}
	}
	var draft *policymanagementuc.RuntimeSimulationDraft
	if in.Draft != nil {
		draft = &policymanagementuc.RuntimeSimulationDraft{Scope: in.Draft.Scope, SubjectID: in.Draft.SubjectID, Priority: in.Draft.Priority, Configuration: in.Draft.Configuration, Conditions: in.Draft.Conditions}
	}
	return policymanagementuc.RuntimeSimulationInput{Facts: in.Facts, EvaluationAt: in.EvaluationAt, Scopes: scopes, Draft: draft}
}

type managedPolicyResponse struct {
	ID        uuid.UUID `json:"id"`
	Family    string    `json:"family_code"`
	Code      string    `json:"code"`
	Name      string    `json:"name"`
	CreatedBy uuid.UUID `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

func toManagedPolicyResponse(in model.ManagedPolicy) managedPolicyResponse {
	return managedPolicyResponse{
		ID:        in.ID,
		Family:    in.Family,
		Code:      in.Code,
		Name:      in.Name,
		CreatedBy: in.CreatedBy,
		CreatedAt: in.CreatedAt,
	}
}

type managedPolicyVersionResponse struct {
	ID               uuid.UUID       `json:"id"`
	PolicyID         uuid.UUID       `json:"policy_id"`
	Version          int             `json:"version"`
	Revision         int             `json:"revision"`
	SchemaVersion    int             `json:"schema_version"`
	EvaluatorVersion string          `json:"evaluator_version"`
	Configuration    json.RawMessage `json:"configuration" swaggertype:"object"`
	Conditions       json.RawMessage `json:"conditions" swaggertype:"object"`
	CreatedBy        uuid.UUID       `json:"created_by"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
	UpdatedBy        uuid.UUID       `json:"updated_by"`
	PublishedAt      *time.Time      `json:"published_at"`
	PublishedBy      *uuid.UUID      `json:"published_by"`
}

func toManagedPolicyVersionResponse(in model.ManagedPolicyVersion) managedPolicyVersionResponse {
	return managedPolicyVersionResponse{
		ID:               in.ID,
		PolicyID:         in.PolicyID,
		Version:          in.Version,
		Revision:         in.Revision,
		SchemaVersion:    in.SchemaVersion,
		EvaluatorVersion: in.EvaluatorVersion,
		Configuration:    in.Configuration,
		Conditions:       in.Conditions,
		CreatedBy:        in.CreatedBy,
		CreatedAt:        in.CreatedAt,
		UpdatedAt:        in.UpdatedAt,
		UpdatedBy:        in.UpdatedBy,
		PublishedAt:      in.PublishedAt,
		PublishedBy:      in.PublishedBy,
	}
}

type managedPolicyAssignmentResponse struct {
	ID            uuid.UUID  `json:"id"`
	VersionID     uuid.UUID  `json:"policy_version_id"`
	Family        string     `json:"family_code"`
	PolicyID      string     `json:"policy_id"`
	PolicyVersion string     `json:"policy_version"`
	Scope         string     `json:"scope"`
	SubjectID     string     `json:"subject_id"`
	Priority      int        `json:"priority"`
	Reason        string     `json:"reason"`
	ValidFrom     time.Time  `json:"valid_from"`
	ValidUntil    *time.Time `json:"valid_until"`
	CreatedBy     string     `json:"created_by"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

func toManagedPolicyAssignmentResponse(in model.ManagedPolicyAssignment) managedPolicyAssignmentResponse {
	return managedPolicyAssignmentResponse{
		ID:            in.ID,
		VersionID:     in.VersionID,
		Family:        in.Family,
		PolicyID:      in.PolicyID,
		PolicyVersion: in.PolicyVersion,
		Scope:         in.Scope,
		SubjectID:     in.SubjectID,
		Priority:      in.Priority,
		Reason:        in.Reason,
		ValidFrom:     in.ValidFrom,
		ValidUntil:    in.ValidUntil,
		CreatedBy:     in.CreatedBy,
		CreatedAt:     in.CreatedAt,
		UpdatedAt:     in.UpdatedAt,
	}
}

type decisionReasonResponse struct {
	DecisionID  model.DecisionID `json:"decision_id"`
	Sequence    int              `json:"sequence"`
	Code        string           `json:"reason_code"`
	RuleCode    string           `json:"rule_code"`
	RuleVersion string           `json:"rule_version"`
	Outcome     string           `json:"evaluation_outcome"`
	Evidence    json.RawMessage  `json:"evidence" swaggertype:"object"`
	CreatedAt   time.Time        `json:"created_at"`
}

func toDecisionReasonResponse(in model.DecisionReason) decisionReasonResponse {
	return decisionReasonResponse{
		DecisionID:  in.DecisionID,
		Sequence:    in.Sequence,
		Code:        in.Code,
		RuleCode:    in.RuleCode,
		RuleVersion: in.RuleVersion,
		Outcome:     in.Outcome,
		Evidence:    in.Evidence,
		CreatedAt:   in.CreatedAt,
	}
}

type merchantSelfDeclarationResponse struct {
	MaxAmountMinor  uint64         `json:"max_amount_minor"`
	Currency        model.Currency `json:"currency"`
	MaxTenureMonths uint           `json:"max_tenure_months"`
}

func toMerchantSelfDeclarationResponse(in model.MerchantSelfDeclaration) merchantSelfDeclarationResponse {
	return merchantSelfDeclarationResponse{
		MaxAmountMinor:  in.MaxAmountMinor,
		Currency:        in.Currency,
		MaxTenureMonths: in.MaxTenureMonths,
	}
}

type familyDescriptionResponse struct {
	Code             string                    `json:"code"`
	SchemaVersion    int                       `json:"schema_version"`
	EvaluatorVersion string                    `json:"evaluator_version"`
	Schema           json.RawMessage           `json:"schema" swaggertype:"object"`
	Facts            map[string]condition.Kind `json:"facts"`
	Scopes           []string                  `json:"scopes"`
	// Composition is the code-owned selection strategy declared by the family
	// (first_match, collect_matches or deny_overrides). Admins cannot change it.
	Composition string `json:"composition"`
	// ScopePrecedence is the code-owned ranking of scopes from highest to lowest.
	// Admins manage priority only inside one scope/subject.
	ScopePrecedence []string `json:"scope_precedence"`
}

func toFamilyDescriptionResponse(in policymanagementuc.FamilyDescription) familyDescriptionResponse {
	return familyDescriptionResponse{
		Code:             in.Code,
		SchemaVersion:    in.SchemaVersion,
		EvaluatorVersion: in.EvaluatorVersion,
		Schema:           in.Schema,
		Facts:            in.Facts,
		Scopes:           in.Scopes,
		Composition:      in.Composition,
		ScopePrecedence:  in.ScopePrecedence,
	}
}

type simulationCandidateResponse struct {
	Reference string `json:"reference"`
	Matched   bool   `json:"matched"`
	Reason    string `json:"reason"`
}

func toSimulationCandidateResponse(in policymanagementuc.SimulationCandidate) simulationCandidateResponse {
	return simulationCandidateResponse{
		Reference: in.Reference,
		Matched:   in.Matched,
		Reason:    in.Reason,
	}
}

type simulationResultResponse struct {
	Family         string                             `json:"family_code"`
	Configuration  json.RawMessage                    `json:"configuration,omitempty" swaggertype:"object"`
	Mode           string                             `json:"mode"`
	Matched        bool                               `json:"matched"`
	Approved       bool                               `json:"approved"`
	Issues         []model.MerchantParticipationIssue `json:"issues,omitempty"`
	Terms          *termsResponse                     `json:"terms,omitempty"`
	Output         json.RawMessage                    `json:"output,omitempty" swaggertype:"object"`
	Examined       []simulationCandidateResponse      `json:"examined,omitempty"`
	SelectedReason string                             `json:"selected_reason,omitempty"`
}

func toSimulationResultResponse(in policymanagementuc.SimulationResult) simulationResultResponse {
	return simulationResultResponse{
		Family:         in.Family,
		Configuration:  in.Configuration,
		Mode:           in.Mode,
		Matched:        in.Matched,
		Approved:       in.Approved,
		Issues:         in.Issues,
		Terms:          serdser.MapOptional(in.Terms, toTermsResponse),
		Output:         in.Output,
		Examined:       serdser.MapSlice(in.Examined, toSimulationCandidateResponse),
		SelectedReason: in.SelectedReason,
	}
}

type simulationExaminedResponse struct {
	AssignmentID     string `json:"assignment_id,omitempty"`
	PolicyID         string `json:"policy_id,omitempty"`
	Version          string `json:"version,omitempty"`
	Scope            string `json:"scope"`
	SubjectID        string `json:"subject_id"`
	Priority         int    `json:"priority"`
	Matched          bool   `json:"matched"`
	Reason           string `json:"reason"`
	Status           string `json:"status"`
	SchemaVersion    int    `json:"schema_version"`
	EvaluatorVersion string `json:"evaluator_version"`
	Draft            bool   `json:"draft,omitempty"`
} // @name policymanagementrs.SimulationExaminedResponseSchema

func toSimulationExaminedResponse(in policymanagementuc.SimulationExamined) simulationExaminedResponse {
	return simulationExaminedResponse{
		AssignmentID:     in.AssignmentID,
		PolicyID:         in.PolicyID,
		Version:          in.Version,
		Scope:            in.Scope,
		SubjectID:        in.SubjectID,
		Priority:         in.Priority,
		Matched:          in.Matched,
		Reason:           in.Reason,
		Status:           in.Status,
		SchemaVersion:    in.SchemaVersion,
		EvaluatorVersion: in.EvaluatorVersion,
		Draft:            in.Draft,
	}
}

type simulationOutputResponse struct {
	AssignmentID string          `json:"assignment_id"`
	Output       json.RawMessage `json:"output,omitempty" swaggertype:"object"`
} // @name policymanagementrs.SimulationOutputResponseSchema

func toSimulationOutputResponse(in policymanagementuc.SimulationOutput) simulationOutputResponse {
	return simulationOutputResponse{
		AssignmentID: in.AssignmentID,
		Output:       in.Output,
	}
}

type runtimeSimulationResultResponse struct {
	Family          string                       `json:"family_code"`
	Composition     string                       `json:"composition"`
	ScopePrecedence []string                     `json:"scope_precedence"`
	Matched         []simulationExaminedResponse `json:"matched,omitempty"`
	NotMatched      []simulationExaminedResponse `json:"not_matched,omitempty"`
	Selected        []simulationExaminedResponse `json:"selected,omitempty"`
	Denied          bool                         `json:"denied"`
	SelectedReason  string                       `json:"selected_reason,omitempty"`
	Output          json.RawMessage              `json:"output,omitempty" swaggertype:"object"`
	Shadowed        []simulationExaminedResponse `json:"shadowed,omitempty"`
	NotEvaluated    []simulationExaminedResponse `json:"not_evaluated,omitempty"`
	NotEffective    []simulationExaminedResponse `json:"not_effective,omitempty"`
	Conflicts       []simulationExaminedResponse `json:"conflicts,omitempty"`
	Denials         []simulationExaminedResponse `json:"denials,omitempty"`
	Outputs         []simulationOutputResponse   `json:"outputs,omitempty"`
} // @name policymanagementrs.RuntimeSimulationResultResponseSchema

func toRuntimeSimulationResultResponse(in policymanagementuc.RuntimeSimulationResult) runtimeSimulationResultResponse {
	return runtimeSimulationResultResponse{
		Family:          in.Family,
		Composition:     in.Composition,
		ScopePrecedence: in.ScopePrecedence,
		Matched:         serdser.MapSlice(in.Matched, toSimulationExaminedResponse),
		NotMatched:      serdser.MapSlice(in.NotMatched, toSimulationExaminedResponse),
		Selected:        serdser.MapSlice(in.Selected, toSimulationExaminedResponse),
		Denied:          in.Denied,
		SelectedReason:  in.SelectedReason,
		Output:          in.Output,
		Shadowed:        serdser.MapSlice(in.Shadowed, toSimulationExaminedResponse),
		NotEvaluated:    serdser.MapSlice(in.NotEvaluated, toSimulationExaminedResponse),
		NotEffective:    serdser.MapSlice(in.NotEffective, toSimulationExaminedResponse),
		Conflicts:       serdser.MapSlice(in.Conflicts, toSimulationExaminedResponse),
		Denials:         serdser.MapSlice(in.Denials, toSimulationExaminedResponse),
		Outputs:         serdser.MapSlice(in.Outputs, toSimulationOutputResponse),
	}
}

type termsResponse struct {
	Limits           merchantSelfDeclarationResponse `json:"limits"`
	FundingModels    []model.FundingModel            `json:"funding_models"`
	SettlementModels []model.SettlementModel         `json:"settlement_models"`
	Currencies       []model.Currency                `json:"currencies"`
	RiskTier         model.RiskTier                  `json:"risk_tier"`
	Jurisdiction     model.Jurisdiction              `json:"jurisdiction"`
	CreditKinds      []model.CreditKind              `json:"credit_kinds"`
}

func toTermsResponse(in merchantprovisioning.Terms) termsResponse {
	return termsResponse{
		Limits:           toMerchantSelfDeclarationResponse(in.Limits),
		FundingModels:    in.FundingModels,
		SettlementModels: in.SettlementModels,
		Currencies:       in.Currencies,
		RiskTier:         in.RiskTier,
		Jurisdiction:     in.Jurisdiction,
		CreditKinds:      in.CreditKinds,
	}
}

type validationResponse struct {
	Valid bool `json:"valid"`
}

func parseAssignmentInput(c *gin.Context) (policymanagementuc.AssignmentInput, bool) {
	var req assignmentRequest
	if !bind(c, &req) {
		return policymanagementuc.AssignmentInput{}, false
	}

	in := toAssignmentInput(req)

	return in, true
}

func parseDefinitionInput(c *gin.Context) (policymanagementuc.DefinitionInput, bool) {
	var req definitionRequest
	if !bind(c, &req) {
		return policymanagementuc.DefinitionInput{}, false
	}

	in := toDefinitionInput(req)

	return in, true
}

func parseVersionInput(c *gin.Context) (policymanagementuc.VersionInput, bool) {
	var req versionRequest
	if !bind(c, &req) {
		return policymanagementuc.VersionInput{}, false
	}

	in := toVersionInput(req)

	return in, true
}

func parseExpireInput(c *gin.Context) (policymanagementuc.ExpireInput, bool) {
	var req expireRequest
	if !bind(c, &req) {
		return policymanagementuc.ExpireInput{}, false
	}

	in := toExpireInput(req)

	return in, true
}

func parsePublishInput(c *gin.Context) (policymanagementuc.PublishInput, bool) {
	var req publishRequest
	if !bind(c, &req) {
		return policymanagementuc.PublishInput{}, false
	}

	in := toPublishInput(req)

	return in, true
}

func parseReorderInput(c *gin.Context) (policymanagementuc.ReorderInput, bool) {
	var req reorderRequest
	if !bind(c, &req) {
		return policymanagementuc.ReorderInput{}, false
	}

	in := toReorderInput(req)

	return in, true
}

func parseSimulationInput(c *gin.Context) (string, policymanagementuc.SimulationInput, bool) {
	var req simulationRequest
	if !bind(c, &req) {
		return "", policymanagementuc.SimulationInput{}, false
	}

	in := toSimulationInput(req)

	return c.Param("family_code"), in, true
}

func parseRuntimeSimulationInput(c *gin.Context) (string, policymanagementuc.RuntimeSimulationInput, bool) {
	var req runtimeSimulationRequest
	if !bind(c, &req) {
		return "", policymanagementuc.RuntimeSimulationInput{}, false
	}

	in := toRuntimeSimulationInput(req)

	return c.Param("family_code"), in, true
}

func parseValidateInput(c *gin.Context) (string, policymanagementuc.ValidateInput, bool) {
	var req validateRequest
	if !bind(c, &req) {
		return "", policymanagementuc.ValidateInput{}, false
	}

	in := toValidateInput(req)

	return c.Param("family_code"), in, true
}

func toValidationResponse(err error) validationResponse { return validationResponse{Valid: err == nil} }

func versionListParams(c *gin.Context) (uuid.UUID, int, int, bool) {
	p, ok := id(c, "policy_id")
	if !ok {
		return uuid.Nil, 0, 0, false
	}

	a, e := strconv.Atoi(c.DefaultQuery("after_version", "0"))
	n, err := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if e != nil || err != nil || a < 0 || n < 1 || n > 100 {
		invalid(c, fmt.Errorf("invalid version page"))
		return uuid.Nil, 0, 0, false
	}

	return p, a, n, true
}

func toManagedPolicyAssignmentResponses(in []model.ManagedPolicyAssignment) []managedPolicyAssignmentResponse {
	return serdser.MapSlice(in, toManagedPolicyAssignmentResponse)
}

func toManagedPolicyVersionResponses(in []model.ManagedPolicyVersion) []managedPolicyVersionResponse {
	return serdser.MapSlice(in, toManagedPolicyVersionResponse)
}

func toManagedPolicyResponses(in []model.ManagedPolicy) []managedPolicyResponse {
	return serdser.MapSlice(in, toManagedPolicyResponse)
}

func toFamilyDescriptionResponses(in []policymanagementuc.FamilyDescription) []familyDescriptionResponse {
	return serdser.MapSlice(in, toFamilyDescriptionResponse)
}

func toDecisionReasonResponses(in []model.DecisionReason) []decisionReasonResponse {
	return serdser.MapSlice(in, toDecisionReasonResponse)
}

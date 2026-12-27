package policymanagementrs

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

type definitionRequest struct {
	ID     uuid.UUID `json:"id"`
	Family string    `json:"family"`
	Code   string    `json:"code"`
	Name   string    `json:"name"`
}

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
	ID               uuid.UUID       `json:"id"`
	Version          int             `json:"version"`
	Configuration    json.RawMessage `json:"configuration"`
	Conditions       json.RawMessage `json:"conditions"`
	ExpectedRevision int             `json:"expected_revision,omitempty"`
}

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
}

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
	ID         uuid.UUID  `json:"id"`
	VersionID  uuid.UUID  `json:"version_id"`
	Priority   int        `json:"priority"`
	ValidFrom  time.Time  `json:"valid_from"`
	ValidUntil *time.Time `json:"valid_until,omitempty"`
	Reason     string     `json:"reason"`
}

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
	Family    string    `json:"family"`
	// Scope defaults to "global" when empty.
	Scope string `json:"scope,omitempty"`
	// SubjectID defaults to "*" for the global scope.
	SubjectID string               `json:"subject_id,omitempty"`
	Reason    string               `json:"reason"`
	Items     []reorderItemRequest `json:"items"`
}

type expireRequest struct {
	CommandID  uuid.UUID `json:"command_id,omitempty"`
	ValidUntil time.Time `json:"valid_until"`
	Reason     string    `json:"reason"`
}

func toExpireInput(in expireRequest) policymanagementuc.ExpireInput {
	return policymanagementuc.ExpireInput{
		CommandID:  in.CommandID,
		ValidUntil: in.ValidUntil,
		Reason:     in.Reason,
	}
}

type validateRequest struct {
	Configuration json.RawMessage `json:"configuration"`
	Conditions    json.RawMessage `json:"conditions"`
}

func toValidateInput(in validateRequest) policymanagementuc.ValidateInput {
	return policymanagementuc.ValidateInput{
		Configuration: in.Configuration,
		Conditions:    in.Conditions,
	}
}

type simulationRequest struct {
	Facts         map[string]json.RawMessage   `json:"facts,omitempty"`
	Configuration json.RawMessage              `json:"configuration"`
	Conditions    json.RawMessage              `json:"conditions"`
	Declaration   simulationDeclarationRequest `json:"declaration"`
}

type runtimeSimulationRequest struct {
	Facts map[string]json.RawMessage `json:"facts,omitempty" swaggertype:"object"`
	// EvaluationAt selects which assignment intervals are effective. Zero uses
	// the injected clock.
	EvaluationAt time.Time `json:"evaluation_at,omitempty"`
	// Scopes are the applicable partitions from trusted domain facts.
	Scopes []runtimeScopeRequest `json:"scopes,omitempty"`
	// Draft overlays one hypothetical unpublished assignment into Scope/Subject.
	Draft *runtimeSimulationDraftRequest `json:"draft,omitempty"`
}

type reorderItemRequest struct {
	AssignmentID  uuid.UUID `json:"assignment_id"`
	ReplacementID uuid.UUID `json:"replacement_id"`
	Priority      int       `json:"priority"`
}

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
}

type runtimeScopeRequest struct{ Type, ID string }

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

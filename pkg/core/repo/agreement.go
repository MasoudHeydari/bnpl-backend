package repo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// AgreementTemplateListFilter narrows an agreement template listing.
type AgreementTemplateListFilter struct {
	// AgreementType keeps only templates of this type when set.
	AgreementType model.AgreementType

	// Status keeps only templates in this status when set.
	Status model.AgreementTemplateStatus
}

// AgreementListFilter narrows an agreement listing.
type AgreementListFilter struct {
	// AgreementType keeps only agreements of this type when set.
	AgreementType model.AgreementType

	// Status keeps only agreements in this status when set.
	Status model.AgreementStatus

	// MerchantProfileID keeps only agreements of this merchant when set.
	MerchantProfileID *model.MerchantProfileID

	// BusinessPartnerID keeps only agreements of this business partner when set.
	BusinessPartnerID *model.BusinessPartnerID
}

// CreateAgreementTemplateParams carries the facts of a new template.
type CreateAgreementTemplateParams struct {
	// Code is the unique, stable machine code.
	Code string

	// AgreementType is the legal purpose of agreements built from the template.
	AgreementType model.AgreementType

	// Name is the human-readable name.
	Name string

	// Status is the initial lifecycle status.
	Status model.AgreementTemplateStatus

	// CreatedBy is the administrator creating the template.
	CreatedBy model.SubjectID

	// CreatedAt is the creation time.
	CreatedAt time.Time
}

// CreateAgreementTemplateVersionParams carries the facts of a new draft version.
type CreateAgreementTemplateVersionParams struct {
	// TemplateID is the owning template.
	TemplateID model.AgreementTemplateID

	// HTMLBody is the versioned HTML used by the PDF renderer.
	HTMLBody string

	// CreatedBy is the administrator creating the version.
	CreatedBy model.SubjectID

	// CreatedAt is the creation time.
	CreatedAt time.Time
}

// CreateAgreementParams carries the facts of a new agreement.
type CreateAgreementParams struct {
	AcceptancePointID  *model.MerchantAcceptancePointID
	MasterAgreementID  *model.AgreementID
	AnnexPlanID        *model.FinancingPlanID
	AnnexPlanVersionID *model.FinancingPlanVersionID

	// Origin is only the application's scheduling provenance. A manual Point
	// reservation without explicit origin may capture an unambiguous seal.
	OnboardingOriginDraftID       *model.MerchantOnboardingDraftID
	OnboardingOriginDraftRevision *int64
	// AgreementType is the legal purpose of the agreement.
	AgreementType model.AgreementType

	// TemplateID and TemplateVersion identify the published template body.
	TemplateID      model.AgreementTemplateID
	TemplateVersion int

	// PartyType tells which party FK is set.
	PartyType model.AgreementPartyType

	// MerchantProfileID is set exactly when PartyType is merchant.
	MerchantProfileID *model.MerchantProfileID

	// BusinessPartnerID is set exactly when PartyType is business_partner.
	BusinessPartnerID *model.BusinessPartnerID

	ChangeKind    model.AgreementChangeKind
	PredecessorID *model.AgreementID

	// Status is the initial lifecycle status.
	Status model.AgreementStatus

	// Generation fields link the pending draft to one command.
	GenerationCommandID   *uuid.UUID
	GenerationFingerprint string

	// PartySnapshot and TermsSnapshot freeze the party and terms facts.
	PartySnapshot json.RawMessage
	TermsSnapshot json.RawMessage

	// GuaranteedLimitMinor and GuaranteedLimitCurrency carry the guarantee
	// ceiling; the limit is zero for non-guarantee agreements.
	GuaranteedLimitMinor    uint64
	GuaranteedLimitCurrency model.Currency

	// ValidFrom and ValidTo bound the agreement.
	ValidFrom *time.Time
	ValidTo   *time.Time

	// RequiredAcceptanceCount is the number of distinct signers required.
	RequiredAcceptanceCount int

	// CreatedBy is the administrator creating the agreement.
	CreatedBy model.SubjectID

	// CreatedAt is the creation time.
	CreatedAt time.Time
}

// UpdateAgreementTermsParams carries the editable commercial terms of an agreement.
type UpdateAgreementTermsParams struct {
	// ID identifies the agreement.
	ID model.AgreementID

	// PartySnapshot and TermsSnapshot freeze the party and terms facts.
	PartySnapshot json.RawMessage
	TermsSnapshot json.RawMessage

	// GuaranteedLimitMinor and GuaranteedLimitCurrency carry the guarantee ceiling.
	GuaranteedLimitMinor    uint64
	GuaranteedLimitCurrency model.Currency

	// ValidFrom and ValidTo bound the agreement.
	ValidFrom *time.Time
	ValidTo   *time.Time

	// RequiredAcceptanceCount is the number of distinct signers required.
	RequiredAcceptanceCount int

	// UpdatedAt is the modification time.
	UpdatedAt time.Time
}

// UpdateAgreementDocumentParams carries the rendered document evidence.
type UpdateAgreementDocumentParams struct {
	// ID identifies the agreement.
	ID model.AgreementID

	// DocumentStorageKey locates the rendered document in object storage.
	DocumentStorageKey string

	// DocumentSHA256 is the lowercase hex digest of the rendered document.
	DocumentSHA256 string

	// DocumentContentType is the media type of the rendered document.
	DocumentContentType string

	// UpdatedAt is the modification time.
	UpdatedAt time.Time
}

// AgreementQueryer defines read-only agreement, template, and acceptance operations.
type AgreementQueryer interface {
	// GetTemplateByID returns the template identified by id.
	GetTemplateByID(
		ctx context.Context,
		id model.AgreementTemplateID,
	) (model.AgreementTemplate, error)

	// GetTemplateByCode returns the template with the given unique code.
	GetTemplateByCode(
		ctx context.Context,
		code string,
	) (model.AgreementTemplate, error)

	// ListTemplates returns templates ordered by code. An empty result is not an error.
	ListTemplates(
		ctx context.Context,
		filter AgreementTemplateListFilter,
	) ([]model.AgreementTemplate, error)

	// GetTemplateVersion returns the template version with the given number.
	GetTemplateVersion(
		ctx context.Context,
		templateID model.AgreementTemplateID,
		version int,
	) (model.AgreementTemplateVersion, error)

	// ListTemplateVersions returns every version of a template ordered by
	// version number. An empty result is not an error.
	ListTemplateVersions(
		ctx context.Context,
		templateID model.AgreementTemplateID,
	) ([]model.AgreementTemplateVersion, error)

	// GetByID returns the agreement identified by id.
	GetByID(
		ctx context.Context,
		id model.AgreementID,
	) (model.Agreement, error)

	// List returns agreements matching the filter ordered by created_at DESC,
	// id DESC. An empty result is not an error.
	List(
		ctx context.Context,
		filter AgreementListFilter,
	) ([]model.Agreement, error)

	// FindEffectiveForMerchant returns the merchant's active agreement of the
	// given type whose validity window contains the instant. It reports
	// resource-not-found when none exists.
	FindEffectiveForMerchant(
		ctx context.Context,
		merchantProfileID model.MerchantProfileID,
		agreementType model.AgreementType,
		at time.Time,
	) (model.Agreement, error)

	// ListEffectiveForBusinessPartner returns the business partner's active
	// agreements of the given type whose validity window contains the instant.
	// An empty result is not an error.
	ListEffectiveForBusinessPartner(
		ctx context.Context,
		businessPartnerID model.BusinessPartnerID,
		agreementType model.AgreementType,
		at time.Time,
	) ([]model.Agreement, error)

	// ListAcceptances returns an agreement's acceptances ordered by accepted_at
	// ASC, id ASC. An empty result is not an error.
	ListAcceptances(
		ctx context.Context,
		agreementID model.AgreementID,
	) ([]model.AgreementAcceptance, error)
}

// AgreementConnQueryer exposes agreement operations on a connection.
type AgreementConnQueryer interface {
	// AgreementQueryer provides shared agreement query operations.
	AgreementQueryer
}

// AgreementTxQueryer exposes transaction-scoped agreement operations.
type AgreementTxQueryer interface {
	// AgreementQueryer provides shared agreement query operations.
	AgreementQueryer

	// CreateTemplate stores a new template inside the current transaction. A
	// duplicate code is reported as a conflict.
	CreateTemplate(
		ctx context.Context,
		params CreateAgreementTemplateParams,
	) (model.AgreementTemplate, error)

	// LockTemplateByID returns the template and locks it for state changes.
	// Version creation, publication, activation, and retirement lock it first.
	LockTemplateByID(
		ctx context.Context,
		id model.AgreementTemplateID,
	) (model.AgreementTemplate, error)

	// UpdateTemplateLifecycle changes name, status, and current version and
	// returns the updated row.
	UpdateTemplateLifecycle(
		ctx context.Context,
		id model.AgreementTemplateID,
		name string,
		status model.AgreementTemplateStatus,
		currentVersion int,
		updatedAt time.Time,
	) (model.AgreementTemplate, error)

	// CreateTemplateVersion stores the next draft version of a template. The
	// version number is allocated as max+1 and the caller must hold the
	// template lock.
	CreateTemplateVersion(
		ctx context.Context,
		params CreateAgreementTemplateVersionParams,
	) (model.AgreementTemplateVersion, error)

	// LockTemplateVersion returns one template version and locks it.
	LockTemplateVersion(
		ctx context.Context,
		templateID model.AgreementTemplateID,
		version int,
	) (model.AgreementTemplateVersion, error)

	// MarkTemplateVersionPublished records the one-time publication of a draft
	// version and returns the updated row. Publishing an already published
	// version is reported as a conflict.
	MarkTemplateVersionPublished(
		ctx context.Context,
		id model.AgreementTemplateVersionID,
		publishedAt time.Time,
		publishedBy model.SubjectID,
	) (model.AgreementTemplateVersion, error)

	// AppendMerchantOnboardingConsent records immutable V1 acknowledgment evidence.
	// The caller must fence the Merchant and agreement in this transaction.
	AppendMerchantOnboardingConsent(context.Context, model.MerchantOnboardingConsent) error
	// FindGoverningPointAnnexHeads reads the exact unsuperseded governing Annexes.
	FindGoverningPointAnnexHeads(context.Context, model.MerchantProfileID, model.MerchantAcceptancePointID, []model.FinancingPlanID) ([]model.Agreement, error)
	// GetByIDs reads exact documents in the caller's consistent snapshot.
	GetByIDs(context.Context, []model.AgreementID) ([]model.Agreement, error)
	// LockByIDs locks exact documents in canonical ID order.
	LockByIDs(context.Context, []model.AgreementID) ([]model.Agreement, error)
	// GetMerchantOnboardingConsentsByIDs reads only the requested immutable receipts.
	GetMerchantOnboardingConsentsByIDs(context.Context, []model.AgreementID) ([]model.MerchantOnboardingConsent, error)
	// GetMerchantOnboardingConsent returns the single verified V1 consent for the agreement.
	GetMerchantOnboardingConsent(context.Context, model.AgreementID) (model.MerchantOnboardingConsent, error)

	// GetGenerationByCommandID returns the durable draft for a generation command.
	GetGenerationByCommandID(context.Context, uuid.UUID) (model.Agreement, error)

	// Create stores a new agreement inside the current transaction.
	Create(
		ctx context.Context,
		params CreateAgreementParams,
	) (model.Agreement, error)

	// LockByID returns the agreement and locks it for state changes.
	LockByID(
		ctx context.Context,
		id model.AgreementID,
	) (model.Agreement, error)

	// FindGoverningHead returns the one activated, not-superseded head,
	// including expired and terminated history. Caller holds the party fence.
	FindGoverningHead(ctx context.Context, scope model.Agreement) (model.Agreement, error)

	// Supersede closes governance without removing legal history or amendments.
	Supersede(ctx context.Context, id model.AgreementID, at time.Time) error

	// UpdateStatus changes the lifecycle status and decision link and returns
	// the updated row.
	UpdateStatus(
		ctx context.Context,
		id model.AgreementID,
		status model.AgreementStatus,
		lastDecisionID *model.DecisionID,
		updatedAt time.Time,
	) (model.Agreement, error)

	// UpdateTerms changes the editable commercial terms and returns the updated row.
	UpdateTerms(
		ctx context.Context,
		params UpdateAgreementTermsParams,
	) (model.Agreement, error)

	// UpdateDocument records the rendered document evidence and returns the updated row.
	UpdateDocument(
		ctx context.Context,
		params UpdateAgreementDocumentParams,
	) (model.Agreement, error)

	// CreateAcceptance stores one signer acceptance. A second acceptance by the
	// same signer subject on the same agreement is reported as a conflict.
	CreateAcceptance(
		ctx context.Context,
		acceptance model.AgreementAcceptance,
	) (model.AgreementAcceptance, error)
}

// Agreement persists agreement templates, agreements, and signer acceptances.
type Agreement interface {
	// Conn binds the repository to a non-transactional connection scope.
	Conn(Conn) AgreementConnQueryer

	// Tx binds the repository to a transaction scope.
	Tx(Tx) AgreementTxQueryer
}

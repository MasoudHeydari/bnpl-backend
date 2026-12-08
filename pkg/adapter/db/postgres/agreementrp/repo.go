package agreementrp

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Verify Repo implements the core agreement repository contract.
var _ repo.Agreement = (*Repo)(nil)

// Repo is the PostgreSQL implementation of the agreement repository.
// It is stateless and safe for concurrent reuse.
type Repo struct{}

// New returns a stateless PostgreSQL agreement repository.
func New() *Repo {
	return &Repo{}
}

// Conn binds the repository to a non-transactional connection scope.
func (r *Repo) Conn(c repo.Conn) repo.AgreementConnQueryer {
	return connQueryer{Conn: postgres.MustConn(c)}
}

// Tx binds the repository to a transaction scope.
func (r *Repo) Tx(tx repo.Tx) repo.AgreementTxQueryer {
	return txQueryer{Tx: postgres.MustTx(tx)}
}

type connQueryer struct {
	*postgres.Conn
}

// Verify connQueryer implements the core agreement connection queryer contract.
var _ repo.AgreementConnQueryer = (*connQueryer)(nil)

type txQueryer struct {
	*postgres.Tx
}

// Verify txQueryer implements the core agreement transaction queryer contract.
var _ repo.AgreementTxQueryer = (*txQueryer)(nil)

// GetTemplateByID returns the template identified by id.
func (q connQueryer) GetTemplateByID(
	ctx context.Context,
	id model.AgreementTemplateID,
) (model.AgreementTemplate, error) {
	return GetTemplateByID(ctx, q.Conn, id)
}

// GetTemplateByCode returns the template with the given code.
func (q connQueryer) GetTemplateByCode(
	ctx context.Context,
	code string,
) (model.AgreementTemplate, error) {
	return GetTemplateByCode(ctx, q.Conn, code)
}

// ListTemplates returns templates ordered by code.
func (q connQueryer) ListTemplates(
	ctx context.Context,
	filter repo.AgreementTemplateListFilter,
) ([]model.AgreementTemplate, error) {
	return ListTemplates(ctx, q.Conn, filter)
}

// GetTemplateVersion returns one template version by number.
func (q connQueryer) GetTemplateVersion(
	ctx context.Context,
	templateID model.AgreementTemplateID,
	version int,
) (model.AgreementTemplateVersion, error) {
	return GetTemplateVersion(ctx, q.Conn, templateID, version)
}

// ListTemplateVersions returns every version of a template.
func (q connQueryer) ListTemplateVersions(
	ctx context.Context,
	templateID model.AgreementTemplateID,
) ([]model.AgreementTemplateVersion, error) {
	return ListTemplateVersions(ctx, q.Conn, templateID)
}

// GetByID returns the agreement identified by id.
func (q connQueryer) GetByID(
	ctx context.Context,
	id model.AgreementID,
) (model.Agreement, error) {
	return GetByID(ctx, q.Conn, id)
}

// List returns agreements matching the filter.
func (q connQueryer) List(
	ctx context.Context,
	filter repo.AgreementListFilter,
) ([]model.Agreement, error) {
	return List(ctx, q.Conn, filter)
}

// FindEffectiveForMerchant returns the merchant's effective agreement.
func (q connQueryer) FindEffectiveForMerchant(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	agreementType model.AgreementType,
	at time.Time,
) (model.Agreement, error) {
	return FindEffectiveForMerchant(
		ctx,
		q.Conn,
		merchantProfileID,
		agreementType,
		at,
	)
}

// ListEffectiveForBusinessPartner returns the business partner's effective agreements.
func (q connQueryer) ListEffectiveForBusinessPartner(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
	agreementType model.AgreementType,
	at time.Time,
) ([]model.Agreement, error) {
	return ListEffectiveForBusinessPartner(
		ctx,
		q.Conn,
		businessPartnerID,
		agreementType,
		at,
	)
}

// ListAcceptances returns an agreement's acceptances.
func (q connQueryer) ListAcceptances(
	ctx context.Context,
	agreementID model.AgreementID,
) ([]model.AgreementAcceptance, error) {
	return ListAcceptances(ctx, q.Conn, agreementID)
}

// GetTemplateByID returns the template identified by id.
func (q txQueryer) GetTemplateByID(
	ctx context.Context,
	id model.AgreementTemplateID,
) (model.AgreementTemplate, error) {
	return GetTemplateByID(ctx, q.Tx, id)
}

// GetTemplateByCode returns the template with the given code.
func (q txQueryer) GetTemplateByCode(
	ctx context.Context,
	code string,
) (model.AgreementTemplate, error) {
	return GetTemplateByCode(ctx, q.Tx, code)
}

// ListTemplates returns templates ordered by code.
func (q txQueryer) ListTemplates(
	ctx context.Context,
	filter repo.AgreementTemplateListFilter,
) ([]model.AgreementTemplate, error) {
	return ListTemplates(ctx, q.Tx, filter)
}

// GetTemplateVersion returns one template version by number.
func (q txQueryer) GetTemplateVersion(
	ctx context.Context,
	templateID model.AgreementTemplateID,
	version int,
) (model.AgreementTemplateVersion, error) {
	return GetTemplateVersion(ctx, q.Tx, templateID, version)
}

// ListTemplateVersions returns every version of a template.
func (q txQueryer) ListTemplateVersions(
	ctx context.Context,
	templateID model.AgreementTemplateID,
) ([]model.AgreementTemplateVersion, error) {
	return ListTemplateVersions(ctx, q.Tx, templateID)
}

// GetByID returns the agreement identified by id.
func (q txQueryer) GetByID(
	ctx context.Context,
	id model.AgreementID,
) (model.Agreement, error) {
	return GetByID(ctx, q.Tx, id)
}

// List returns agreements matching the filter.
func (q txQueryer) List(
	ctx context.Context,
	filter repo.AgreementListFilter,
) ([]model.Agreement, error) {
	return List(ctx, q.Tx, filter)
}

// FindEffectiveForMerchant returns the merchant's effective agreement.
func (q txQueryer) FindEffectiveForMerchant(
	ctx context.Context,
	merchantProfileID model.MerchantProfileID,
	agreementType model.AgreementType,
	at time.Time,
) (model.Agreement, error) {
	return FindEffectiveForMerchant(
		ctx,
		q.Tx,
		merchantProfileID,
		agreementType,
		at,
	)
}

// ListEffectiveForBusinessPartner returns the business partner's effective agreements.
func (q txQueryer) ListEffectiveForBusinessPartner(
	ctx context.Context,
	businessPartnerID model.BusinessPartnerID,
	agreementType model.AgreementType,
	at time.Time,
) ([]model.Agreement, error) {
	return ListEffectiveForBusinessPartner(
		ctx,
		q.Tx,
		businessPartnerID,
		agreementType,
		at,
	)
}

// ListAcceptances returns an agreement's acceptances.
func (q txQueryer) ListAcceptances(
	ctx context.Context,
	agreementID model.AgreementID,
) ([]model.AgreementAcceptance, error) {
	return ListAcceptances(ctx, q.Tx, agreementID)
}

// CreateTemplate stores a new template.
func (q txQueryer) CreateTemplate(
	ctx context.Context,
	params repo.CreateAgreementTemplateParams,
) (model.AgreementTemplate, error) {
	return CreateTemplate(ctx, q.Tx, params)
}

// LockTemplateByID returns the template and locks it.
func (q txQueryer) LockTemplateByID(
	ctx context.Context,
	id model.AgreementTemplateID,
) (model.AgreementTemplate, error) {
	return LockTemplateByID(ctx, q.Tx, id)
}

// UpdateTemplateLifecycle changes template name, status, and current version.
func (q txQueryer) UpdateTemplateLifecycle(
	ctx context.Context,
	id model.AgreementTemplateID,
	name string,
	status model.AgreementTemplateStatus,
	currentVersion int,
	updatedAt time.Time,
) (model.AgreementTemplate, error) {
	return UpdateTemplateLifecycle(
		ctx,
		q.Tx,
		id,
		name,
		status,
		currentVersion,
		updatedAt,
	)
}

// CreateTemplateVersion stores the next draft version of a template.
func (q txQueryer) CreateTemplateVersion(
	ctx context.Context,
	params repo.CreateAgreementTemplateVersionParams,
) (model.AgreementTemplateVersion, error) {
	return CreateTemplateVersion(ctx, q.Tx, params)
}

// LockTemplateVersion returns one template version and locks it.
func (q txQueryer) LockTemplateVersion(
	ctx context.Context,
	templateID model.AgreementTemplateID,
	version int,
) (model.AgreementTemplateVersion, error) {
	return LockTemplateVersion(ctx, q.Tx, templateID, version)
}

// MarkTemplateVersionPublished records the one-time publication of a draft version.
func (q txQueryer) MarkTemplateVersionPublished(
	ctx context.Context,
	id model.AgreementTemplateVersionID,
	publishedAt time.Time,
	publishedBy model.SubjectID,
) (model.AgreementTemplateVersion, error) {
	return MarkTemplateVersionPublished(
		ctx,
		q.Tx,
		id,
		publishedAt,
		publishedBy,
	)
}

// Create stores a new agreement.
func (q txQueryer) Create(
	ctx context.Context,
	params repo.CreateAgreementParams,
) (model.Agreement, error) {
	return Create(ctx, q.Tx, params)
}

// LockByID returns the agreement and locks it.
func (q txQueryer) LockByID(
	ctx context.Context,
	id model.AgreementID,
) (model.Agreement, error) {
	return LockByID(ctx, q.Tx, id)
}

// UpdateStatus changes the lifecycle status and decision link.
func (q txQueryer) UpdateStatus(
	ctx context.Context,
	id model.AgreementID,
	status model.AgreementStatus,
	lastDecisionID *model.DecisionID,
	updatedAt time.Time,
) (model.Agreement, error) {
	return UpdateStatus(
		ctx,
		q.Tx,
		id,
		status,
		lastDecisionID,
		updatedAt,
	)
}

// UpdateTerms changes the editable commercial terms.
func (q txQueryer) UpdateTerms(
	ctx context.Context,
	params repo.UpdateAgreementTermsParams,
) (model.Agreement, error) {
	return UpdateTerms(ctx, q.Tx, params)
}

// UpdateDocument records the rendered document evidence.
func (q txQueryer) UpdateDocument(
	ctx context.Context,
	params repo.UpdateAgreementDocumentParams,
) (model.Agreement, error) {
	return UpdateDocument(ctx, q.Tx, params)
}

// CreateAcceptance stores one signer acceptance.
func (q txQueryer) CreateAcceptance(
	ctx context.Context,
	acceptance model.AgreementAcceptance,
) (model.AgreementAcceptance, error) {
	return CreateAcceptance(ctx, q.Tx, acceptance)
}

func (q txQueryer) FindGoverningHead(ctx context.Context, scope model.Agreement) (model.Agreement, error) {
	return findGoverningHead(ctx, q.Tx, scope)
}

func (q txQueryer) Supersede(ctx context.Context, id model.AgreementID, at time.Time) error {
	return supersede(ctx, q.Tx, id, at)
}

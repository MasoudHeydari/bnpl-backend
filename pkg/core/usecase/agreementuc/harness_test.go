package agreementuc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/identifier/uuidgen"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/objectstorage"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/commandreceiptfixture"
	"github.com/parstis/bnpl-backend/test/support/merchantversions"
)

var testNow = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

// ---- pool ----

type fakePool struct{ repo.Pool }

func (fakePool) Conn(ctx context.Context, handler repo.ConnHandler) error {
	return handler(ctx, fakeConn{})
}

type fakeConn struct{ repo.Conn }

func (fakeConn) Tx(ctx context.Context, handler repo.TxHandler) error {
	return handler(ctx, fakeTx{})
}

func (fakeConn) ReadSnapshot(ctx context.Context, handler repo.TxHandler) error {
	return handler(ctx, fakeTx{})
}

type fakeTx struct{ repo.Tx }

func notFound() error { return cerr.ResourceNotFound(errors.New("not found")) }

func conflict() error { return cerr.Conflict(errors.New("conflict")) }

// ---- agreement repository ----

type fakeAgreements struct {
	mu             sync.Mutex
	templates      map[model.AgreementTemplateID]model.AgreementTemplate
	versions       []model.AgreementTemplateVersion
	agreements     map[model.AgreementID]model.Agreement
	acceptances    []model.AgreementAcceptance
	masterConsents []model.MerchantMasterConsent
	updatedDocs    int
}

func newFakeAgreements() *fakeAgreements {
	return &fakeAgreements{
		templates:  map[model.AgreementTemplateID]model.AgreementTemplate{},
		agreements: map[model.AgreementID]model.Agreement{},
	}
}

func (f *fakeAgreements) Conn(repo.Conn) repo.AgreementConnQueryer { return agreementQ{f} }

func (f *fakeAgreements) Tx(repo.Tx) repo.AgreementTxQueryer { return agreementQ{f} }

type agreementQ struct{ s *fakeAgreements }

func (q agreementQ) GetMerchantOnboardingConsent(_ context.Context, id model.AgreementID) (model.MerchantOnboardingConsent, error) {
	for _, saved := range q.s.masterConsents {
		if saved.Agreement.ID == id {
			return saved, nil
		}
	}
	return model.MerchantOnboardingConsent{}, notFound()
}

func (q agreementQ) AppendMerchantOnboardingConsent(_ context.Context, consent model.MerchantOnboardingConsent) error {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	for _, saved := range q.s.masterConsents {
		if saved.Agreement.ID == consent.Agreement.ID {
			return conflict()
		}
	}
	q.s.masterConsents = append(q.s.masterConsents, consent)
	return nil
}

func (q agreementQ) GetTemplateByID(_ context.Context, id model.AgreementTemplateID) (model.AgreementTemplate, error) {
	template, ok := q.s.templates[id]
	if !ok {
		return model.AgreementTemplate{}, notFound()
	}

	return template, nil
}

func (q agreementQ) GetTemplateByCode(_ context.Context, code string) (model.AgreementTemplate, error) {
	for _, template := range q.s.templates {
		if template.Code == code {
			return template, nil
		}
	}

	return model.AgreementTemplate{}, notFound()
}

func (q agreementQ) ListTemplates(
	_ context.Context,
	filter repo.AgreementTemplateListFilter,
) ([]model.AgreementTemplate, error) {
	out := make([]model.AgreementTemplate, 0)

	for _, template := range q.s.templates {
		if filter.Status != "" && template.Status != filter.Status {
			continue
		}

		out = append(out, template)
	}

	return out, nil
}

func (q agreementQ) GetTemplateVersion(
	_ context.Context,
	templateID model.AgreementTemplateID,
	version int,
) (model.AgreementTemplateVersion, error) {
	for _, row := range q.s.versions {
		if row.TemplateID == templateID && row.Version == version {
			return row, nil
		}
	}

	return model.AgreementTemplateVersion{}, notFound()
}

func (q agreementQ) ListTemplateVersions(
	_ context.Context,
	templateID model.AgreementTemplateID,
) ([]model.AgreementTemplateVersion, error) {
	out := make([]model.AgreementTemplateVersion, 0)

	for _, row := range q.s.versions {
		if row.TemplateID == templateID {
			out = append(out, row)
		}
	}

	return out, nil
}

func (q agreementQ) GetByID(_ context.Context, id model.AgreementID) (model.Agreement, error) {
	agreement, ok := q.s.agreements[id]
	if !ok {
		return model.Agreement{}, notFound()
	}

	return agreement, nil
}

func (q agreementQ) List(_ context.Context, filter repo.AgreementListFilter) ([]model.Agreement, error) {
	out := make([]model.Agreement, 0)

	for _, agreement := range q.s.agreements {
		if filter.Status != "" && agreement.Status != filter.Status {
			continue
		}

		out = append(out, agreement)
	}

	return out, nil
}

func (q agreementQ) FindEffectiveForMerchant(
	_ context.Context,
	merchantID model.MerchantProfileID,
	agreementType model.AgreementType,
	at time.Time,
) (model.Agreement, error) {
	for _, agreement := range q.s.agreements {
		if agreement.AgreementType == agreementType &&
			agreement.MerchantProfileID != nil && *agreement.MerchantProfileID == merchantID &&
			agreement.IsEffectiveAt(at) {
			return agreement, nil
		}
	}

	return model.Agreement{}, notFound()
}

func (q agreementQ) ListEffectiveForBusinessPartner(
	_ context.Context,
	partnerID model.BusinessPartnerID,
	agreementType model.AgreementType,
	at time.Time,
) ([]model.Agreement, error) {
	out := make([]model.Agreement, 0)

	for _, agreement := range q.s.agreements {
		if agreement.AgreementType == agreementType &&
			agreement.BusinessPartnerID != nil && *agreement.BusinessPartnerID == partnerID &&
			agreement.IsEffectiveAt(at) {
			out = append(out, agreement)
		}
	}

	return out, nil
}

func (q agreementQ) ListAcceptances(
	_ context.Context,
	agreementID model.AgreementID,
) ([]model.AgreementAcceptance, error) {
	out := make([]model.AgreementAcceptance, 0)

	for _, acceptance := range q.s.acceptances {
		if acceptance.AgreementID == agreementID {
			out = append(out, acceptance)
		}
	}

	return out, nil
}

func (q agreementQ) CreateTemplate(
	_ context.Context,
	params repo.CreateAgreementTemplateParams,
) (model.AgreementTemplate, error) {
	for _, template := range q.s.templates {
		if template.Code == params.Code {
			return model.AgreementTemplate{}, conflict()
		}
	}

	template := model.AgreementTemplate{
		ID:            model.AgreementTemplateID(uuid.New()),
		Code:          params.Code,
		AgreementType: params.AgreementType,
		Name:          params.Name,
		Status:        params.Status,
		CreatedBy:     params.CreatedBy,
		CreatedAt:     params.CreatedAt,
		UpdatedAt:     params.CreatedAt,
	}
	q.s.templates[template.ID] = template

	return template, nil
}

func (q agreementQ) LockTemplateByID(ctx context.Context, id model.AgreementTemplateID) (model.AgreementTemplate, error) {
	return q.GetTemplateByID(ctx, id)
}

func (q agreementQ) UpdateTemplateLifecycle(
	_ context.Context,
	id model.AgreementTemplateID,
	name string,
	status model.AgreementTemplateStatus,
	currentVersion int,
	updatedAt time.Time,
) (model.AgreementTemplate, error) {
	template, ok := q.s.templates[id]
	if !ok {
		return model.AgreementTemplate{}, notFound()
	}

	template.Name = name
	template.Status = status
	template.CurrentVersion = currentVersion
	template.UpdatedAt = updatedAt
	q.s.templates[id] = template

	return template, nil
}

func (q agreementQ) CreateTemplateVersion(
	_ context.Context,
	params repo.CreateAgreementTemplateVersionParams,
) (model.AgreementTemplateVersion, error) {
	next := 1

	for _, row := range q.s.versions {
		if row.TemplateID == params.TemplateID && row.Version >= next {
			next = row.Version + 1
		}
	}

	row := model.AgreementTemplateVersion{
		ID:         model.AgreementTemplateVersionID(uuid.New()),
		TemplateID: params.TemplateID,
		Version:    next,
		HTMLBody:   params.HTMLBody,
		CreatedBy:  params.CreatedBy,
		CreatedAt:  params.CreatedAt,
	}
	q.s.versions = append(q.s.versions, row)

	return row, nil
}

func (q agreementQ) LockTemplateVersion(
	ctx context.Context,
	templateID model.AgreementTemplateID,
	version int,
) (model.AgreementTemplateVersion, error) {
	return q.GetTemplateVersion(ctx, templateID, version)
}

func (q agreementQ) MarkTemplateVersionPublished(
	_ context.Context,
	id model.AgreementTemplateVersionID,
	publishedAt time.Time,
	publishedBy model.SubjectID,
) (model.AgreementTemplateVersion, error) {
	for i, row := range q.s.versions {
		if row.ID != id {
			continue
		}

		if row.IsPublished() {
			return model.AgreementTemplateVersion{}, conflict()
		}

		row.PublishedAt = &publishedAt
		row.PublishedBy = &publishedBy
		q.s.versions[i] = row

		return row, nil
	}

	return model.AgreementTemplateVersion{}, notFound()
}

func (q agreementQ) GetGenerationByCommandID(_ context.Context, id uuid.UUID) (model.Agreement, error) {
	for _, row := range q.s.agreements {
		if row.GenerationCommandID != nil && *row.GenerationCommandID == id {
			return row, nil
		}
	}

	return model.Agreement{}, notFound()
}

func (q agreementQ) Create(_ context.Context, params repo.CreateAgreementParams) (model.Agreement, error) {
	agreement := model.Agreement{
		ID:                model.AgreementID(uuid.New()),
		AgreementType:     params.AgreementType,
		TemplateID:        params.TemplateID,
		TemplateVersion:   params.TemplateVersion,
		PartyType:         params.PartyType,
		MerchantProfileID: params.MerchantProfileID,
		AcceptancePointID: params.AcceptancePointID,
		MasterAgreementID: params.MasterAgreementID,
		AnnexPlanID:       params.AnnexPlanID, AnnexPlanVersionID: params.AnnexPlanVersionID,
		OnboardingOriginDraftID: params.OnboardingOriginDraftID, OnboardingOriginDraftRevision: params.OnboardingOriginDraftRevision,
		BusinessPartnerID:       params.BusinessPartnerID,
		Status:                  params.Status,
		ChangeKind:              params.ChangeKind,
		PredecessorID:           params.PredecessorID,
		GenerationCommandID:     params.GenerationCommandID,
		GenerationFingerprint:   params.GenerationFingerprint,
		PartySnapshot:           params.PartySnapshot,
		TermsSnapshot:           params.TermsSnapshot,
		GuaranteedLimitMinor:    params.GuaranteedLimitMinor,
		GuaranteedLimitCurrency: params.GuaranteedLimitCurrency,
		ValidFrom:               params.ValidFrom,
		ValidTo:                 params.ValidTo,
		RequiredAcceptanceCount: params.RequiredAcceptanceCount,
		CreatedBy:               params.CreatedBy,
		CreatedAt:               params.CreatedAt,
		UpdatedAt:               params.CreatedAt,
	}
	q.s.agreements[agreement.ID] = agreement

	return agreement, nil
}

func (q agreementQ) LockByID(ctx context.Context, id model.AgreementID) (model.Agreement, error) {
	return q.GetByID(ctx, id)
}

func (q agreementQ) UpdateStatus(
	_ context.Context,
	id model.AgreementID,
	status model.AgreementStatus,
	lastDecisionID *model.DecisionID,
	updatedAt time.Time,
) (model.Agreement, error) {
	agreement, ok := q.s.agreements[id]
	if !ok {
		return model.Agreement{}, notFound()
	}

	agreement.Status = status
	if status == model.ActiveAgreementStatus && agreement.GoverningSince == nil {
		agreement.GoverningSince = &updatedAt
	}

	agreement.LastDecisionID = lastDecisionID
	agreement.UpdatedAt = updatedAt
	q.s.agreements[id] = agreement

	return agreement, nil
}

func (q agreementQ) UpdateTerms(context.Context, repo.UpdateAgreementTermsParams) (model.Agreement, error) {
	return model.Agreement{}, errors.New("not used")
}

// UpdateDocument mirrors the SQL guard: the document is frozen once any
// acceptance exists.
func (q agreementQ) UpdateDocument(
	_ context.Context,
	params repo.UpdateAgreementDocumentParams,
) (model.Agreement, error) {
	for _, acceptance := range q.s.acceptances {
		if acceptance.AgreementID == params.ID {
			return model.Agreement{}, conflict()
		}
	}

	agreement, ok := q.s.agreements[params.ID]
	if !ok {
		return model.Agreement{}, notFound()
	}

	agreement.DocumentStorageKey = params.DocumentStorageKey
	agreement.DocumentSHA256 = params.DocumentSHA256
	agreement.DocumentContentType = params.DocumentContentType
	agreement.UpdatedAt = params.UpdatedAt
	q.s.agreements[params.ID] = agreement
	q.s.updatedDocs++

	return agreement, nil
}

func (q agreementQ) CreateAcceptance(
	_ context.Context,
	acceptance model.AgreementAcceptance,
) (model.AgreementAcceptance, error) {
	for _, existing := range q.s.acceptances {
		if existing.AgreementID == acceptance.AgreementID && existing.SignerSubjectID == acceptance.SignerSubjectID {
			return model.AgreementAcceptance{}, conflict()
		}
	}

	acceptance.ID = model.AgreementAcceptanceID(uuid.New())
	q.s.acceptances = append(q.s.acceptances, acceptance)

	return acceptance, nil
}

// ---- signing authorities ----

type fakeAuthorities struct {
	items []model.SigningAuthority
}

func (f *fakeAuthorities) Conn(repo.Conn) repo.SigningAuthorityConnQueryer { return authorityQ{f} }

func (f *fakeAuthorities) Tx(repo.Tx) repo.SigningAuthorityTxQueryer { return authorityQ{f} }

func (f *fakeAuthorities) add(authority model.SigningAuthority) model.SigningAuthority {
	authority.ID = model.SigningAuthorityID(uuid.New())
	f.items = append(f.items, authority)

	return authority
}

type authorityQ struct{ s *fakeAuthorities }

func (q authorityQ) FindApprovedForSigner(
	_ context.Context,
	subjectID model.SubjectID,
	partyType model.AgreementPartyType,
	partyID uuid.UUID,
	at time.Time,
) (model.SigningAuthority, error) {
	for _, item := range q.s.items {
		if item.HasPartyBinding(subjectID, partyType, partyID, at) {
			return item, nil
		}
	}

	return model.SigningAuthority{}, notFound()
}

func (q authorityQ) GetByID(context.Context, model.SigningAuthorityID) (model.SigningAuthority, error) {
	return model.SigningAuthority{}, errors.New("not used")
}

func (q authorityQ) ListByParty(
	context.Context,
	model.AgreementPartyType,
	uuid.UUID,
	model.SigningAuthorityStatus,
) ([]model.SigningAuthority, error) {
	return nil, errors.New("not used")
}

func (q authorityQ) ListBySubject(_ context.Context, subject model.SubjectID, status model.SigningAuthorityStatus) ([]model.SigningAuthority, error) {
	var out []model.SigningAuthority
	for _, a := range q.s.items {
		if a.SubjectID == subject && (status == "" || a.Status == status) {
			out = append(out, a)
		}
	}

	return out, nil
}

func (q authorityQ) Create(context.Context, repo.CreateSigningAuthorityParams) (model.SigningAuthority, error) {
	return model.SigningAuthority{}, errors.New("not used")
}

func (q authorityQ) LockByID(_ context.Context, id model.SigningAuthorityID) (model.SigningAuthority, error) {
	for _, a := range q.s.items {
		if a.ID == id {
			return a, nil
		}
	}

	return model.SigningAuthority{}, notFound()
}

func (q authorityQ) UpdateDetails(
	context.Context,
	repo.UpdateSigningAuthorityDetailsParams,
) (model.SigningAuthority, error) {
	return model.SigningAuthority{}, errors.New("not used")
}

func (q authorityQ) UpdateReview(
	context.Context,
	repo.UpdateSigningAuthorityReviewParams,
) (model.SigningAuthority, error) {
	return model.SigningAuthority{}, errors.New("not used")
}

// ---- decisions ----

type fakeDecisions struct {
	mu    sync.Mutex
	byKey map[string]model.Decision
	all   []model.Decision
}

func newFakeDecisions() *fakeDecisions {
	return &fakeDecisions{byKey: map[string]model.Decision{}}
}

func (f *fakeDecisions) Conn(repo.Conn) repo.DecisionConnQueryer { return decisionQ{s: f} }

func (f *fakeDecisions) Tx(repo.Tx) repo.DecisionTxQueryer { return decisionQ{s: f} }

type decisionQ struct {
	repo.DecisionTxQueryer
	s *fakeDecisions
}

func (q decisionQ) GetByIdempotencyKey(_ context.Context, key string) (model.Decision, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	decision, ok := q.s.byKey[key]
	if !ok {
		return model.Decision{}, notFound()
	}

	return decision, nil
}

func (q decisionQ) Create(
	_ context.Context,
	decisionType model.DecisionType,
	targetType model.DecisionTargetType,
	targetID uuid.UUID,
	outcome model.DecisionOutcome,
	reasonCodes []string,
	policyID string,
	policyVersion string,
	jurisdiction model.Jurisdiction,
	actorType model.DecisionActorType,
	actorID *uuid.UUID,
	prior *model.DecisionID,
	_ *time.Time,
	_ *time.Time,
	decidedAt time.Time,
	createdAt time.Time,
	key string,
	fingerprint string,
) (model.Decision, error) {
	q.s.mu.Lock()
	defer q.s.mu.Unlock()

	if _, ok := q.s.byKey[key]; ok {
		return model.Decision{}, conflict()
	}

	decision := model.Decision{
		ID:                     model.DecisionID(uuid.New()),
		Type:                   decisionType,
		TargetType:             targetType,
		TargetID:               targetID,
		Outcome:                outcome,
		ReasonCodes:            reasonCodes,
		PolicyID:               policyID,
		PolicyVersion:          policyVersion,
		Jurisdiction:           jurisdiction,
		ActorType:              actorType,
		ActorID:                actorID,
		PriorDecisionID:        prior,
		DecidedAt:              decidedAt,
		CreatedAt:              createdAt,
		IdempotencyKey:         key,
		IdempotencyFingerprint: fingerprint,
	}
	q.s.byKey[key] = decision
	q.s.all = append(q.s.all, decision)

	return decision, nil
}

// ---- object store ----

type memoryStore struct {
	mu       sync.Mutex
	objects  map[string][]byte
	info     map[string]objectstorage.ObjectInfo
	disabled bool
}

func newMemoryStore() *memoryStore {
	return &memoryStore{objects: map[string][]byte{}, info: map[string]objectstorage.ObjectInfo{}}
}

func (s *memoryStore) Disabled() bool { return s.disabled }

func (s *memoryStore) PutIfAbsent(
	_ context.Context,
	key string,
	body io.Reader,
	size int64,
	options objectstorage.PutOptions,
) (objectstorage.ObjectInfo, error) {
	if s.disabled {
		return objectstorage.ObjectInfo{}, objectstorage.ErrDisabled
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.objects[key]; ok {
		return objectstorage.ObjectInfo{}, objectstorage.ErrExists
	}

	data, err := io.ReadAll(body)
	if err != nil {
		return objectstorage.ObjectInfo{}, err
	}

	if int64(len(data)) != size {
		return objectstorage.ObjectInfo{}, errors.New("size mismatch")
	}

	s.objects[key] = data
	s.info[key] = objectstorage.ObjectInfo{Key: key, Size: size, ContentType: options.ContentType, Metadata: options.Metadata}

	return s.info[key], nil
}

func (s *memoryStore) Get(_ context.Context, key string) (io.ReadCloser, objectstorage.ObjectInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, ok := s.objects[key]
	if !ok {
		return nil, objectstorage.ObjectInfo{}, objectstorage.ErrNotFound
	}

	return io.NopCloser(bytes.NewReader(data)), s.info[key], nil
}

func (s *memoryStore) Head(_ context.Context, key string) (objectstorage.ObjectInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, ok := s.objects[key]
	if !ok {
		return objectstorage.ObjectInfo{}, objectstorage.ErrNotFound
	}

	return objectstorage.ObjectInfo{Key: key, Size: int64(len(data))}, nil
}

func (s *memoryStore) Close() error { return nil }

func (s *memoryStore) onlyKey(t *testing.T) string {
	t.Helper()

	require.Len(t, s.objects, 1)

	for key := range s.objects {
		return key
	}

	return ""
}

// ---- renderer ----

// stubRenderer returns a distinct small PDF per call and records the HTML.
type stubRenderer struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (r *stubRenderer) RenderHTML(_ context.Context, html string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.err != nil {
		return nil, r.err
	}

	r.calls = append(r.calls, html)

	body := "%PDF-1.7\n% stub " + strconv.Itoa(len(r.calls)) + "\n" + html + "\n"
	return []byte(fmt.Sprintf("%sxref\n0 1\n0000000000 65535 f \ntrailer\n<</Size 1/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", body, len(body))), nil
}

// ---- guarantee accounts ----

type fakeGuaranteeAccounts struct {
	accounts []model.CreditAccount
}

func (f *fakeGuaranteeAccounts) Conn(repo.Conn) repo.GuaranteeCreditAccountConnQueryer {
	return guaranteeQ{f}
}

func (f *fakeGuaranteeAccounts) Tx(repo.Tx) repo.GuaranteeCreditAccountTxQueryer {
	return guaranteeQ{f}
}

type guaranteeQ struct{ s *fakeGuaranteeAccounts }

func (q guaranteeQ) ListOrganizationalByBusinessPartner(
	_ context.Context,
	_ model.BusinessPartnerID,
	currency model.Currency,
) ([]model.GuaranteeAccountCommitment, error) {
	out := make([]model.GuaranteeAccountCommitment, 0)
	for _, account := range q.s.accounts {
		if account.Currency == currency {
			out = append(out, model.GuaranteeAccountCommitment{CreditAccount: account, CurrentAttribution: true})
		}
	}

	return out, nil
}

func (guaranteeQ) LockBusinessPartner(_ context.Context, id model.BusinessPartnerID) (model.BusinessPartner, error) {
	return model.BusinessPartner{ID: id, Status: model.ActiveBusinessPartnerStatus}, nil
}

func (guaranteeQ) GetBusinessPartner(_ context.Context, id model.BusinessPartnerID) (model.BusinessPartner, error) {
	return model.BusinessPartner{ID: id, Status: model.ActiveBusinessPartnerStatus}, nil
}

// ---- harness ----

type harness struct {
	uc          *UseCase
	agreements  *fakeAgreements
	authorities *fakeAuthorities
	decisions   *fakeDecisions
	store       *memoryStore
	renderer    *stubRenderer
	now         time.Time
	admin       model.SubjectID
}

func newHarness(t *testing.T) *harness {
	t.Helper()

	h := &harness{
		agreements:  newFakeAgreements(),
		authorities: &fakeAuthorities{},
		decisions:   newFakeDecisions(),
		store:       newMemoryStore(),
		renderer:    &stubRenderer{},
		now:         testNow,
		admin:       model.SubjectID(uuid.New()),
	}

	h.uc = h.newUseCase(t, h.store, model.DevelopmentRuntimeEnvironment)

	return h
}

func (h *harness) newUseCase(t *testing.T, store objectstorage.Store, env model.RuntimeEnvironment) *UseCase {
	t.Helper()

	uc, err := New(
		fakePool{},
		h.agreements,
		&fakeGuaranteeAccounts{},
		h.authorities,
		h.decisions,
		store,
		h.renderer,
		uuidgen.New(),
		sha256fingerprint.New(),
		adapterclock.NewFixed(h.now, time.UTC),
		env,
		fakeMerchantLifecycleProfiles{},
		commandreceiptfixture.New(),
		fixtureGenerationSource{},
		fixtureMerchantReference{},
		merchantversions.New(),
	)
	require.NoError(t, err)

	return uc
}

// activeTemplate creates, publishes, and activates a template whose body
// references the party name and a terms field.
func (h *harness) activeTemplate(
	t *testing.T,
	code string,
	agreementType model.AgreementType,
	body string,
) model.AgreementTemplate {
	t.Helper()

	ctx := context.Background()

	template, err := h.uc.CreateTemplate(ctx, CreateTemplateInput{CommandID: uuid.New(),
		Code:          code,
		AgreementType: agreementType,
		Name:          "Template " + code,
		Actor:         h.admin,
	})
	require.NoError(t, err)

	template = h.publishAndActivate(t, template.ID, body)

	return template
}

func (h *harness) publishAndActivate(
	t *testing.T,
	templateID model.AgreementTemplateID,
	body string,
) model.AgreementTemplate {
	t.Helper()

	ctx := context.Background()

	version, err := h.uc.CreateVersion(ctx, CreateVersionInput{CommandID: uuid.New(), TemplateID: templateID, HTMLBody: body, Actor: h.admin})
	require.NoError(t, err)

	_, err = h.uc.PublishVersion(ctx, PublishVersionInput{CommandID: uuid.New(),
		TemplateID: templateID,
		Version:    version.Version,
		Actor:      h.admin,
	})
	require.NoError(t, err)

	template, err := h.uc.ActivateTemplate(ctx, ActivateTemplateInput{CommandID: uuid.New(), Actor: h.admin, TemplateID: templateID, Version: version.Version})
	require.NoError(t, err)

	return template
}

const merchantTemplateBody = `<html lang="fa" dir="rtl"><body><h1>{{.Party.name}}</h1><p>{{.Terms.currency}}</p></body></html>`

func merchantGenerateInput(h *harness, merchantID model.MerchantProfileID, required int) GenerateInput {
	return GenerateInput{
		CommandID:         uuid.New(),
		TemplateCode:      "merchant_coop",
		AgreementType:     model.MerchantCooperationAgreementType,
		MerchantProfileID: &merchantID,
		MerchantTerms: MerchantTermsProposal{
			PlanIDs: []model.FinancingPlanID{{1}}, Channels: []model.PurchaseChannel{model.OnlinePurchaseChannel},
		},
		RequiredAcceptanceCount: required,
		Actor:                   h.admin,
	}
}

// merchantAgreement generates a pending merchant agreement.
func (h *harness) merchantAgreement(t *testing.T, required int) (Output, model.MerchantProfileID) {
	t.Helper()

	merchantID := model.MerchantProfileID(uuid.New())

	out, err := h.uc.GenerateAgreement(context.Background(), merchantGenerateInput(h, merchantID, required))
	require.NoError(t, err)

	return out, merchantID
}

func (h *harness) approvedAuthority(t *testing.T, subject model.SubjectID, partyType model.AgreementPartyType, partyID uuid.UUID) model.SigningAuthority {
	signerScope := model.SigningScope{Version: 1, AgreementType: model.MerchantCooperationAgreementType}
	if partyType == model.BusinessPartnerAgreementPartyType {
		signerScope.AgreementType = model.OrganizationalCreditGuaranteeAgreementType
		signerScope.Currency = model.IRRCurrency
	}

	scope := mustJSON(t, signerScope)
	validation := h.now.Add(-time.Hour)
	review := h.now.Add(-time.Minute)
	reviewer := model.SubjectID(uuid.New())
	digest := strings.Repeat("a", 64)
	return h.authorities.add(model.SigningAuthority{
		SubjectID: subject, PartyType: partyType, PartyID: partyID, Title: "CEO", ValidFrom: h.now.Add(-24 * time.Hour),
		EvidenceReference: "registry-1", EvidenceSource: "registry", EvidenceSHA256: digest,
		EvidenceStorageKey: model.SigningAuthorityEvidenceKey(digest), SubmittedBy: &h.admin,
		ValidatedBy: &h.admin, ValidatedAt: &validation, ReviewedBy: &reviewer, ReviewedAt: &review, Scope: scope,
		Status: model.ApprovedSigningAuthorityStatus,
	})
}

func (h *harness) accept(ctx context.Context, in AcceptInput) (Output, error) {
	a := h.agreements.agreements[in.AgreementID]
	in.partyType = a.PartyType
	party, err := partyID(a)
	if err != nil {
		return Output{}, err
	}

	in.partyID = party
	p := permission.AgreementsAcceptMerchant
	if a.PartyType == model.BusinessPartnerAgreementPartyType {
		p = permission.AgreementsAcceptBusinessPartner
	}

	return h.uc.Accept(permission.WithAuthContext(ctx, permission.AuthContext{SubjectID: in.Signer, Permissions: []string{p.Code}}), in)
}

func requireCode(t *testing.T, err error, code cerr.Code) {
	t.Helper()

	require.Error(t, err)
	require.True(t, cerr.IsCode(err, code), fmt.Sprintf("want %s, got %v", code, err))
}

func lastReason(decisions *fakeDecisions) string {
	if len(decisions.all) == 0 {
		return ""
	}

	last := decisions.all[len(decisions.all)-1]

	return strings.Join(last.ReasonCodes, ",")
}

// fixedClock returns a clock fixed at the instant.
func fixedClock(at time.Time) clock.Clock { return adapterclock.NewFixed(at, time.UTC) }

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()

	data, err := json.Marshal(v)
	require.NoError(t, err)

	return data
}

func (q agreementQ) FindGoverningPointAnnexHeads(context.Context, model.MerchantProfileID, model.MerchantAcceptancePointID, []model.FinancingPlanID) ([]model.Agreement, error) {
	return nil, errors.New("stub: batch Point Annex heads not supported")
}

func (q agreementQ) LockByIDs(context.Context, []model.AgreementID) ([]model.Agreement, error) {
	return nil, errors.New("stub: batch agreement locks not supported")
}

func (q agreementQ) GetMerchantOnboardingConsentsByIDs(context.Context, []model.AgreementID) ([]model.MerchantOnboardingConsent, error) {
	return nil, errors.New("stub: batch consent read not supported")
}

func (q agreementQ) GetByIDs(_ context.Context, ids []model.AgreementID) ([]model.Agreement, error) {
	out := make([]model.Agreement, 0, len(ids))
	for _, id := range ids {
		if document, ok := q.s.agreements[id]; ok {
			out = append(out, document)
		}
	}
	return out, nil
}

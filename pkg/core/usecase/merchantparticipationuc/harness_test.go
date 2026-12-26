package merchantparticipationuc_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	sha256fingerprint "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/fingerprint/sha256"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantparticipationuc"
	"github.com/parstis/bnpl-backend/test/support/commandreceiptfixture"
)

const notificationDestination = "bnpl.merchant.participation.v1"

type harness struct {
	uc          *merchantparticipationuc.UseCase
	tx          *mock.Tx
	requests    *fakeRequests
	reference   *fakeReference
	decisions   *decisionStore
	outbox      *outboxStore
	profile     *mock.MerchantProfile
	profileTx   *mock.MerchantProfileTxQueryer
	now         time.Time
	merchantA   model.ExternalMerchantID
	merchantB   model.ExternalMerchantID
	adminID     model.SubjectID
	destination string
}

func newHarness(t *testing.T, destination string) *harness {
	t.Helper()

	reference := &fakeReference{}
	h := newHarnessWithReference(t, destination, reference)
	h.reference = reference

	return h
}

func newHarnessWithReference(t *testing.T, destination string, reference merchant.ReferenceClient) *harness {
	t.Helper()

	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	tx := mock.NewTx(t)
	decision := mock.NewDecision(t)
	decisionTx := mock.NewDecisionTxQueryer(t)
	outbox := mock.NewOutbox(t)
	outboxTx := mock.NewOutboxTxQueryer(t)
	profile := mock.NewMerchantProfile(t)
	profileTx := mock.NewMerchantProfileTxQueryer(t)
	store := &decisionStore{byKey: map[string]model.Decision{}}
	outboxMessages := &outboxStore{}
	requests := newFakeRequests()
	now := time.Date(2026, time.December, 6, 9, 0, 0, 0, time.UTC)

	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		}).
		Maybe()
	conn.EXPECT().Tx(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, handler repo.TxHandler) error {
			return handler(ctx, tx)
		}).
		Maybe()
	decision.EXPECT().Tx(tx).Return(decisionTx).Maybe()
	decisionTx.EXPECT().GetByIdempotencyKey(testifymock.Anything, testifymock.Anything).
		RunAndReturn(store.GetByIdempotencyKey).
		Maybe()
	decisionTx.EXPECT().Create(
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
		testifymock.Anything,
	).RunAndReturn(store.Create).Maybe()
	outbox.EXPECT().Tx(tx).Return(outboxTx).Maybe()
	outboxTx.EXPECT().Create(testifymock.Anything, testifymock.Anything).
		RunAndReturn(outboxMessages.Create).
		Maybe()
	profile.EXPECT().Tx(tx).Return(profileTx).Maybe()

	uc, err := merchantparticipationuc.New(
		pool,
		requests,
		profile,
		decision,
		outbox,
		reference,
		sha256fingerprint.New(),
		&fakeIDs{},
		adapterclock.NewFixed(now, time.UTC),
		destination,
		commandreceiptfixture.New(),
		&fakeReferenceVersions{},
		&fakeEvidence{},
		&unexpectedAgreementRepository{},
		&unexpectedParticipationStatusWriter{},
		statusRepoMocks(t),
	)
	require.NoError(t, err)

	return &harness{
		uc:          uc,
		tx:          tx,
		requests:    requests,
		decisions:   store,
		outbox:      outboxMessages,
		profile:     profile,
		profileTx:   profileTx,
		now:         now,
		merchantA:   model.ExternalMerchantID(uuid.New()),
		merchantB:   model.ExternalMerchantID(uuid.New()),
		adminID:     model.SubjectID(uuid.New()),
		destination: destination,
	}
}

var fixtureManager = model.SubjectID(uuid.MustParse("d052d424-2ec3-4877-804f-ec477e2d56c1"))

func merchantAuth() permission.AuthContext {
	return permission.AuthContext{
		SubjectID: fixtureManager,
		Permissions: []string{
			permission.MerchantParticipationsSubmitMerchant.Code,
			permission.MerchantParticipationsReadMerchant.Code,
		},
	}
}

func merchantWorkspace(id model.ExternalMerchantID) context.Context {
	return permission.WithMerchantWorkspace(context.Background(), permission.MerchantWorkspace{
		MerchantID: id,
		Scope:      model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
	})
}

func (h *harness) adminAuth() permission.AuthContext {
	return permission.AuthContext{SubjectID: h.adminID, Permissions: []string{permission.MerchantParticipationsSubmitAny.Code}}
}

func validPayload() model.MerchantParticipationRequestPayload {
	return model.MerchantParticipationRequestPayload{
		RequestedFinancingPlanCodes: []string{"pay_in_4"},
		RequestedPurchaseChannels:   []model.PurchaseChannel{model.OnlinePurchaseChannel},
		ApplicantNotes:              "please onboard us",
	}
}

func (h *harness) noProfile() {
	h.profileTx.EXPECT().GetByMerchantID(testifymock.Anything, testifymock.Anything).
		Return(model.MerchantProfile{}, cerr.ResourceNotFound(errors.New("profile not found"))).
		Maybe()
}

// submitAs submits a merchant request for merchantID and returns the request.
func (h *harness) submitAs(
	t *testing.T,
	merchantID model.ExternalMerchantID,
) model.MerchantParticipationRequest {
	t.Helper()

	h.noProfile()

	out, err := h.uc.Submit(merchantWorkspace(merchantID), merchantparticipationuc.SubmitInput{
		Auth:      merchantAuth(),
		CommandID: uuid.New(),
		Payload:   validPayload(),
	})
	require.NoError(t, err)

	return out.Request
}

type fakeIDs struct {
	mu sync.Mutex
	n  int
}

func (f *fakeIDs) Generate() string {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.n++

	return uuid.NewString()
}

type fakeReference struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (f *fakeReference) GetMerchant(
	_ context.Context,
	merchantID model.ExternalMerchantID,
) (merchant.MerchantRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls++

	if f.err != nil {
		return merchant.MerchantRef{}, f.err
	}

	return merchant.MerchantRef{
		MerchantID:       merchantID,
		TradeName:        "Acme Shop",
		CommercialStatus: merchant.OperationalStatusActive,
		AggregateVersion: 3,
	}, nil
}

func (f *fakeReference) GetOutlet(
	context.Context,
	model.ExternalMerchantID,
	model.ExternalOutletID,
) (merchant.OutletRef, error) {
	return merchant.OutletRef{}, errors.New("unexpected GetOutlet")
}

func (f *fakeReference) ListMerchantOutlets(
	context.Context,
	model.ExternalMerchantID,
	uint32,
	string,
) (merchant.ListOutletsResult, error) {
	return merchant.ListOutletsResult{}, errors.New("unexpected ListMerchantOutlets")
}

func (f *fakeReference) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.calls
}

type decisionStore struct {
	mu    sync.Mutex
	byKey map[string]model.Decision
}

func (s *decisionStore) GetByIdempotencyKey(_ context.Context, key string) (model.Decision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	decision, ok := s.byKey[key]
	if !ok {
		return model.Decision{}, cerr.ResourceNotFound(errors.New("decision not found"))
	}

	return decision, nil
}

func (s *decisionStore) Create(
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
	s.mu.Lock()
	defer s.mu.Unlock()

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

	err := decision.Validate()
	if err != nil {
		return model.Decision{}, err
	}

	s.byKey[key] = decision

	return decision, nil
}

func (s *decisionStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.byKey)
}

func (s *decisionStore) only(t *testing.T) model.Decision {
	t.Helper()

	s.mu.Lock()
	defer s.mu.Unlock()

	require.Len(t, s.byKey, 1)

	for _, decision := range s.byKey {
		return decision
	}

	return model.Decision{}
}

type outboxStore struct {
	mu       sync.Mutex
	messages []repo.CreateOutboxMessage
}

func (s *outboxStore) Create(_ context.Context, message repo.CreateOutboxMessage) (model.OutboxMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.messages = append(s.messages, message)

	return model.OutboxMessage{ID: model.OutboxID(uuid.New())}, nil
}

func (s *outboxStore) all() []repo.CreateOutboxMessage {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]repo.CreateOutboxMessage(nil), s.messages...)
}

// fakeRequests is an in-memory participation request store that enforces the
// same uniqueness rules as the schema.
type fakeRequests struct {
	mu    sync.Mutex
	byID  map[model.MerchantParticipationRequestID]model.MerchantParticipationRequest
	order []model.MerchantParticipationRequestID
}

func newFakeRequests() *fakeRequests {
	return &fakeRequests{byID: map[model.MerchantParticipationRequestID]model.MerchantParticipationRequest{}}
}

func (f *fakeRequests) Conn(repo.Conn) repo.MerchantParticipationRequestConnQueryer { return f }

func (f *fakeRequests) Tx(repo.Tx) repo.MerchantParticipationRequestTxQueryer { return f }

func notFound() error { return cerr.ResourceNotFound(errors.New("participation request not found")) }

func (f *fakeRequests) GetByID(
	_ context.Context,
	id model.MerchantParticipationRequestID,
) (model.MerchantParticipationRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	request, ok := f.byID[id]
	if !ok {
		return model.MerchantParticipationRequest{}, notFound()
	}

	return request, nil
}

func (f *fakeRequests) GetByIdempotencyKey(
	_ context.Context,
	key string,
) (model.MerchantParticipationRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, request := range f.byID {
		if request.IdempotencyKey == key {
			return request, nil
		}
	}

	return model.MerchantParticipationRequest{}, notFound()
}

func (f *fakeRequests) GetByCommandID(
	_ context.Context,
	commandID uuid.UUID,
) (model.MerchantParticipationRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, request := range f.byID {
		if request.CommandID == commandID {
			return request, nil
		}
	}

	return model.MerchantParticipationRequest{}, notFound()
}

func (f *fakeRequests) ListByExternalMerchantID(
	_ context.Context,
	merchantID model.ExternalMerchantID,
	_ pagination.KeysetRequest,
) ([]model.MerchantParticipationRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var out []model.MerchantParticipationRequest

	for _, id := range f.order {
		request := f.byID[id]
		if request.ExternalMerchantID == merchantID {
			out = append(out, request)
		}
	}

	return out, nil
}

func (f *fakeRequests) List(
	_ context.Context,
	filter repo.MerchantParticipationRequestListFilter,
	_ pagination.KeysetRequest,
) ([]model.MerchantParticipationRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var out []model.MerchantParticipationRequest

	for _, id := range f.order {
		request := f.byID[id]
		if filter.Status != "" && request.Status != filter.Status {
			continue
		}

		if filter.ExternalMerchantID != nil && request.ExternalMerchantID != *filter.ExternalMerchantID {
			continue
		}

		out = append(out, request)
	}

	return out, nil
}

func (f *fakeRequests) FindOpenByExternalMerchantID(
	_ context.Context,
	merchantID model.ExternalMerchantID,
) (model.MerchantParticipationRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, request := range f.byID {
		if request.ExternalMerchantID == merchantID && request.Status.IsOpen() {
			return request, nil
		}
	}

	return model.MerchantParticipationRequest{}, notFound()
}

func (f *fakeRequests) Create(
	_ context.Context,
	params repo.CreateMerchantParticipationRequestParams,
) (model.MerchantParticipationRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, existing := range f.byID {
		if existing.CommandID == params.CommandID || existing.IdempotencyKey == params.IdempotencyKey {
			return model.MerchantParticipationRequest{}, cerr.Conflict(errors.New("duplicate command"))
		}

		if existing.ExternalMerchantID == params.ExternalMerchantID && existing.Status.IsOpen() {
			return model.MerchantParticipationRequest{}, cerr.Conflict(errors.New("open request exists"))
		}
	}

	request := model.MerchantParticipationRequest{
		ID:                        model.MerchantParticipationRequestID(uuid.New()),
		ExternalMerchantID:        params.ExternalMerchantID,
		MerchantProfileID:         params.MerchantProfileID,
		Status:                    model.SubmittedMerchantParticipationRequestStatus,
		SubmittedBy:               params.SubmittedBy,
		ActorKind:                 params.ActorKind,
		CommandID:                 params.CommandID,
		IdempotencyKey:            params.IdempotencyKey,
		IdempotencyFingerprint:    params.IdempotencyFingerprint,
		MerchantReferenceSnapshot: params.MerchantReferenceSnapshot,
		Payload:                   params.Payload,
		CreatedAt:                 params.CreatedAt,
		UpdatedAt:                 params.CreatedAt,
	}

	f.byID[request.ID] = request
	f.order = append(f.order, request.ID)

	return request, nil
}

func (f *fakeRequests) LockByID(
	ctx context.Context,
	id model.MerchantParticipationRequestID,
) (model.MerchantParticipationRequest, error) {
	return f.GetByID(ctx, id)
}

func (f *fakeRequests) UpdateReview(
	_ context.Context,
	params repo.UpdateMerchantParticipationRequestReviewParams,
) (model.MerchantParticipationRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	request, ok := f.byID[params.ID]
	if !ok {
		return model.MerchantParticipationRequest{}, notFound()
	}

	request.Status = params.Status
	request.MerchantProfileID = params.MerchantProfileID
	request.ReviewNotes = params.ReviewNotes
	request.LastDecisionID = params.LastDecisionID
	request.ReviewedBy = params.ReviewedBy
	request.ReviewedAt = params.ReviewedAt
	request.UpdatedAt = params.UpdatedAt
	f.byID[params.ID] = request

	return request, nil
}

func (f *fakeRequests) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.byID)
}

type assertErr string

func (e assertErr) Error() string { return string(e) }

type fakeReferenceVersions struct {
	repo.MerchantReferenceVersionTxQueryer
}

func (f *fakeReferenceVersions) Tx(repo.Tx) repo.MerchantReferenceVersionTxQueryer { return f }
func (*fakeReferenceVersions) OfficialMerchantFloor(context.Context, model.ExternalMerchantID) (*int64, error) {
	return nil, nil
}

func (*fakeReferenceVersions) Observe(_ context.Context, row repo.MerchantReferenceVersion) (int64, error) {
	return row.Version, nil
}

type fakeEvidence struct {
	repo.ManagedPolicy
	repo.ManagedPolicyTx
}

func (f *fakeEvidence) Tx(repo.Tx) repo.ManagedPolicyTx                                { return f }
func (*fakeEvidence) InsertDecisionReason(context.Context, model.DecisionReason) error { return nil }

// Activation uses real PostgreSQL repositories in the integration suite.
// Other operations must not touch these activation-only dependencies.
type unexpectedAgreementRepository struct{}

func (*unexpectedAgreementRepository) Conn(repo.Conn) repo.AgreementConnQueryer {
	panic("unexpected agreement repository connection")
}

func (*unexpectedAgreementRepository) Tx(repo.Tx) repo.AgreementTxQueryer {
	panic("unexpected agreement repository transaction")
}

type unexpectedParticipationStatusWriter struct{}

func (*unexpectedParticipationStatusWriter) ChangeParticipationStatus(
	context.Context,
	repo.Tx,
	model.MerchantProfileID,
	model.MerchantStatus,
	time.Time,
) (model.MerchantProfile, error) {
	panic("unexpected participation status write")
}

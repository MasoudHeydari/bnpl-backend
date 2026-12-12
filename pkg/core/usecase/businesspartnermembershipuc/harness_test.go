package businesspartnermembershipuc_test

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
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnermembershipuc"
)

type membershipHarness struct {
	uc            *businesspartnermembershipuc.UseCase
	pool          *mock.Pool
	conn          *mock.Conn
	tx            *mock.Tx
	decision      *mock.Decision
	decisionTx    *mock.DecisionTxQueryer
	memberships   *fakeMemberships
	creditOwners  *fakeCreditOwners
	decisionStore *decisionStore
	validator     *noopPartnerValidator
	partnerID     model.BusinessPartnerID
	creditOwnerID model.CreditOwnerID
	actorID       uuid.UUID
	now           time.Time
}

func newMembershipHarness(t *testing.T) *membershipHarness {
	t.Helper()

	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	tx := mock.NewTx(t)
	decision := mock.NewDecision(t)
	decisionTx := mock.NewDecisionTxQueryer(t)
	memberships := newFakeMemberships()
	creditOwners := newFakeCreditOwners()
	store := &decisionStore{byKey: map[string]model.Decision{}, byID: map[model.DecisionID]model.Decision{}}
	validator := &noopPartnerValidator{}
	now := time.Date(2026, time.December, 5, 14, 0, 0, 0, time.UTC)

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
	decisionTx.EXPECT().GetByID(testifymock.Anything, testifymock.Anything).
		RunAndReturn(store.GetByID).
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

	uc, err := businesspartnermembershipuc.New(
		pool,
		newFakePartners(),
		memberships,
		creditOwners,
		decision,
		validator,
		&fakeReceipts{rows: map[uuid.UUID]repo.CommandReceipt{}},
		adapterclock.NewFixed(now, time.UTC),
	)
	require.NoError(t, err)

	return &membershipHarness{
		uc:            uc,
		pool:          pool,
		conn:          conn,
		tx:            tx,
		decision:      decision,
		decisionTx:    decisionTx,
		memberships:   memberships,
		creditOwners:  creditOwners,
		decisionStore: store,
		validator:     validator,
		partnerID:     model.BusinessPartnerID(uuid.New()),
		creditOwnerID: model.CreditOwnerID(uuid.New()),
		actorID:       uuid.New(),
		now:           now,
	}
}

func (h *membershipHarness) seedActiveMembership() model.BusinessPartnerMembership {
	membership := model.BusinessPartnerMembership{
		ID:                    model.BusinessPartnerMembershipID(uuid.New()),
		EligibilityDecisionID: model.DecisionID(uuid.New()),
		BusinessPartnerID:     h.partnerID,
		CreditOwnerID:         h.creditOwnerID,
		Status:                model.ActiveBusinessPartnerMembershipStatus,
		CreatedAt:             h.now,
		UpdatedAt:             h.now,
	}
	h.memberships.put(membership)
	if err := h.memberships.Tx(nil).InsertEligibility(context.Background(), membership.EligibilityDecisionID, membership.BusinessPartnerID, membership.CreditOwnerID); err != nil {
		panic(err)
	}

	h.creditOwners.put(h.creditOwnerID, membership.ID)

	return membership
}

func (h *membershipHarness) commandInput(membershipID model.BusinessPartnerMembershipID, commandID uuid.UUID) businesspartnermembershipuc.MembershipInput {
	return businesspartnermembershipuc.MembershipInput{
		BusinessPartnerID: h.partnerID,
		MembershipID:      membershipID,
		CommandID:         commandID,
		ActorID:           h.actorID,
	}
}

type noopPartnerValidator struct {
	externalErr error
	localErr    error
}

func (n *noopPartnerValidator) ValidatePartnerForCreditTx(context.Context, repo.Tx, model.BusinessPartnerID) error {
	return n.localErr
}

func (n *noopPartnerValidator) ValidatePartnerForCredit(
	_ context.Context,
	_ model.BusinessPartnerID,
) (model.BusinessPartner, error) {
	return model.BusinessPartner{}, n.externalErr
}

type decisionStore struct {
	mu    sync.Mutex
	byKey map[string]model.Decision
	byID  map[model.DecisionID]model.Decision
}

func (s *decisionStore) GetByID(_ context.Context, id model.DecisionID) (model.Decision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	decision, ok := s.byID[id]
	if !ok {
		return model.Decision{}, cerr.ResourceNotFound(errors.New("decision not found"))
	}

	return decision, nil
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

	if existing, ok := s.byKey[key]; ok {
		if existing.IdempotencyFingerprint != fingerprint {
			return model.Decision{}, idempotencyConflict(errors.New("fingerprint mismatch"))
		}

		return existing, nil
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
	s.byKey[key] = decision
	s.byID[decision.ID] = decision

	return decision, nil
}

func (s *decisionStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.byKey)
}

func (s *decisionStore) lastCreated() model.Decision {
	s.mu.Lock()
	defer s.mu.Unlock()

	var latest model.Decision
	for _, decision := range s.byKey {
		if latest.ID.IsZero() || decision.CreatedAt.After(latest.CreatedAt) {
			latest = decision
		}
	}

	return latest
}

func (s *decisionStore) seed(decision model.Decision) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.byID[decision.ID] = decision
}

type fakeMemberships struct {
	mu            sync.Mutex
	byID          map[model.BusinessPartnerMembershipID]model.BusinessPartnerMembership
	eligibilities map[model.DecisionID]model.BusinessPartnerMembershipEligibility
}

func newFakeMemberships() *fakeMemberships {
	return &fakeMemberships{byID: map[model.BusinessPartnerMembershipID]model.BusinessPartnerMembership{}, eligibilities: map[model.DecisionID]model.BusinessPartnerMembershipEligibility{}}
}

func (f *fakeMemberships) put(m model.BusinessPartnerMembership) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.byID[m.ID] = m
}

func (f *fakeMemberships) Conn(repo.Conn) repo.BusinessPartnerMembershipConnQueryer {
	return fakeMembershipQueryer{store: f}
}

func (f *fakeMemberships) Tx(repo.Tx) repo.BusinessPartnerMembershipTxQueryer {
	return fakeMembershipQueryer{store: f}
}

type fakeMembershipQueryer struct {
	store *fakeMemberships
}

func (q fakeMembershipQueryer) GetByID(
	_ context.Context,
	id model.BusinessPartnerMembershipID,
) (model.BusinessPartnerMembership, error) {
	q.store.mu.Lock()
	defer q.store.mu.Unlock()

	membership, ok := q.store.byID[id]
	if !ok {
		return model.BusinessPartnerMembership{}, cerr.ResourceNotFound(errors.New("membership not found"))
	}

	return membership, nil
}

func (q fakeMembershipQueryer) ListByPartner(
	_ context.Context,
	_ model.BusinessPartnerID,
	_ uint,
) ([]model.BusinessPartnerMembership, error) {
	return nil, nil
}

func (q fakeMembershipQueryer) LockByID(
	ctx context.Context,
	id model.BusinessPartnerMembershipID,
) (model.BusinessPartnerMembership, error) {
	return q.GetByID(ctx, id)
}

func (q fakeMembershipQueryer) LockOpenByCreditOwner(
	_ context.Context,
	_ model.CreditOwnerID,
) (model.BusinessPartnerMembership, error) {
	return model.BusinessPartnerMembership{}, cerr.ResourceNotFound(errors.New("not found"))
}

func (q fakeMembershipQueryer) InsertEligibility(_ context.Context, d model.DecisionID, p model.BusinessPartnerID, o model.CreditOwnerID) error {
	q.store.mu.Lock()
	defer q.store.mu.Unlock()
	q.store.eligibilities[d] = model.BusinessPartnerMembershipEligibility{DecisionID: d, BusinessPartnerID: p, CreditOwnerID: o}
	return nil
}

func (q fakeMembershipQueryer) GetEligibility(_ context.Context, d model.DecisionID) (model.BusinessPartnerMembershipEligibility, error) {
	q.store.mu.Lock()
	defer q.store.mu.Unlock()
	b, ok := q.store.eligibilities[d]
	if !ok {
		return b, cerr.ResourceNotFound(errors.New("eligibility not found"))
	}

	for id, membership := range q.store.byID {
		if membership.EligibilityDecisionID == d {
			b.ConsumedBy = &id
			break
		}
	}

	return b, nil
}

func (q fakeMembershipQueryer) Insert(
	_ context.Context,
	p model.BusinessPartnerID,
	o model.CreditOwnerID,
	status model.BusinessPartnerMembershipStatus,
	eligibility model.DecisionID,
	last *model.DecisionID,
	createdAt time.Time,
	updatedAt time.Time,
) (model.BusinessPartnerMembership, error) {
	m := model.BusinessPartnerMembership{
		ID: model.BusinessPartnerMembershipID(uuid.New()), BusinessPartnerID: p, CreditOwnerID: o,
		Status: status, EligibilityDecisionID: eligibility, LastDecisionID: last, CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
	q.store.put(m)
	return m, nil
}

func (q fakeMembershipQueryer) UpdateStatus(
	_ context.Context,
	id model.BusinessPartnerMembershipID,
	status model.BusinessPartnerMembershipStatus,
	lastDecisionID *model.DecisionID,
	at time.Time,
) (model.BusinessPartnerMembership, error) {
	q.store.mu.Lock()
	defer q.store.mu.Unlock()

	membership, ok := q.store.byID[id]
	if !ok {
		return model.BusinessPartnerMembership{}, cerr.ResourceNotFound(errors.New("membership not found"))
	}

	if status == model.PendingTerminationBusinessPartnerMembershipStatus {
		previous := membership.Status
		membership.TerminationPriorStatus = &previous
		membership.TerminationRequestedAt = &at
	} else {
		membership.TerminationPriorStatus = nil
		membership.TerminationRequestedAt = nil
	}

	if status == model.SuspendedBusinessPartnerMembershipStatus && membership.Status == model.ActiveBusinessPartnerMembershipStatus {
		membership.SuspendedAt = &at
	}

	if status == model.TerminatedBusinessPartnerMembershipStatus {
		membership.TerminatedAt = &at
	}

	membership.Status = status
	membership.UpdatedAt = at
	if lastDecisionID != nil {
		membership.LastDecisionID = lastDecisionID
	}

	q.store.byID[id] = membership

	return membership, nil
}

type fakeCreditOwners struct {
	mu    sync.Mutex
	state map[model.CreditOwnerID]creditOwnerState
}

func newFakeCreditOwners() *fakeCreditOwners {
	return &fakeCreditOwners{state: map[model.CreditOwnerID]creditOwnerState{}}
}

func (f *fakeCreditOwners) putPersonal(ownerID model.CreditOwnerID) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.state[ownerID] = creditOwnerState{
		CreditOwnerCreditState: model.CreditOwnerCreditState{
			CreditOwnerID: ownerID,
			ActiveScope:   scopePtr(model.PersonalCreditScope),
		},
	}
}

func (f *fakeCreditOwners) put(ownerID model.CreditOwnerID, membershipID model.BusinessPartnerMembershipID) {
	f.mu.Lock()
	defer f.mu.Unlock()

	status := model.ActiveBusinessPartnerMembershipStatus
	f.state[ownerID] = creditOwnerState{
		CreditOwnerCreditState: model.CreditOwnerCreditState{
			CreditOwnerID:        ownerID,
			ActiveScope:          scopePtr(model.OrganizationalCreditScope),
			OpenMembershipID:     &membershipID,
			OpenMembershipStatus: &status,
		},
	}
}

func (f *fakeCreditOwners) setObligations(ownerID model.CreditOwnerID, obligations model.CreditOwnerObligations) {
	f.mu.Lock()
	defer f.mu.Unlock()

	state := f.state[ownerID]
	state.obligations = obligations
	f.state[ownerID] = state
}

func (f *fakeCreditOwners) Conn(repo.Conn) repo.CreditOwnerConnQueryer {
	return fakeCreditOwnerQueryer{store: f}
}

func (f *fakeCreditOwners) Tx(repo.Tx) repo.CreditOwnerTxQueryer {
	return fakeCreditOwnerQueryer{store: f}
}

type creditOwnerState struct {
	model.CreditOwnerCreditState
	obligations model.CreditOwnerObligations
}

type fakeCreditOwnerQueryer struct {
	store *fakeCreditOwners
}

func (q fakeCreditOwnerQueryer) GetCreditState(
	_ context.Context,
	id model.CreditOwnerID,
) (model.CreditOwnerCreditState, error) {
	return q.LockCreditState(context.Background(), id)
}

func (q fakeCreditOwnerQueryer) GetCreditStateByCustomer(
	_ context.Context,
	_ model.CustomerID,
) (model.CreditOwnerCreditState, error) {
	return model.CreditOwnerCreditState{}, errors.New("not implemented")
}

func (q fakeCreditOwnerQueryer) CountOpenObligations(
	_ context.Context,
	id model.CreditOwnerID,
) (model.CreditOwnerObligations, error) {
	q.store.mu.Lock()
	defer q.store.mu.Unlock()

	state, ok := q.store.state[id]
	if !ok {
		return model.CreditOwnerObligations{}, cerr.ResourceNotFound(errors.New("credit owner not found"))
	}

	return state.obligations, nil
}

func (q fakeCreditOwnerQueryer) LockCreditState(
	_ context.Context,
	id model.CreditOwnerID,
) (model.CreditOwnerCreditState, error) {
	q.store.mu.Lock()
	defer q.store.mu.Unlock()

	state, ok := q.store.state[id]
	if !ok {
		return model.CreditOwnerCreditState{}, cerr.ResourceNotFound(errors.New("credit owner not found"))
	}

	return state.CreditOwnerCreditState, nil
}

func (q fakeCreditOwnerQueryer) LockCreditStateByCustomer(
	ctx context.Context,
	_ model.CustomerID,
) (model.CreditOwnerCreditState, error) {
	return model.CreditOwnerCreditState{}, errors.New("not implemented")
}

func (q fakeCreditOwnerQueryer) SetCreditScope(
	_ context.Context,
	id model.CreditOwnerID,
	scope *model.CreditScope,
	openMembershipID *model.BusinessPartnerMembershipID,
) error {
	q.store.mu.Lock()
	defer q.store.mu.Unlock()

	state, ok := q.store.state[id]
	if !ok {
		return cerr.ResourceNotFound(errors.New("credit owner not found"))
	}

	state.ActiveScope = scope
	state.OpenMembershipID = openMembershipID
	q.store.state[id] = state

	return nil
}

func (q fakeCreditOwnerQueryer) ExpireCreditAccounts(
	_ context.Context,
	_ model.CreditOwnerID,
	_ time.Time,
) ([]model.CreditAccount, error) {
	return nil, nil
}

func scopePtr(scope model.CreditScope) *model.CreditScope {
	return &scope
}

type fakePartners struct{}

func newFakePartners() *fakePartners { return &fakePartners{} }

func (f *fakePartners) Conn(repo.Conn) repo.BusinessPartnerConnQueryer { return fakePartnerQueryer{f} }

func (f *fakePartners) Tx(repo.Tx) repo.BusinessPartnerTxQueryer { return fakePartnerQueryer{f} }

type fakePartnerQueryer struct {
	*fakePartners
}

func (fakePartnerQueryer) GetByID(
	_ context.Context,
	id model.BusinessPartnerID,
) (model.BusinessPartner, error) {
	return model.BusinessPartner{
		ID:     id,
		Status: model.ActiveBusinessPartnerStatus,
	}, nil
}

func (fakePartnerQueryer) GetByExternalOrganizationID(
	_ context.Context,
	_ model.ExternalOrganizationID,
) (model.BusinessPartner, error) {
	return model.BusinessPartner{}, cerr.ResourceNotFound(errors.New("not found"))
}

func (fakePartnerQueryer) LockByExternalOrganizationID(
	_ context.Context,
	_ model.ExternalOrganizationID,
) (model.BusinessPartner, error) {
	return model.BusinessPartner{}, cerr.ResourceNotFound(errors.New("not found"))
}

func (fakePartnerQueryer) Create(
	_ context.Context,
	_ model.ExternalOrganizationID,
	_ string,
	_ model.BusinessPartnerStatus,
	_ time.Time,
	_ time.Time,
) (model.BusinessPartner, error) {
	return model.BusinessPartner{}, errors.New("not implemented")
}

func (fakePartnerQueryer) LockByID(
	_ context.Context,
	id model.BusinessPartnerID,
) (model.BusinessPartner, error) {
	return model.BusinessPartner{ID: id, Status: model.ActiveBusinessPartnerStatus}, nil
}

func (fakePartnerQueryer) UpdateStatus(
	_ context.Context,
	id model.BusinessPartnerID,
	status model.BusinessPartnerStatus,
	_ time.Time,
) (model.BusinessPartner, error) {
	return model.BusinessPartner{ID: id, Status: status}, nil
}

func (fakePartnerQueryer) UpdateDisplayName(
	_ context.Context,
	id model.BusinessPartnerID,
	displayName string,
	_ time.Time,
) (model.BusinessPartner, error) {
	return model.BusinessPartner{ID: id, DisplayName: displayName}, nil
}

func idempotencyConflict(cause error) error {
	return cerr.NewPublic(
		cerr.CodeIdempotencyConflict,
		"error.idempotency_key_conflicts_with_an_existing_request",
		cause,
		cerr.Details{
			Fields: []string{"command_id"},
			Violations: []cerr.Violation{
				{
					Code:       "IDEMPOTENCY_CONFLICT",
					MessageKey: "error.idempotency_key_conflicts_with_an_existing_request",
					Fields:     []string{"command_id"},
				},
			},
		},
	)
}

type fakeReceipts struct {
	mu   sync.Mutex
	rows map[uuid.UUID]repo.CommandReceipt
}

func (s *fakeReceipts) Lock(context.Context, repo.Tx, uuid.UUID) error { return nil }
func (s *fakeReceipts) Read(ctx context.Context, _ repo.Conn, id uuid.UUID) (repo.CommandReceipt, error) {
	return s.Get(ctx, nil, id)
}
func (s *fakeReceipts) Get(_ context.Context, _ repo.Tx, id uuid.UUID) (repo.CommandReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.rows[id]
	if !ok {
		return row, cerr.ResourceNotFound(errors.New("receipt not found"))
	}

	return row, nil
}
func (s *fakeReceipts) Insert(_ context.Context, _ repo.Tx, r repo.CommandReceipt) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.rows[r.ID]; ok {
		return cerr.Conflict(errors.New("receipt exists"))
	}

	s.rows[r.ID] = r
	return nil
}

package merchanteligibilityuc_test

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
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchanteligibilityuc"
)

type harness struct {
	uc        *merchanteligibilityuc.UseCase
	profileTx *mock.MerchantProfileTxQueryer
	profileCn *mock.MerchantProfileConnQueryer
	plans     *fakePlans
	financing *fakeFinancing
	channels  *fakeChannels
	decisions *decisionStore
	merchantA model.ExternalMerchantID
	merchantB model.ExternalMerchantID
	profileA  model.MerchantProfile
	profileB  model.MerchantProfile
	adminID   model.SubjectID
	payIn4    model.FinancingPlan
	monthly   model.FinancingPlan
	retired   model.FinancingPlan
	now       time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()

	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	tx := mock.NewTx(t)
	decision := mock.NewDecision(t)
	decisionTx := mock.NewDecisionTxQueryer(t)
	profile := mock.NewMerchantProfile(t)
	profileTx := mock.NewMerchantProfileTxQueryer(t)
	profileConn := mock.NewMerchantProfileConnQueryer(t)
	store := &decisionStore{byKey: map[string]model.Decision{}}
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
	profile.EXPECT().Tx(tx).Return(profileTx).Maybe()
	profile.EXPECT().Conn(conn).Return(profileConn).Maybe()

	plans := newFakePlans()
	payIn4 := plans.add("pay_in_4", model.PayInInstallmentsCreditKind, model.ActiveFinancingPlanStatus, 4)
	monthly := plans.add("monthly", model.PayNextMonthCreditKind, model.ActiveFinancingPlanStatus, 1)
	retired := plans.add("pay_in_3", model.PayInInstallmentsCreditKind, model.RetiredFinancingPlanStatus, 3)

	financing := newFakeFinancing()
	channels := newFakeChannels()

	uc, err := merchanteligibilityuc.New(
		pool,
		profile,
		plans,
		financing,
		channels,
		decision,
		sha256fingerprint.New(),
		adapterclock.NewFixed(now, time.UTC),
	)
	require.NoError(t, err)

	h := &harness{
		uc:        uc,
		profileTx: profileTx,
		profileCn: profileConn,
		plans:     plans,
		financing: financing,
		channels:  channels,
		decisions: store,
		merchantA: model.ExternalMerchantID(uuid.New()),
		merchantB: model.ExternalMerchantID(uuid.New()),
		adminID:   model.SubjectID(uuid.New()),
		payIn4:    payIn4,
		monthly:   monthly,
		retired:   retired,
		now:       now,
	}

	h.profileA = h.seedProfile(h.merchantA, model.PendingReviewMerchantStatus)
	h.profileB = h.seedProfile(h.merchantB, model.PendingReviewMerchantStatus)

	return h
}

// seedProfile makes the profile resolvable by merchant id on Tx and Conn.
func (h *harness) seedProfile(merchantID model.ExternalMerchantID, status model.MerchantStatus) model.MerchantProfile {
	profile := model.MerchantProfile{
		ID:                 model.MerchantProfileID(uuid.New()),
		ExternalMerchantID: merchantID,
		Status:             status,
	}

	h.profileTx.EXPECT().GetByMerchantID(testifymock.Anything, merchantID).Return(profile, nil).Maybe()
	h.profileCn.EXPECT().GetByMerchantID(testifymock.Anything, merchantID).Return(profile, nil).Maybe()

	return profile
}

func (h *harness) noProfile(merchantID model.ExternalMerchantID) {
	h.profileTx.EXPECT().GetByMerchantID(testifymock.Anything, merchantID).
		Return(model.MerchantProfile{}, cerr.ResourceNotFound(errors.New("profile not found"))).
		Maybe()
	h.profileCn.EXPECT().GetByMerchantID(testifymock.Anything, merchantID).
		Return(model.MerchantProfile{}, cerr.ResourceNotFound(errors.New("profile not found"))).
		Maybe()
}

func merchantAuth(id model.ExternalMerchantID) permission.AuthContext {
	return permission.AuthContext{SubjectID: model.SubjectID(id)}
}

func (h *harness) adminAuth() permission.AuthContext {
	return permission.AuthContext{SubjectID: h.adminID}
}

func notFound() error { return cerr.ResourceNotFound(errors.New("not found")) }

// fakePlans serves financing plans; unexpected methods panic via the nil
// embedded interface.
type fakePlans struct {
	repo.FinancingPlanTxQueryer

	byCode   map[string]model.FinancingPlan
	versions map[model.FinancingPlanID]model.FinancingPlanVersion
}

func newFakePlans() *fakePlans {
	return &fakePlans{
		byCode:   map[string]model.FinancingPlan{},
		versions: map[model.FinancingPlanID]model.FinancingPlanVersion{},
	}
}

func (f *fakePlans) add(
	code string,
	kind model.CreditKind,
	status model.FinancingPlanStatus,
	installmentCount int,
) model.FinancingPlan {
	plan := model.FinancingPlan{
		ID:             model.FinancingPlanID(uuid.New()),
		Code:           code,
		Name:           code,
		CreditKind:     kind,
		Status:         status,
		CurrentVersion: 1,
	}

	f.byCode[code] = plan
	f.versions[plan.ID] = model.FinancingPlanVersion{PlanID: plan.ID, Version: 1, InstallmentCount: installmentCount}

	return plan
}

func (f *fakePlans) Conn(repo.Conn) repo.FinancingPlanConnQueryer { return f }

func (f *fakePlans) Tx(repo.Tx) repo.FinancingPlanTxQueryer { return f }

func (f *fakePlans) GetByCode(_ context.Context, code string) (model.FinancingPlan, error) {
	plan, ok := f.byCode[code]
	if !ok {
		return model.FinancingPlan{}, notFound()
	}

	return plan, nil
}

func (f *fakePlans) GetVersionByNumber(
	_ context.Context,
	planID model.FinancingPlanID,
	_ int,
) (model.FinancingPlanVersion, error) {
	version, ok := f.versions[planID]
	if !ok {
		return model.FinancingPlanVersion{}, notFound()
	}

	return version, nil
}

func (f *fakePlans) List(
	_ context.Context,
	filter repo.FinancingPlanListFilter,
) ([]model.FinancingPlan, error) {
	var out []model.FinancingPlan

	for _, plan := range f.byCode {
		if filter.Status != "" && plan.Status != filter.Status {
			continue
		}

		out = append(out, plan)
	}

	return out, nil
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
		return model.Decision{}, notFound()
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

// fakeFinancing is an in-memory financing eligibility store.
type fakeFinancing struct {
	mu   sync.Mutex
	rows map[model.MerchantFinancingEligibilityID]model.MerchantFinancingEligibility
}

func newFakeFinancing() *fakeFinancing {
	return &fakeFinancing{rows: map[model.MerchantFinancingEligibilityID]model.MerchantFinancingEligibility{}}
}

func (f *fakeFinancing) Conn(repo.Conn) repo.MerchantFinancingEligibilityConnQueryer { return f }

func (f *fakeFinancing) Tx(repo.Tx) repo.MerchantFinancingEligibilityTxQueryer { return f }

func (f *fakeFinancing) GetByID(
	_ context.Context,
	id model.MerchantFinancingEligibilityID,
) (model.MerchantFinancingEligibility, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	row, ok := f.rows[id]
	if !ok {
		return model.MerchantFinancingEligibility{}, notFound()
	}

	return row, nil
}

func (f *fakeFinancing) GetByMerchantAndPlan(
	_ context.Context,
	profileID model.MerchantProfileID,
	planID model.FinancingPlanID,
) (model.MerchantFinancingEligibility, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, row := range f.rows {
		if row.MerchantProfileID == profileID && row.FinancingPlanID == planID {
			return row, nil
		}
	}

	return model.MerchantFinancingEligibility{}, notFound()
}

func (f *fakeFinancing) LockByMerchantAndPlan(
	ctx context.Context,
	profileID model.MerchantProfileID,
	planID model.FinancingPlanID,
) (model.MerchantFinancingEligibility, error) {
	return f.GetByMerchantAndPlan(ctx, profileID, planID)
}

func (f *fakeFinancing) ListByMerchantProfileID(
	_ context.Context,
	profileID model.MerchantProfileID,
	status model.EligibilityStatus,
) ([]model.MerchantFinancingEligibility, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var out []model.MerchantFinancingEligibility

	for _, row := range f.rows {
		if row.MerchantProfileID == profileID && (status == "" || row.Status == status) {
			out = append(out, row)
		}
	}

	return out, nil
}

func (f *fakeFinancing) Create(
	_ context.Context,
	profileID model.MerchantProfileID,
	planID model.FinancingPlanID,
	status model.EligibilityStatus,
	requestedAt time.Time,
) (model.MerchantFinancingEligibility, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	row := model.MerchantFinancingEligibility{
		ID:                model.MerchantFinancingEligibilityID(uuid.New()),
		MerchantProfileID: profileID,
		FinancingPlanID:   planID,
		Status:            status,
		RequestedAt:       requestedAt,
		CreatedAt:         requestedAt,
		UpdatedAt:         requestedAt,
	}

	f.rows[row.ID] = row

	return row, nil
}

func (f *fakeFinancing) UpdateStatus(
	_ context.Context,
	id model.MerchantFinancingEligibilityID,
	status model.EligibilityStatus,
	decisionID *model.DecisionID,
	decidedAt *time.Time,
	updatedAt time.Time,
) (model.MerchantFinancingEligibility, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	row, ok := f.rows[id]
	if !ok {
		return model.MerchantFinancingEligibility{}, notFound()
	}

	row.Status = status
	row.LastDecisionID = decisionID
	row.DecidedAt = decidedAt
	row.UpdatedAt = updatedAt
	f.rows[id] = row

	return row, nil
}

func (f *fakeFinancing) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.rows)
}

// fakeChannels is an in-memory channel eligibility store.
type fakeChannels struct {
	mu   sync.Mutex
	rows map[model.MerchantPurchaseChannelEligibilityID]model.MerchantPurchaseChannelEligibility
}

func newFakeChannels() *fakeChannels {
	return &fakeChannels{rows: map[model.MerchantPurchaseChannelEligibilityID]model.MerchantPurchaseChannelEligibility{}}
}

func (f *fakeChannels) Conn(repo.Conn) repo.MerchantPurchaseChannelEligibilityConnQueryer { return f }

func (f *fakeChannels) Tx(repo.Tx) repo.MerchantPurchaseChannelEligibilityTxQueryer { return f }

func (f *fakeChannels) GetByID(
	_ context.Context,
	id model.MerchantPurchaseChannelEligibilityID,
) (model.MerchantPurchaseChannelEligibility, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	row, ok := f.rows[id]
	if !ok {
		return model.MerchantPurchaseChannelEligibility{}, notFound()
	}

	return row, nil
}

func (f *fakeChannels) GetByMerchantAndChannel(
	_ context.Context,
	profileID model.MerchantProfileID,
	channel model.PurchaseChannel,
) (model.MerchantPurchaseChannelEligibility, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, row := range f.rows {
		if row.MerchantProfileID == profileID && row.Channel == channel {
			return row, nil
		}
	}

	return model.MerchantPurchaseChannelEligibility{}, notFound()
}

func (f *fakeChannels) LockByMerchantAndChannel(
	ctx context.Context,
	profileID model.MerchantProfileID,
	channel model.PurchaseChannel,
) (model.MerchantPurchaseChannelEligibility, error) {
	return f.GetByMerchantAndChannel(ctx, profileID, channel)
}

func (f *fakeChannels) ListByMerchantProfileID(
	_ context.Context,
	profileID model.MerchantProfileID,
	status model.EligibilityStatus,
) ([]model.MerchantPurchaseChannelEligibility, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var out []model.MerchantPurchaseChannelEligibility

	for _, row := range f.rows {
		if row.MerchantProfileID == profileID && (status == "" || row.Status == status) {
			out = append(out, row)
		}
	}

	return out, nil
}

func (f *fakeChannels) Create(
	_ context.Context,
	profileID model.MerchantProfileID,
	channel model.PurchaseChannel,
	status model.EligibilityStatus,
	requestedAt time.Time,
) (model.MerchantPurchaseChannelEligibility, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	row := model.MerchantPurchaseChannelEligibility{
		ID:                model.MerchantPurchaseChannelEligibilityID(uuid.New()),
		MerchantProfileID: profileID,
		Channel:           channel,
		Status:            status,
		RequestedAt:       requestedAt,
		CreatedAt:         requestedAt,
		UpdatedAt:         requestedAt,
	}

	f.rows[row.ID] = row

	return row, nil
}

func (f *fakeChannels) UpdateStatus(
	_ context.Context,
	id model.MerchantPurchaseChannelEligibilityID,
	status model.EligibilityStatus,
	decisionID *model.DecisionID,
	decidedAt *time.Time,
	updatedAt time.Time,
) (model.MerchantPurchaseChannelEligibility, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	row, ok := f.rows[id]
	if !ok {
		return model.MerchantPurchaseChannelEligibility{}, notFound()
	}

	row.Status = status
	row.LastDecisionID = decisionID
	row.DecidedAt = decidedAt
	row.UpdatedAt = updatedAt
	f.rows[id] = row

	return row, nil
}

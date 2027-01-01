package financingplanuc

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type fakePool struct {
	repo.Pool
}

func (p fakePool) Conn(ctx context.Context, handler repo.ConnHandler) error {
	return handler(ctx, fakeConn{})
}

type fakeConn struct {
	repo.Conn
}

func (c fakeConn) Tx(ctx context.Context, handler repo.TxHandler) error {
	return handler(ctx, fakeTx{})
}

type fakeTx struct {
	repo.Tx
}

// fakePlans is an in-memory financing plan repository.
type fakeReceipts map[uuid.UUID]repo.CommandReceipt

func (r fakeReceipts) Read(ctx context.Context, _ repo.Conn, id uuid.UUID) (repo.CommandReceipt, error) {
	return r.Get(ctx, nil, id)
}
func (r fakeReceipts) Lock(context.Context, repo.Tx, uuid.UUID) error { return nil }
func (r fakeReceipts) Get(_ context.Context, _ repo.Tx, id uuid.UUID) (repo.CommandReceipt, error) {
	if receipt, ok := r[id]; ok {
		return receipt, nil
	}

	return repo.CommandReceipt{}, notFound()
}
func (r fakeReceipts) Insert(_ context.Context, _ repo.Tx, receipt repo.CommandReceipt) error {
	r[receipt.ID] = receipt
	return nil
}

type fakePlans struct {
	plans    map[model.FinancingPlanID]model.FinancingPlan
	versions map[model.FinancingPlanVersionID]model.FinancingPlanVersion
}

func newFakePlans() *fakePlans {
	return &fakePlans{
		plans:    map[model.FinancingPlanID]model.FinancingPlan{},
		versions: map[model.FinancingPlanVersionID]model.FinancingPlanVersion{},
	}
}

func (f *fakePlans) Conn(repo.Conn) repo.FinancingPlanConnQueryer { return fakeQueryer{store: f} }

func (f *fakePlans) Tx(repo.Tx) repo.FinancingPlanTxQueryer { return fakeQueryer{store: f} }

type fakeQueryer struct {
	store *fakePlans
}

func notFound() error { return cerr.ResourceNotFound(errors.New("not found")) }

func (q fakeQueryer) GetByID(_ context.Context, id model.FinancingPlanID) (model.FinancingPlan, error) {
	plan, ok := q.store.plans[id]
	if !ok {
		return model.FinancingPlan{}, notFound()
	}

	return plan, nil
}

func (q fakeQueryer) GetByCode(_ context.Context, code string) (model.FinancingPlan, error) {
	for _, plan := range q.store.plans {
		if plan.Code == code {
			return plan, nil
		}
	}

	return model.FinancingPlan{}, notFound()
}

func (q fakeQueryer) List(
	_ context.Context,
	filter repo.FinancingPlanListFilter,
) ([]model.FinancingPlan, error) {
	out := make([]model.FinancingPlan, 0)

	for _, plan := range q.store.plans {
		if filter.Status != "" && plan.Status != filter.Status {
			continue
		}

		if filter.CreditKind != "" && plan.CreditKind != filter.CreditKind {
			continue
		}

		if filter.AfterCode != "" && plan.Code <= filter.AfterCode {
			continue
		}

		out = append(out, plan)
	}

	slices.SortFunc(out, func(a, b model.FinancingPlan) int { return strings.Compare(a.Code, b.Code) })

	if len(out) > filter.Limit {
		out = out[:filter.Limit]
	}

	return out, nil
}

func (q fakeQueryer) GetVersion(
	_ context.Context,
	planID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.FinancingPlanVersion, error) {
	version, ok := q.store.versions[versionID]
	if !ok || version.PlanID != planID {
		return model.FinancingPlanVersion{}, notFound()
	}

	return version, nil
}

func (q fakeQueryer) GetVersionByNumber(
	_ context.Context,
	planID model.FinancingPlanID,
	number int,
) (model.FinancingPlanVersion, error) {
	for _, version := range q.store.versions {
		if version.PlanID == planID && version.Version == number {
			return version, nil
		}
	}

	return model.FinancingPlanVersion{}, notFound()
}

func (q fakeQueryer) ListVersions(
	_ context.Context,
	planID model.FinancingPlanID,
) ([]model.FinancingPlanVersion, error) {
	var out []model.FinancingPlanVersion

	for _, version := range q.store.versions {
		if version.PlanID == planID {
			out = append(out, version)
		}
	}

	slices.SortFunc(out, func(a, b model.FinancingPlanVersion) int { return a.Version - b.Version })

	return out, nil
}

func (q fakeQueryer) Create(
	ctx context.Context,
	code string,
	name string,
	kind model.CreditKind,
	status model.FinancingPlanStatus,
	catalog model.FinancingPlanCatalogRule,
	createdAt time.Time,
) (model.FinancingPlan, error) {
	if _, err := q.GetByCode(ctx, code); err == nil {
		return model.FinancingPlan{}, cerr.Conflict(errors.New("duplicate code"))
	}

	plan := model.FinancingPlan{
		ID:                 model.FinancingPlanID(uuid.New()),
		Code:               code,
		Name:               name,
		CreditKind:         kind,
		Status:             status,
		CatalogVisible:     catalog.Visible,
		CatalogRequestable: catalog.Requestable,
		CreatedAt:          createdAt,
		UpdatedAt:          createdAt,
	}
	q.store.plans[plan.ID] = plan

	return plan, nil
}

func (q fakeQueryer) LockByID(ctx context.Context, id model.FinancingPlanID) (model.FinancingPlan, error) {
	return q.GetByID(ctx, id)
}

func (q fakeQueryer) UpdateLifecycle(
	ctx context.Context,
	id model.FinancingPlanID,
	status model.FinancingPlanStatus,
	currentVersion int,
	updatedAt time.Time,
) (model.FinancingPlan, error) {
	plan, err := q.GetByID(ctx, id)
	if err != nil {
		return model.FinancingPlan{}, err
	}

	plan.Status = status
	plan.CurrentVersion = currentVersion
	plan.UpdatedAt = updatedAt
	q.store.plans[id] = plan

	return plan, nil
}

func (q fakeQueryer) CreateVersion(
	ctx context.Context,
	planID model.FinancingPlanID,
	count int,
	initial bool,
	scheduleJSON json.RawMessage,
	createdBy model.SubjectID,
	createdAt time.Time,
) (model.FinancingPlanVersion, error) {
	existing, _ := q.ListVersions(ctx, planID)

	version := model.FinancingPlanVersion{
		ID:                     model.FinancingPlanVersionID(uuid.New()),
		PlanID:                 planID,
		Version:                len(existing) + 1,
		InstallmentCount:       count,
		InitialPaymentRequired: initial,
		ScheduleJSON:           scheduleJSON,
		CreatedBy:              createdBy,
		CreatedAt:              createdAt,
	}
	q.store.versions[version.ID] = version

	return version, nil
}

func (q fakeQueryer) LockVersion(
	ctx context.Context,
	planID model.FinancingPlanID,
	versionID model.FinancingPlanVersionID,
) (model.FinancingPlanVersion, error) {
	return q.GetVersion(ctx, planID, versionID)
}

func (q fakeQueryer) MarkVersionPublished(
	_ context.Context,
	versionID model.FinancingPlanVersionID,
	publishedAt time.Time,
	publishedBy model.SubjectID,
) (model.FinancingPlanVersion, error) {
	version, ok := q.store.versions[versionID]
	if !ok {
		return model.FinancingPlanVersion{}, notFound()
	}

	version.PublishedAt = &publishedAt
	version.PublishedBy = &publishedBy
	q.store.versions[versionID] = version

	return version, nil
}

type harness struct {
	uc    *UseCase
	store *fakePlans
	actor model.SubjectID
	now   time.Time
}

func newHarness(t *testing.T) harness {
	t.Helper()

	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	store := newFakePlans()

	uc, err := New(fakePool{}, store, adapterclock.NewFixed(now, time.UTC), fakeReceipts{})
	require.NoError(t, err)

	return harness{uc: uc, store: store, actor: model.SubjectID(uuid.New()), now: now}
}

func (h harness) createPlan(t *testing.T, code string, kind model.CreditKind) model.FinancingPlan {
	t.Helper()

	plan, err := h.uc.CreatePlan(context.Background(), CreatePlanInput{CommandID: uuid.New(), Actor: h.actor,
		Code:       code,
		Name:       "Plan " + code,
		CreditKind: kind,
	})
	require.NoError(t, err)

	return plan
}

func (h harness) publishedVersion(
	t *testing.T,
	plan model.FinancingPlan,
	count int,
	initial bool,
) model.FinancingPlanVersion {
	t.Helper()

	draft, err := h.uc.CreateVersion(context.Background(), CreateVersionInput{CommandID: uuid.New(),
		PlanID:                 plan.ID,
		InstallmentCount:       count,
		InitialPaymentRequired: initial,
		Actor:                  h.actor,
	})
	require.NoError(t, err)

	published, err := h.uc.PublishVersion(context.Background(), PublishVersionInput{CommandID: uuid.New(),
		PlanID:    plan.ID,
		VersionID: draft.ID,
		Actor:     h.actor,
	})
	require.NoError(t, err)

	return published
}

func TestNewRequiresDependencies(t *testing.T) {
	t.Parallel()

	clk := adapterclock.NewFixed(time.Now(), time.UTC)

	_, err := New(nil, newFakePlans(), clk, fakeReceipts{})
	require.Error(t, err)

	_, err = New(fakePool{}, nil, clk, fakeReceipts{})
	require.Error(t, err)

	_, err = New(fakePool{}, newFakePlans(), nil, fakeReceipts{})
	require.Error(t, err)
}

func TestCreatePlanValidatesAndRejectsDuplicates(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	ctx := context.Background()

	plan := h.createPlan(t, "pay_in_4_upfront", model.PayInInstallmentsCreditKind)
	require.Equal(t, model.DraftFinancingPlanStatus, plan.Status)
	require.Zero(t, plan.CurrentVersion)

	_, err := h.uc.CreatePlan(ctx, CreatePlanInput{CommandID: uuid.New(), Actor: h.actor, Code: "pay_in_4_upfront", Name: "Again", CreditKind: model.PayInInstallmentsCreditKind})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

	_, err = h.uc.CreatePlan(ctx, CreatePlanInput{CommandID: uuid.New(), Actor: h.actor, Code: "Bad Code", Name: "x", CreditKind: model.PayInInstallmentsCreditKind})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))

	_, err = h.uc.CreatePlan(ctx, CreatePlanInput{CommandID: uuid.New(), Actor: h.actor, Code: "ok_code", Name: " ", CreditKind: model.PayInInstallmentsCreditKind})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))

	_, err = h.uc.CreatePlan(ctx, CreatePlanInput{CommandID: uuid.New(), Actor: h.actor, Code: "ok_code", Name: "x", CreditKind: "pay_in_4"})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))
}

func TestCreateVersionDerivesScheduleAndNumbersVersions(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	ctx := context.Background()
	plan := h.createPlan(t, "pay_in_5_upfront", model.PayInInstallmentsCreditKind)

	first, err := h.uc.CreateVersion(ctx, CreateVersionInput{CommandID: uuid.New(),
		PlanID: plan.ID, InstallmentCount: 5, InitialPaymentRequired: true, Actor: h.actor,
	})
	require.NoError(t, err)
	require.Equal(t, 1, first.Version)
	require.False(t, first.IsPublished())

	schedule, err := first.Schedule()
	require.NoError(t, err)
	require.Len(t, schedule.Installments, 5)
	require.Equal(t, model.AtPurchaseFinancingDue, schedule.Installments[0].DueKind)

	second, err := h.uc.CreateVersion(ctx, CreateVersionInput{CommandID: uuid.New(),
		PlanID: plan.ID, InstallmentCount: 5, InitialPaymentRequired: false, Actor: h.actor,
	})
	require.NoError(t, err)
	require.Equal(t, 2, second.Version)

	_, err = h.uc.CreateVersion(ctx, CreateVersionInput{CommandID: uuid.New(),
		PlanID: plan.ID, InstallmentCount: 1, Actor: h.actor,
	})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument), "count 1 is not installment credit")

	_, err = h.uc.CreateVersion(ctx, CreateVersionInput{CommandID: uuid.New(),
		PlanID: plan.ID, InstallmentCount: 3, Actor: model.SubjectID{},
	})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))

	_, err = h.uc.CreateVersion(ctx, CreateVersionInput{CommandID: uuid.New(),
		PlanID:           model.FinancingPlanID(uuid.New()),
		InstallmentCount: 3,
		Actor:            h.actor,
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
}

func TestMonthlyPlanUsesNextJalaliMonthStart(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	plan := h.createPlan(t, "monthly", model.PayNextMonthCreditKind)

	version := h.publishedVersion(t, plan, 1, false)

	schedule, err := version.Schedule()
	require.NoError(t, err)
	require.Equal(t, []model.FinancingScheduleEntry{
		{Sequence: 1, DueKind: model.NextJalaliMonthStartFinancingDue},
	}, schedule.Installments)
}

func TestPublishVersionIsOneTimeAndImmutable(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	ctx := context.Background()
	plan := h.createPlan(t, "pay_in_3", model.PayInInstallmentsCreditKind)

	published := h.publishedVersion(t, plan, 3, false)
	require.True(t, published.IsPublished())
	require.Equal(t, h.now, *published.PublishedAt)
	require.Equal(t, h.actor, *published.PublishedBy)

	_, err := h.uc.PublishVersion(ctx, PublishVersionInput{CommandID: uuid.New(),
		PlanID: plan.ID, VersionID: published.ID, Actor: model.SubjectID(uuid.New()),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	require.ErrorIs(t, err, model.ErrFinancingPlanVersionImmutable)

	stored := h.store.versions[published.ID]
	require.Equal(t, h.actor, *stored.PublishedBy, "publication evidence must not be overwritten")
}

func TestActivatePlanRequiresPublishedVersionAndMovesCurrentVersion(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	ctx := context.Background()
	plan := h.createPlan(t, "pay_in_4", model.PayInInstallmentsCreditKind)

	draft, err := h.uc.CreateVersion(ctx, CreateVersionInput{CommandID: uuid.New(),
		PlanID: plan.ID, InstallmentCount: 4, Actor: h.actor,
	})
	require.NoError(t, err)

	_, err = h.uc.ActivatePlan(ctx, ActivatePlanInput{CommandID: uuid.New(), Actor: h.actor, PlanID: plan.ID, VersionID: draft.ID})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	require.ErrorIs(t, err, model.ErrFinancingPlanVersionNotPublished)

	published, err := h.uc.PublishVersion(ctx, PublishVersionInput{CommandID: uuid.New(),
		PlanID: plan.ID, VersionID: draft.ID, Actor: h.actor,
	})
	require.NoError(t, err)

	active, err := h.uc.ActivatePlan(ctx, ActivatePlanInput{CommandID: uuid.New(), Actor: h.actor, PlanID: plan.ID, VersionID: published.ID})
	require.NoError(t, err)
	require.Equal(t, model.ActiveFinancingPlanStatus, active.Status)
	require.Equal(t, 1, active.CurrentVersion)

	second := h.publishedVersion(t, plan, 4, true)

	moved, err := h.uc.ActivatePlan(ctx, ActivatePlanInput{CommandID: uuid.New(), Actor: h.actor, PlanID: plan.ID, VersionID: second.ID})
	require.NoError(t, err)
	require.Equal(t, 2, moved.CurrentVersion)

	_, err = h.uc.ActivatePlan(ctx, ActivatePlanInput{CommandID: uuid.New(), Actor: h.actor,
		PlanID: plan.ID, VersionID: model.FinancingPlanVersionID(uuid.New()),
	})
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
}

func TestRetirePlanBlocksFurtherChangesAndIsIdempotent(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	ctx := context.Background()
	plan := h.createPlan(t, "pay_in_3", model.PayInInstallmentsCreditKind)
	published := h.publishedVersion(t, plan, 3, false)

	_, err := h.uc.ActivatePlan(ctx, ActivatePlanInput{CommandID: uuid.New(), Actor: h.actor, PlanID: plan.ID, VersionID: published.ID})
	require.NoError(t, err)

	retired, err := h.uc.RetirePlan(ctx, RetirePlanInput{CommandID: uuid.New(), Actor: h.actor, PlanID: plan.ID})
	require.NoError(t, err)
	require.Equal(t, model.RetiredFinancingPlanStatus, retired.Status)
	require.Equal(t, 1, retired.CurrentVersion)

	again, err := h.uc.RetirePlan(ctx, RetirePlanInput{CommandID: uuid.New(), Actor: h.actor, PlanID: plan.ID})
	require.NoError(t, err)
	require.Equal(t, retired, again)

	_, err = h.uc.CreateVersion(ctx, CreateVersionInput{CommandID: uuid.New(), PlanID: plan.ID, InstallmentCount: 3, Actor: h.actor})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

	_, err = h.uc.ActivatePlan(ctx, ActivatePlanInput{CommandID: uuid.New(), Actor: h.actor, PlanID: plan.ID, VersionID: published.ID})
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	require.ErrorIs(t, err, model.ErrFinancingPlanRetired)
}

func TestListPagesAndReturnsEmptySuccessfully(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	ctx := context.Background()

	empty, err := h.uc.List(ctx, ListInput{})
	require.NoError(t, err)
	require.NotNil(t, empty.Plans)
	require.Empty(t, empty.Plans)

	h.createPlan(t, "a_plan", model.PayInInstallmentsCreditKind)
	h.createPlan(t, "b_plan", model.PayInInstallmentsCreditKind)
	h.createPlan(t, "c_monthly", model.PayNextMonthCreditKind)

	page, err := h.uc.List(ctx, ListInput{Limit: 2})
	require.NoError(t, err)
	require.Len(t, page.Plans, 2)
	require.Equal(t, "b_plan", page.NextAfterCode)

	next, err := h.uc.List(ctx, ListInput{Limit: 2, AfterCode: page.NextAfterCode})
	require.NoError(t, err)
	require.Len(t, next.Plans, 1)
	require.Empty(t, next.NextAfterCode)

	monthly, err := h.uc.List(ctx, ListInput{CreditKind: model.PayNextMonthCreditKind})
	require.NoError(t, err)
	require.Len(t, monthly.Plans, 1)

	_, err = h.uc.List(ctx, ListInput{Limit: MaxListLimit + 1})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))

	_, err = h.uc.List(ctx, ListInput{Status: "paused"})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))
}

func TestGetReturnsPlanWithVersions(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	ctx := context.Background()
	plan := h.createPlan(t, "pay_in_3", model.PayInInstallmentsCreditKind)

	detail, err := h.uc.Get(ctx, plan.ID)
	require.NoError(t, err)
	require.NotNil(t, detail.Versions)
	require.Empty(t, detail.Versions)

	published := h.publishedVersion(t, plan, 3, false)

	detail, err = h.uc.Get(ctx, plan.ID)
	require.NoError(t, err)
	require.Len(t, detail.Versions, 1)

	version, err := h.uc.GetVersion(ctx, plan.ID, published.ID)
	require.NoError(t, err)
	require.Equal(t, published.ID, version.ID)

	_, err = h.uc.Get(ctx, model.FinancingPlanID(uuid.New()))
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))
}

func TestDurableLifecycleCommandsReplayOriginalResults(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	create := CreatePlanInput{CommandID: uuid.New(), Actor: h.actor, Code: "retail_test", Name: "Test Plan", CreditKind: model.PayInInstallmentsCreditKind}
	plan, err := h.uc.CreatePlan(ctx, create)
	require.NoError(t, err)
	draftInput := CreateVersionInput{CommandID: uuid.New(), PlanID: plan.ID, InstallmentCount: 3, Actor: h.actor}
	draft, err := h.uc.CreateVersion(ctx, draftInput)
	require.NoError(t, err)
	publish := PublishVersionInput{CommandID: uuid.New(), PlanID: plan.ID, VersionID: draft.ID, Actor: h.actor}
	published, err := h.uc.PublishVersion(ctx, publish)
	require.NoError(t, err)
	activate := ActivatePlanInput{CommandID: uuid.New(), PlanID: plan.ID, VersionID: published.ID, Actor: h.actor}
	active, err := h.uc.ActivatePlan(ctx, activate)
	require.NoError(t, err)
	second := h.publishedVersion(t, plan, 4, false)
	moved, err := h.uc.ActivatePlan(ctx, ActivatePlanInput{CommandID: uuid.New(), PlanID: plan.ID, VersionID: second.ID, Actor: h.actor})
	require.NoError(t, err)
	activeReplay, err := h.uc.ActivatePlan(ctx, activate)
	require.NoError(t, err)
	require.Equal(t, active, activeReplay)
	require.Equal(t, moved, h.store.plans[plan.ID], "a delayed retry cannot reset current version")

	retire := RetirePlanInput{CommandID: uuid.New(), PlanID: plan.ID, Actor: h.actor}
	retired, err := h.uc.RetirePlan(ctx, retire)
	require.NoError(t, err)
	retiredReplay, err := h.uc.RetirePlan(ctx, retire)
	require.NoError(t, err)
	require.Equal(t, retired, retiredReplay)

	draftReplay, err := h.uc.CreateVersion(ctx, draftInput)
	require.NoError(t, err)
	require.Equal(t, draft.ID, draftReplay.ID)
	require.False(t, draftReplay.IsPublished(), "replay is the draft snapshot, not the current publication")
	publishedReplay, err := h.uc.PublishVersion(ctx, publish)
	require.NoError(t, err)
	require.Equal(t, published.ID, publishedReplay.ID)
	require.Equal(t, published.PublishedAt, publishedReplay.PublishedAt)
	replayedCreation, err := h.uc.CreatePlan(ctx, create)
	require.NoError(t, err)
	require.Equal(t, plan, replayedCreation)
	require.Len(t, h.store.plans, 1)
	require.Len(t, h.store.versions, 2)

	differentActor := activate
	differentActor.Actor = model.SubjectID(uuid.New())
	_, err = h.uc.ActivatePlan(ctx, differentActor)
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
	_, err = h.uc.RetirePlan(ctx, RetirePlanInput{CommandID: activate.CommandID, PlanID: plan.ID, Actor: h.actor})
	require.True(t, cerr.IsCode(err, cerr.CodeIdempotencyConflict))
}

func (s fakeQueryer) LockByIDs(context.Context, []model.FinancingPlanID) ([]model.FinancingPlan, error) {
	return nil, errors.New("stub: batch financing plan lock not supported")
}

func (s fakeQueryer) GetVersionsByIDs(context.Context, []model.FinancingPlanVersionID) ([]model.FinancingPlanVersion, error) {
	return nil, errors.New("stub: batch exact financing versions not supported")
}

func (s fakeQueryer) GetCurrentVersionsByPlanIDs(context.Context, []model.FinancingPlanID) ([]model.FinancingPlanVersion, error) {
	return nil, errors.New("stub: batch current financing versions not supported")
}

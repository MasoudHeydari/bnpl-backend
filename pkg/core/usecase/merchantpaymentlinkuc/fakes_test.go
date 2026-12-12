package merchantpaymentlinkuc

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	merchantfake "github.com/parstis/bnpl-backend/pkg/adapter/external/merchant/fake"
	cachenoop "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/cache/noop"
	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cache"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func notFound() error { return cerr.ResourceNotFound(fmt.Errorf("not found")) }

type fakeProfiles struct {
	mu       sync.Mutex
	profiles map[model.ExternalMerchantID]model.MerchantProfile
}

type fakeProfileTx struct {
	repo.MerchantProfileTxQueryer
	parent *fakeProfiles
}

func (f *fakeProfiles) tx() fakeProfileTx { return fakeProfileTx{parent: f} }

func (q fakeProfileTx) GetByMerchantID(
	_ context.Context,
	merchantID model.ExternalMerchantID,
) (model.MerchantProfile, error) {
	q.parent.mu.Lock()
	defer q.parent.mu.Unlock()

	profile, ok := q.parent.profiles[merchantID]
	if !ok {
		return model.MerchantProfile{}, notFound()
	}

	return profile, nil
}

func (q fakeProfileTx) LockByID(_ context.Context, id model.MerchantProfileID) (model.MerchantProfile, error) {
	q.parent.mu.Lock()
	defer q.parent.mu.Unlock()

	for _, profile := range q.parent.profiles {
		if profile.ID == id {
			return profile, nil
		}
	}

	return model.MerchantProfile{}, notFound()
}

type fakeOutlets struct {
	mu         sync.Mutex
	byExternal map[model.ExternalOutletID]model.MerchantOutlet
}

type fakeOutletTx struct {
	repo.MerchantOutletTxQueryer
	parent *fakeOutlets
}

func (f *fakeOutlets) tx() fakeOutletTx { return fakeOutletTx{parent: f} }

func (q fakeOutletTx) LockByOutletID(
	_ context.Context,
	outletID model.ExternalOutletID,
) (model.MerchantOutlet, error) {
	q.parent.mu.Lock()
	defer q.parent.mu.Unlock()

	outlet, ok := q.parent.byExternal[outletID]
	if !ok {
		return model.MerchantOutlet{}, notFound()
	}

	return outlet, nil
}

type fakePresences struct {
	mu        sync.Mutex
	presences []model.MerchantPresence
}

type fakePresenceTx struct {
	repo.MerchantPresenceTxQueryer
	parent *fakePresences
}

func (f *fakePresences) tx() fakePresenceTx { return fakePresenceTx{parent: f} }

func (q fakePresenceTx) GetByExternalPresenceID(
	_ context.Context,
	presenceID model.ExternalMerchantPresenceID,
) (model.MerchantPresence, error) {
	q.parent.mu.Lock()
	defer q.parent.mu.Unlock()

	for _, presence := range q.parent.presences {
		if presence.ExternalPresenceID == presenceID {
			return presence, nil
		}
	}

	return model.MerchantPresence{}, notFound()
}

func (q fakePresenceTx) GetByID(_ context.Context, id model.MerchantPresenceID) (model.MerchantPresence, error) {
	q.parent.mu.Lock()
	defer q.parent.mu.Unlock()

	for _, presence := range q.parent.presences {
		if presence.ID == id {
			return presence, nil
		}
	}

	return model.MerchantPresence{}, notFound()
}

func (q fakePresenceTx) LockByExternalPresenceID(
	ctx context.Context,
	presenceID model.ExternalMerchantPresenceID,
) (model.MerchantPresence, error) {
	return q.GetByExternalPresenceID(ctx, presenceID)
}

func (q fakePresenceTx) UpsertProjection(
	_ context.Context,
	presence model.MerchantPresence,
	now time.Time,
) (model.MerchantPresence, error) {
	q.parent.mu.Lock()
	defer q.parent.mu.Unlock()

	for i, existing := range q.parent.presences {
		if existing.ExternalPresenceID != presence.ExternalPresenceID {
			continue
		}

		if existing.AggregateVersion >= presence.AggregateVersion {
			return existing, nil
		}

		existing.Kind = presence.Kind
		existing.Status = presence.Status
		existing.DisplayName = presence.DisplayName
		existing.AggregateVersion = presence.AggregateVersion
		existing.UpdatedAt = now
		q.parent.presences[i] = existing

		return existing, nil
	}

	presence.ID = model.MerchantPresenceID(uuid.New())
	presence.CreatedAt = now
	presence.UpdatedAt = now
	q.parent.presences = append(q.parent.presences, presence)

	return presence, nil
}

type fakeLinks struct {
	mu         sync.Mutex
	links      []model.MerchantPaymentLink
	deliveries []model.MerchantPaymentLinkIssuanceDelivery
}

var (
	_ repo.MerchantPaymentLinkTxQueryer   = (*fakeLinks)(nil)
	_ repo.MerchantPaymentLinkConnQueryer = (*fakeLinks)(nil)
)

func (f *fakeLinks) GetByID(_ context.Context, id model.MerchantPaymentLinkID) (model.MerchantPaymentLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, link := range f.links {
		if link.ID == id {
			return link, nil
		}
	}

	return model.MerchantPaymentLink{}, notFound()
}

func (f *fakeLinks) GetByPublicToken(_ context.Context, publicToken string) (model.MerchantPaymentLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, link := range f.links {
		if link.PublicToken == publicToken {
			return link, nil
		}
	}

	return model.MerchantPaymentLink{}, notFound()
}

func (f *fakeLinks) GetActiveByRoot(
	_ context.Context,
	rootID model.MerchantPaymentLinkID,
) (model.MerchantPaymentLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, link := range f.links {
		if link.RootLinkID == rootID && link.Status == model.ActiveMerchantPaymentLinkStatus {
			return link, nil
		}
	}

	return model.MerchantPaymentLink{}, notFound()
}

func (f *fakeLinks) ListByMerchant(
	_ context.Context,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
) ([]model.MerchantPaymentLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]model.MerchantPaymentLink, 0)
	for _, link := range f.links {
		if link.ExternalMerchantID == merchantID &&
			scope.AllowsOutlet(link.ExternalOutletID) &&
			(link.Status == model.ActiveMerchantPaymentLinkStatus ||
				link.Status == model.RetiringMerchantPaymentLinkStatus) {
			out = append(out, link)
		}
	}

	return out, nil
}

func (f *fakeLinks) ListHistoryByRoot(
	_ context.Context,
	rootID model.MerchantPaymentLinkID,
) ([]model.MerchantPaymentLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]model.MerchantPaymentLink, 0)
	for _, link := range f.links {
		if link.RootLinkID == rootID {
			out = append(out, link)
		}
	}

	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Version > out[i].Version {
				out[i], out[j] = out[j], out[i]
			}
		}
	}

	return out, nil
}

func (f *fakeLinks) LockByID(ctx context.Context, id model.MerchantPaymentLinkID) (model.MerchantPaymentLink, error) {
	return f.GetByID(ctx, id)
}

func (f *fakeLinks) LockActiveByRoot(
	ctx context.Context,
	rootID model.MerchantPaymentLinkID,
) (model.MerchantPaymentLink, error) {
	return f.GetActiveByRoot(ctx, rootID)
}

func (f *fakeLinks) LockRotationParents(context.Context, model.MerchantPaymentLink) error {
	return nil
}

func (f *fakeLinks) LockVersionsForRotation(
	_ context.Context,
	rootID model.MerchantPaymentLinkID,
) ([]model.MerchantPaymentLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]model.MerchantPaymentLink, 0)
	for _, link := range f.links {
		if link.RootLinkID == rootID &&
			(link.Status == model.ActiveMerchantPaymentLinkStatus ||
				link.Status == model.RetiringMerchantPaymentLinkStatus) {
			out = append(out, link)
		}
	}

	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Version < out[i].Version {
				out[i], out[j] = out[j], out[i]
			}
		}
	}

	return out, nil
}

func (f *fakeLinks) Create(_ context.Context, link model.MerchantPaymentLink) (model.MerchantPaymentLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, existing := range f.links {
		if existing.PublicToken == link.PublicToken {
			return model.MerchantPaymentLink{}, cerr.Conflict(fmt.Errorf("public token taken"))
		}

		if existing.RootLinkID == link.RootLinkID &&
			existing.Status == model.ActiveMerchantPaymentLinkStatus &&
			link.Status == model.ActiveMerchantPaymentLinkStatus {
			return model.MerchantPaymentLink{}, cerr.Conflict(fmt.Errorf("active version exists"))
		}
	}

	f.links = append(f.links, link)

	return link, nil
}

func (f *fakeLinks) MarkRetiring(
	_ context.Context,
	id model.MerchantPaymentLinkID,
	validUntil time.Time,
	now time.Time,
) (model.MerchantPaymentLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for i, link := range f.links {
		if link.ID != id {
			continue
		}

		if link.Status != model.ActiveMerchantPaymentLinkStatus {
			return model.MerchantPaymentLink{}, notFound()
		}

		link.Status = model.RetiringMerchantPaymentLinkStatus
		until := validUntil
		link.ValidUntil = &until
		link.UpdatedAt = now
		f.links[i] = link

		return link, nil
	}

	return model.MerchantPaymentLink{}, notFound()
}

func (f *fakeLinks) MarkExpired(
	_ context.Context,
	id model.MerchantPaymentLinkID,
	now time.Time,
) (model.MerchantPaymentLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for i, link := range f.links {
		if link.ID != id {
			continue
		}

		if link.Status != model.RetiringMerchantPaymentLinkStatus {
			return model.MerchantPaymentLink{}, notFound()
		}

		link.Status = model.ExpiredMerchantPaymentLinkStatus
		link.UpdatedAt = now
		f.links[i] = link

		return link, nil
	}

	return model.MerchantPaymentLink{}, notFound()
}

func (f *fakeLinks) MarkRevoked(
	_ context.Context,
	id model.MerchantPaymentLinkID,
	now time.Time,
) (model.MerchantPaymentLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for i, link := range f.links {
		if link.ID != id {
			continue
		}

		if link.Status != model.ActiveMerchantPaymentLinkStatus &&
			link.Status != model.RetiringMerchantPaymentLinkStatus {
			return model.MerchantPaymentLink{}, notFound()
		}

		link.Status = model.RevokedMerchantPaymentLinkStatus
		link.UpdatedAt = now
		f.links[i] = link

		return link, nil
	}

	return model.MerchantPaymentLink{}, notFound()
}

func (f *fakeLinks) ClaimDueRetiring(
	_ context.Context,
	now time.Time,
	limit int,
) ([]model.MerchantPaymentLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]model.MerchantPaymentLink, 0)
	for _, link := range f.links {
		if link.Status == model.RetiringMerchantPaymentLinkStatus &&
			link.ValidUntil != nil &&
			!link.ValidUntil.After(now) {
			out = append(out, link)
			if len(out) >= limit {
				break
			}
		}
	}

	return out, nil
}

func (f *fakeLinks) GetIssuanceDeliveryByRootIdempotencyKey(
	_ context.Context,
	rootID model.MerchantPaymentLinkID,
	idempotencyKey string,
) (model.MerchantPaymentLinkIssuanceDelivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, delivery := range f.deliveries {
		if delivery.RootLinkID == rootID && delivery.IdempotencyKey == idempotencyKey {
			return delivery, nil
		}
	}

	return model.MerchantPaymentLinkIssuanceDelivery{}, notFound()
}

func (f *fakeLinks) GetIssuanceDeliveryByMerchantIdempotencyKey(
	_ context.Context,
	merchantID model.ExternalMerchantID,
	idempotencyKey string,
) (model.MerchantPaymentLinkIssuanceDelivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for _, delivery := range f.deliveries {
		if delivery.ExternalMerchantID == merchantID && delivery.IdempotencyKey == idempotencyKey {
			return delivery, nil
		}
	}

	return model.MerchantPaymentLinkIssuanceDelivery{}, notFound()
}

func (f *fakeLinks) CreateIssuanceDelivery(
	_ context.Context,
	delivery model.MerchantPaymentLinkIssuanceDelivery,
) (model.MerchantPaymentLinkIssuanceDelivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	delivery.ID = model.MerchantPaymentLinkIssuanceDeliveryID(uuid.New())
	f.deliveries = append(f.deliveries, delivery)

	return delivery, nil
}

func (f *fakeLinks) MarkIssuanceDeliveryConsumed(
	_ context.Context,
	id model.MerchantPaymentLinkIssuanceDeliveryID,
	consumedAt time.Time,
) (model.MerchantPaymentLinkIssuanceDelivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for i, delivery := range f.deliveries {
		if delivery.ID != id {
			continue
		}

		if delivery.ConsumedAt == nil {
			delivery.ConsumedAt = &consumedAt
			f.deliveries[i] = delivery
		}

		return delivery, nil
	}

	return model.MerchantPaymentLinkIssuanceDelivery{}, notFound()
}

type harness struct {
	t          *testing.T
	ctx        context.Context
	now        time.Time
	uc         *UseCase
	pool       *mock.Pool
	profiles   *fakeProfiles
	outlets    *fakeOutlets
	presences  *fakePresences
	links      *fakeLinks
	presence   *merchantfake.PresenceClient
	merchantID model.ExternalMerchantID
	outletID   model.ExternalOutletID
	presenceID model.ExternalMerchantPresenceID
}

const (
	testDefaultGrace = time.Hour
	testMaxGrace     = 24 * time.Hour
	testDeliveryTTL  = 15 * time.Minute
)

func newHarness(t *testing.T) *harness {
	t.Helper()

	now := time.Date(2026, time.August, 9, 12, 0, 0, 0, time.UTC)
	merchantID := model.ExternalMerchantID(uuid.New())
	outletID := model.ExternalOutletID(uuid.New())
	presenceID := model.ExternalMerchantPresenceID(uuid.New())
	profileID := model.MerchantProfileID(uuid.New())
	outletInternal := model.MerchantOutletID(uuid.New())

	h := &harness{
		t:          t,
		ctx:        context.Background(),
		now:        now,
		pool:       mock.NewPool(t),
		merchantID: merchantID,
		outletID:   outletID,
		presenceID: presenceID,
		profiles: &fakeProfiles{profiles: map[model.ExternalMerchantID]model.MerchantProfile{
			merchantID: {
				ID:                 profileID,
				ExternalMerchantID: merchantID,
				Status:             model.ActiveMerchantStatus,
			},
		}},
		outlets: &fakeOutlets{byExternal: map[model.ExternalOutletID]model.MerchantOutlet{
			outletID: {
				ID:                 outletInternal,
				MerchantProfileID:  profileID,
				ExternalMerchantID: merchantID,
				ExternalOutletID:   outletID,
				Status:             model.ActiveOutletStatus,
				Presences:          []model.OutletPresence{model.OutletPresenceVirtual},
				Jurisdiction:       model.IRJurisdiction,
			},
		}},
		presences: &fakePresences{},
		links:     &fakeLinks{},
		presence:  merchantfake.NewPresenceClient(),
	}

	h.presence.SetPresence(extmerchant.PresenceRef{
		PresenceID:       presenceID,
		MerchantID:       merchantID,
		OutletID:         outletID,
		Kind:             model.OutletPresenceVirtual,
		Status:           extmerchant.OperationalStatusActive,
		DisplayName:      "Storefront",
		AggregateVersion: 1,
	})

	conn := mock.NewConn(t)
	tx := mock.NewTx(t)
	h.pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		}).Maybe()
	// The fake maps protect individual calls only. Serialize transaction
	// callbacks so another writer cannot see a half-completed rotation.
	// PostgreSQL integration tests exercise the narrower root fence.
	var txMu sync.Mutex
	conn.EXPECT().Tx(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, handler repo.TxHandler) error {
			txMu.Lock()
			defer txMu.Unlock()

			return handler(ctx, tx)
		}).Maybe()

	profilesRepo := mock.NewMerchantProfile(t)
	profilesRepo.EXPECT().Tx(testifymock.Anything).Return(h.profiles.tx()).Maybe()
	profilesRepo.EXPECT().Conn(testifymock.Anything).
		RunAndReturn(func(repo.Conn) repo.MerchantProfileConnQueryer {
			panic("merchant profile Conn is not used by this use case")
		}).Maybe()

	outletsRepo := mock.NewMerchantOutlet(t)
	outletsRepo.EXPECT().Tx(testifymock.Anything).Return(h.outlets.tx()).Maybe()
	outletsRepo.EXPECT().Conn(testifymock.Anything).
		RunAndReturn(func(repo.Conn) repo.MerchantOutletConnQueryer {
			panic("merchant outlet Conn is not used by this use case")
		}).Maybe()

	presencesRepo := mock.NewMerchantPresence(t)
	presencesRepo.EXPECT().Tx(testifymock.Anything).Return(h.presences.tx()).Maybe()
	presencesRepo.EXPECT().Conn(testifymock.Anything).
		RunAndReturn(func(repo.Conn) repo.MerchantPresenceConnQueryer {
			panic("merchant presence Conn is not used by this use case")
		}).Maybe()

	linksRepo := mock.NewMerchantPaymentLink(t)
	linksRepo.EXPECT().Tx(testifymock.Anything).Return(h.links).Maybe()
	linksRepo.EXPECT().Conn(testifymock.Anything).Return(h.links).Maybe()

	uc, err := New(
		h.pool,
		profilesRepo,
		outletsRepo,
		presencesRepo,
		linksRepo,
		h.presence,
		adapterclock.NewFixed(now, time.UTC),
		cachenoop.New(),
		false,
		Config{
			DefaultGrace:        testDefaultGrace,
			MaxGrace:            testMaxGrace,
			IssuanceDeliveryTTL: testDeliveryTTL,
			ExpireBatchSize:     100,
		},
	)
	require.NoError(t, err)

	h.uc = uc

	return h
}

func newHarnessWithCache(
	t *testing.T,
	cacheStore cache.Cache,
	rateLimitEnforcing bool,
	rateLimit ResolveRateLimitConfig,
) *harness {
	t.Helper()

	h := newHarness(t)
	h.uc.cache = cacheStore
	h.uc.rateLimitEnforcing = rateLimitEnforcing
	h.uc.cfg.ResolveRateLimit = rateLimit

	return h
}

func (h *harness) advance(d time.Duration) {
	h.t.Helper()

	h.now = h.now.Add(d)
	h.uc.clock = adapterclock.NewFixed(h.now, time.UTC)
}

func (h *harness) create(key string) CreateOutput {
	h.t.Helper()

	out, err := h.uc.Create(h.ctx, CreateInput{
		ExternalMerchantID: h.merchantID,
		OutletScope:        model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		ExternalOutletID:   h.outletID,
		ExternalPresenceID: h.presenceID,
		IdempotencyKey:     key,
	})
	require.NoError(h.t, err)

	return out
}

func requireCode(t *testing.T, err error, code cerr.Code) {
	t.Helper()

	require.Error(t, err)
	require.True(t, cerr.IsCode(err, code), "got %v", err)
}

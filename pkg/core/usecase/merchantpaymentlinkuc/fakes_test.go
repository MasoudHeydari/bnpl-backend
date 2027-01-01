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

func (q fakeProfileTx) LockByMerchantID(ctx context.Context, merchantID model.ExternalMerchantID) (model.MerchantProfile, error) {
	return q.GetByMerchantID(ctx, merchantID)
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

type fakeCommercialReference struct {
	extmerchant.ReferenceClient
	merchant extmerchant.MerchantRef
	outlet   extmerchant.OutletRef
	err      error
}

func (f *fakeCommercialReference) GetMerchant(
	_ context.Context,
	_ model.ExternalMerchantID,
) (extmerchant.MerchantRef, error) {
	return f.merchant, f.err
}

func (f *fakeCommercialReference) GetOutlet(
	_ context.Context,
	_ model.ExternalMerchantID,
	_ model.ExternalOutletID,
) (extmerchant.OutletRef, error) {
	return f.outlet, f.err
}

type fakeLinks struct {
	staleOutletProjection bool
	mu                    sync.Mutex
	links                 []model.MerchantPaymentLink
	pointLinks            []model.ManagedMerchantPaymentLink
	deliveries            []model.MerchantPaymentLinkIssuanceDelivery
}

func (f *fakeLinks) OutletProjectionCurrent(
	_ context.Context,
	_ model.MerchantProfile,
	_ model.MerchantOutlet,
) (bool, error) {
	return !f.staleOutletProjection, nil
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

func managedFromOutlet(link model.MerchantPaymentLink) model.ManagedMerchantPaymentLink {
	outletID := link.MerchantOutletID
	externalOutletID := link.ExternalOutletID
	return model.ManagedMerchantPaymentLink{
		ID: link.ID, RootLinkID: link.RootLinkID, PreviousLinkID: link.PreviousLinkID,
		MerchantProfileID: link.MerchantProfileID, MerchantOutletID: &outletID,
		ExternalMerchantID: link.ExternalMerchantID, ExternalOutletID: &externalOutletID,
		PurchaseChannel: link.PurchaseChannel, Version: link.Version, Status: link.Status,
		ValidFrom: link.ValidFrom, ValidUntil: link.ValidUntil, CreatedAt: link.CreatedAt, UpdatedAt: link.UpdatedAt,
	}
}

func (f *fakeLinks) GetManagedByID(ctx context.Context, id model.MerchantPaymentLinkID) (model.ManagedMerchantPaymentLink, error) {
	f.mu.Lock()
	for _, link := range f.pointLinks {
		if link.ID == id {
			f.mu.Unlock()
			return link, nil
		}
	}

	f.mu.Unlock()

	link, err := f.GetByID(ctx, id)
	if err != nil {
		return model.ManagedMerchantPaymentLink{}, err
	}

	return managedFromOutlet(link), nil
}

func (f *fakeLinks) LockManagedByID(ctx context.Context, id model.MerchantPaymentLinkID) (model.ManagedMerchantPaymentLink, error) {
	return f.GetManagedByID(ctx, id)
}

func (f *fakeLinks) ListManagedByMerchant(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
	pointID *model.MerchantAcceptancePointID,
) ([]model.ManagedMerchantPaymentLink, error) {
	out := make([]model.ManagedMerchantPaymentLink, 0)
	if pointID == nil {
		links, err := f.ListByMerchant(ctx, merchantID, scope)
		if err != nil {
			return nil, err
		}

		for _, link := range links {
			out = append(out, managedFromOutlet(link))
		}
	}

	if scope.IsAllOutlets() {
		f.mu.Lock()
		for _, link := range f.pointLinks {
			if link.ExternalMerchantID != merchantID {
				continue
			}

			if link.Status != model.ActiveMerchantPaymentLinkStatus && link.Status != model.RetiringMerchantPaymentLinkStatus {
				continue
			}

			if pointID != nil && (link.MerchantAcceptancePointID == nil || *link.MerchantAcceptancePointID != *pointID) {
				continue
			}

			out = append(out, link)
		}

		f.mu.Unlock()
	}

	return out, nil
}

func (f *fakeLinks) ListManagedHistoryByRoot(
	ctx context.Context,
	rootID model.MerchantPaymentLinkID,
) ([]model.ManagedMerchantPaymentLink, error) {
	f.mu.Lock()
	pointHistory := make([]model.ManagedMerchantPaymentLink, 0)
	for _, link := range f.pointLinks {
		if link.RootLinkID == rootID {
			pointHistory = append(pointHistory, link)
		}
	}

	f.mu.Unlock()

	if len(pointHistory) > 0 {
		return pointHistory, nil
	}

	links, err := f.ListHistoryByRoot(ctx, rootID)
	if err != nil {
		return nil, err
	}

	out := make([]model.ManagedMerchantPaymentLink, 0, len(links))
	for _, link := range links {
		out = append(out, managedFromOutlet(link))
	}

	return out, nil
}

func (f *fakeLinks) CreatePointRoot(
	context.Context,
	model.MerchantPointPaymentLinkScope,
	model.MerchantPaymentLinkID,
	string,
	time.Time,
) (model.MerchantPointPaymentLink, error) {
	return model.MerchantPointPaymentLink{}, notFound()
}

func (f *fakeLinks) InsertPointSuccessor(
	context.Context,
	model.MerchantPointPaymentLinkScope,
	model.MerchantPointPaymentLink,
	model.MerchantPaymentLinkID,
	string,
	time.Time,
) (model.MerchantPointPaymentLink, error) {
	return model.MerchantPointPaymentLink{}, notFound()
}

func (f *fakeLinks) pointVersion(scope model.MerchantPointPaymentLinkScope, id model.MerchantPaymentLinkID) (int, model.ManagedMerchantPaymentLink, error) {
	for i, link := range f.pointLinks {
		if link.ID != id && link.RootLinkID != id {
			continue
		}

		if link.MerchantProfileID != scope.MerchantProfileID || link.ExternalMerchantID != scope.ExternalMerchantID ||
			link.MerchantAcceptancePointID == nil || *link.MerchantAcceptancePointID != scope.AcceptancePointID {
			return 0, model.ManagedMerchantPaymentLink{}, notFound()
		}

		return i, link, nil
	}

	return 0, model.ManagedMerchantPaymentLink{}, notFound()
}

func (f *fakeLinks) LockPointVersion(
	_ context.Context,
	scope model.MerchantPointPaymentLinkScope,
	id model.MerchantPaymentLinkID,
) (model.MerchantPointPaymentLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	_, link, err := f.pointVersion(scope, id)
	if err != nil {
		return model.MerchantPointPaymentLink{}, err
	}

	return model.MerchantPointPaymentLink{
		ID: link.ID, RootLinkID: link.RootLinkID, Version: link.Version, Status: link.Status, ValidUntil: link.ValidUntil,
	}, nil
}

func (f *fakeLinks) LockPointLiveVersions(
	_ context.Context,
	scope model.MerchantPointPaymentLinkScope,
	rootID model.MerchantPaymentLinkID,
) ([]model.MerchantPointPaymentLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	out := make([]model.MerchantPointPaymentLink, 0)
	for _, link := range f.pointLinks {
		if link.RootLinkID != rootID {
			continue
		}

		if link.MerchantProfileID != scope.MerchantProfileID || link.MerchantAcceptancePointID == nil ||
			*link.MerchantAcceptancePointID != scope.AcceptancePointID {
			continue
		}

		if link.Status != model.ActiveMerchantPaymentLinkStatus && link.Status != model.RetiringMerchantPaymentLinkStatus {
			continue
		}

		out = append(out, model.MerchantPointPaymentLink{
			ID: link.ID, RootLinkID: link.RootLinkID, Version: link.Version, Status: link.Status, ValidUntil: link.ValidUntil,
		})
	}

	return out, nil
}

func (f *fakeLinks) TransitionPointVersion(
	_ context.Context,
	scope model.MerchantPointPaymentLinkScope,
	id model.MerchantPaymentLinkID,
	from model.MerchantPaymentLinkStatus,
	to model.MerchantPaymentLinkStatus,
	validUntil *time.Time,
	now time.Time,
) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	i, link, err := f.pointVersion(scope, id)
	if err != nil {
		return err
	}

	if link.Status != from {
		return notFound()
	}

	link.Status = to
	link.ValidUntil = validUntil
	link.UpdatedAt = now
	f.pointLinks[i] = link
	return nil
}

func (f *fakeLinks) RevokePointRoot(
	_ context.Context,
	scope model.MerchantPointPaymentLinkScope,
	rootID model.MerchantPaymentLinkID,
	now time.Time,
) ([]model.MerchantPaymentLinkID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	revoked := make([]model.MerchantPaymentLinkID, 0)
	found := false
	for i, link := range f.pointLinks {
		if link.RootLinkID != rootID {
			continue
		}

		if link.MerchantProfileID != scope.MerchantProfileID || link.ExternalMerchantID != scope.ExternalMerchantID ||
			link.MerchantAcceptancePointID == nil || *link.MerchantAcceptancePointID != scope.AcceptancePointID {
			return nil, notFound()
		}

		found = true
		switch link.Status {
		case model.ActiveMerchantPaymentLinkStatus, model.RetiringMerchantPaymentLinkStatus:
			link.Status = model.RevokedMerchantPaymentLinkStatus
			link.UpdatedAt = now
			f.pointLinks[i] = link
			revoked = append(revoked, link.ID)

		case model.RevokedMerchantPaymentLinkStatus:
			revoked = append(revoked, link.ID)
		}
	}

	if !found {
		return nil, notFound()
	}

	return revoked, nil
}

func (f *fakeLinks) ClaimDuePointRetiring(
	context.Context,
	time.Time,
	int,
) ([]model.ManagedMerchantPaymentLink, error) {
	return []model.ManagedMerchantPaymentLink{}, nil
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
	links      *fakeLinks
	reference  *fakeCommercialReference
	merchantID model.ExternalMerchantID
	outletID   model.ExternalOutletID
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
	profileID := model.MerchantProfileID(uuid.New())
	outletInternal := model.MerchantOutletID(uuid.New())

	h := &harness{
		t:          t,
		ctx:        context.Background(),
		now:        now,
		pool:       mock.NewPool(t),
		merchantID: merchantID,
		outletID:   outletID,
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
		links: &fakeLinks{},
	}

	h.reference = &fakeCommercialReference{
		merchant: extmerchant.MerchantRef{
			MerchantID:       merchantID,
			CommercialStatus: extmerchant.OperationalStatusActive,
			AggregateVersion: 1,
		},
		outlet: extmerchant.OutletRef{
			MerchantID:       merchantID,
			OutletID:         outletID,
			Status:           extmerchant.OperationalStatusActive,
			DisplayName:      "Storefront",
			Presences:        []model.OutletPresence{model.OutletPresenceVirtual},
			AggregateVersion: 1,
			Versions:         extmerchant.ReferenceVersions{MerchantAggregateVersion: 1, OutletAggregateVersion: 1},
		},
	}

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

	versionsRepo := mock.NewMerchantReferenceVersions(t)
	versionQ := mock.NewMerchantReferenceVersionTxQueryer(t)
	versionsRepo.EXPECT().Tx(testifymock.Anything).Return(versionQ).Maybe()
	versionQ.EXPECT().Observe(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(_ context.Context, obs repo.MerchantReferenceVersion) (int64, error) {
			return obs.Version, nil
		}).Maybe()

	linksRepo := mock.NewMerchantPaymentLink(t)
	linksRepo.EXPECT().Tx(testifymock.Anything).Return(h.links).Maybe()
	linksRepo.EXPECT().Conn(testifymock.Anything).Return(h.links).Maybe()

	uc, err := New(
		h.pool,
		profilesRepo,
		outletsRepo,
		versionsRepo,
		linksRepo,
		h.reference,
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

		IdempotencyKey: key,
	})
	require.NoError(h.t, err)

	return out
}

func requireCode(t *testing.T, err error, code cerr.Code) {
	t.Helper()

	require.Error(t, err)
	require.True(t, cerr.IsCode(err, code), "got %v", err)
}

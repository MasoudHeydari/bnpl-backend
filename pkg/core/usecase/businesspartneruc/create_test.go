package businesspartneruc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartneruc/guaranteefixture"
)

var _ GuaranteeValidator = guaranteefixture.AlwaysValidGuarantee{}

// txState records whether a transaction is open so tests can prove Identity
// calls happen outside it.
type txState struct {
	inTx bool
}

type fakePool struct {
	repo.Pool
	state *txState
}

func (p fakePool) Conn(ctx context.Context, handler repo.ConnHandler) error {
	return handler(ctx, fakeConn{state: p.state})
}

type fakeConn struct {
	repo.Conn
	state *txState
}

func (c fakeConn) Tx(ctx context.Context, handler repo.TxHandler) error {
	c.state.inTx = true
	defer func() { c.state.inTx = false }()

	return handler(ctx, fakeTx{})
}

type fakeTx struct {
	repo.Tx
}

// fakePartners is an in-memory business partner repository.
type fakePartners struct {
	byExternal map[model.ExternalOrganizationID]model.BusinessPartner
	creates    int
}

func newFakePartners() *fakePartners {
	return &fakePartners{byExternal: map[model.ExternalOrganizationID]model.BusinessPartner{}}
}

func (f *fakePartners) Conn(repo.Conn) repo.BusinessPartnerConnQueryer {
	return fakePartnerQueryer{store: f}
}

func (f *fakePartners) Tx(repo.Tx) repo.BusinessPartnerTxQueryer { return fakePartnerQueryer{store: f} }

type fakePartnerQueryer struct {
	repo.BusinessPartnerTxQueryer
	store *fakePartners
}

func (q fakePartnerQueryer) GetByExternalOrganizationID(
	_ context.Context,
	id model.ExternalOrganizationID,
) (model.BusinessPartner, error) {
	partner, ok := q.store.byExternal[id]
	if !ok {
		return model.BusinessPartner{}, cerr.ResourceNotFound(errors.New("business partner not found"))
	}

	return partner, nil
}

func (q fakePartnerQueryer) LockByExternalOrganizationID(
	ctx context.Context,
	id model.ExternalOrganizationID,
) (model.BusinessPartner, error) {
	return q.GetByExternalOrganizationID(ctx, id)
}

func (q fakePartnerQueryer) Create(
	_ context.Context,
	id model.ExternalOrganizationID,
	displayName string,
	status model.BusinessPartnerStatus,
	createdAt time.Time,
	updatedAt time.Time,
) (model.BusinessPartner, error) {
	q.store.creates++

	partner := model.BusinessPartner{
		ID:                     model.BusinessPartnerID(uuid.New()),
		ExternalOrganizationID: id,
		DisplayName:            displayName,
		Status:                 status,
		CreatedAt:              createdAt,
		UpdatedAt:              updatedAt,
	}
	q.store.byExternal[id] = partner

	return partner, nil
}

// fakeIdentity returns a fixed reference or error and records tx state.
type fakeIdentity struct {
	ref        identityorg.OrganizationRef
	err        error
	state      *txState
	calls      int
	calledInTx bool
}

func (f *fakeIdentity) GetOrganization(
	_ context.Context,
	_ model.ExternalOrganizationID,
) (identityorg.OrganizationRef, error) {
	f.calls++
	f.calledInTx = f.calledInTx || f.state.inTx

	return f.ref, f.err
}

type harness struct {
	uc       *UseCase
	partners *fakePartners
	identity *fakeIdentity
	orgID    model.ExternalOrganizationID
	now      time.Time
}

func newHarness(t *testing.T, ref func(model.ExternalOrganizationID) identityorg.OrganizationRef, err error) *harness {
	t.Helper()

	state := &txState{}
	orgID := model.ExternalOrganizationID(uuid.New())
	now := time.Date(2026, time.December, 5, 12, 0, 0, 0, time.UTC)

	identity := &fakeIdentity{state: state, err: err}
	if ref != nil {
		identity.ref = ref(orgID)
	}

	partners := newFakePartners()

	uc, newErr := New(
		fakePool{state: state},
		partners,
		identity,
		guaranteefixture.AlwaysValidGuarantee{},
		adapterclock.NewFixed(now, time.UTC),
	)
	require.NoError(t, newErr)

	return &harness{uc: uc, partners: partners, identity: identity, orgID: orgID, now: now}
}

func activeOrg(status identityorg.Status) func(model.ExternalOrganizationID) identityorg.OrganizationRef {
	return func(id model.ExternalOrganizationID) identityorg.OrganizationRef {
		return identityorg.OrganizationRef{
			ExternalID:       id,
			DisplayName:      "Acme Holding",
			Status:           status,
			AggregateVersion: 3,
		}
	}
}

func TestCreate_Success(t *testing.T) {
	t.Parallel()

	h := newHarness(t, activeOrg(identityorg.StatusActive), nil)

	out, err := h.uc.Create(context.Background(), CreateInput{ExternalOrganizationID: h.orgID})
	require.NoError(t, err)
	require.True(t, out.Created)
	require.Equal(t, h.orgID, out.BusinessPartner.ExternalOrganizationID)
	require.Equal(t, "Acme Holding", out.BusinessPartner.DisplayName)
	require.Equal(t, model.ActiveBusinessPartnerStatus, out.BusinessPartner.Status)
	require.Equal(t, h.now, out.BusinessPartner.CreatedAt)
	require.Equal(t, 1, h.partners.creates)
	require.Equal(t, 1, h.identity.calls)
	require.False(t, h.identity.calledInTx, "identity must be validated outside the transaction")
}

func TestCreate_IsIdempotent(t *testing.T) {
	t.Parallel()

	h := newHarness(t, activeOrg(identityorg.StatusActive), nil)

	first, err := h.uc.Create(context.Background(), CreateInput{ExternalOrganizationID: h.orgID})
	require.NoError(t, err)

	second, err := h.uc.Create(context.Background(), CreateInput{ExternalOrganizationID: h.orgID})
	require.NoError(t, err)
	require.False(t, second.Created)
	require.Equal(t, first.BusinessPartner.ID, second.BusinessPartner.ID)
	require.Equal(t, 1, h.partners.creates)
}

func TestCreate_IdentityFailsClosed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		ref      func(model.ExternalOrganizationID) identityorg.OrganizationRef
		err      error
		wantCode cerr.Code
	}{
		{
			name:     "not found",
			err:      identityorg.ErrNotFound,
			wantCode: cerr.CodeResourceNotFound,
		},
		{
			name:     "blocked",
			err:      identityorg.ErrBlocked,
			wantCode: cerr.CodeInternalError,
		},
		{
			name:     "transport error",
			err:      errors.New("connection reset"),
			wantCode: cerr.CodeExternalServiceUnavailable,
		},
		{
			name:     "inactive organization",
			ref:      activeOrg(identityorg.StatusInactive),
			wantCode: cerr.CodeConflict,
		},
		{
			name:     "suspended organization",
			ref:      activeOrg(identityorg.StatusSuspended),
			wantCode: cerr.CodeConflict,
		},
		{
			name:     "closed organization",
			ref:      activeOrg(identityorg.StatusClosed),
			wantCode: cerr.CodeConflict,
		},
		{
			name: "unknown status",
			ref: func(id model.ExternalOrganizationID) identityorg.OrganizationRef {
				return identityorg.OrganizationRef{ExternalID: id, DisplayName: "Acme", Status: "WEIRD"}
			},
			wantCode: cerr.CodeConflict,
		},
		{
			name: "identity mismatch",
			ref: func(model.ExternalOrganizationID) identityorg.OrganizationRef {
				return identityorg.OrganizationRef{
					ExternalID:  model.ExternalOrganizationID(uuid.New()),
					DisplayName: "Other",
					Status:      identityorg.StatusActive,
				}
			},
			wantCode: cerr.CodeInternalError,
		},
		{
			name: "empty display name",
			ref: func(id model.ExternalOrganizationID) identityorg.OrganizationRef {
				return identityorg.OrganizationRef{ExternalID: id, DisplayName: "  ", Status: identityorg.StatusActive}
			},
			wantCode: cerr.CodeInternalError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t, tt.ref, tt.err)

			_, err := h.uc.Create(context.Background(), CreateInput{ExternalOrganizationID: h.orgID})
			require.Error(t, err)
			require.True(t, cerr.IsCode(err, tt.wantCode), "got %v", err)
			require.Zero(t, h.partners.creates, "nothing may be persisted when Identity fails closed")
			require.Empty(t, h.partners.byExternal)
		})
	}
}

func TestCreate_RejectsZeroOrganizationID(t *testing.T) {
	t.Parallel()

	h := newHarness(t, activeOrg(identityorg.StatusActive), nil)

	_, err := h.uc.Create(context.Background(), CreateInput{})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))
	require.Zero(t, h.identity.calls)
}

func TestGetByExternalOrganizationID(t *testing.T) {
	t.Parallel()

	h := newHarness(t, activeOrg(identityorg.StatusActive), nil)

	_, err := h.uc.GetByExternalOrganizationID(context.Background(), h.orgID)
	require.True(t, cerr.IsCode(err, cerr.CodeResourceNotFound))

	created, err := h.uc.Create(context.Background(), CreateInput{ExternalOrganizationID: h.orgID})
	require.NoError(t, err)

	got, err := h.uc.GetByExternalOrganizationID(context.Background(), h.orgID)
	require.NoError(t, err)
	require.Equal(t, created.BusinessPartner, got)
	require.Equal(t, 1, h.identity.calls, "reads must not call Identity")
}

func TestNew_RequiresDependencies(t *testing.T) {
	t.Parallel()

	state := &txState{}
	clk := adapterclock.NewFixed(time.Now(), time.UTC)
	pool := fakePool{state: state}
	identity := &fakeIdentity{state: state}

	_, err := New(nil, newFakePartners(), identity, RequireGuarantee{}, clk)
	require.Error(t, err)

	_, err = New(pool, nil, identity, RequireGuarantee{}, clk)
	require.Error(t, err)

	_, err = New(pool, newFakePartners(), nil, RequireGuarantee{}, clk)
	require.Error(t, err)

	_, err = New(pool, newFakePartners(), identity, nil, clk)
	require.Error(t, err)

	_, err = New(pool, newFakePartners(), identity, RequireGuarantee{}, nil)
	require.Error(t, err)
}

func TestEnsureActiveGuarantee(t *testing.T) {
	t.Parallel()

	state := &txState{}
	clk := adapterclock.NewFixed(time.Now(), time.UTC)
	partnerID := model.BusinessPartnerID(uuid.New())

	failClosed, err := New(fakePool{state: state}, newFakePartners(), &fakeIdentity{state: state}, RequireGuarantee{}, clk)
	require.NoError(t, err)
	require.ErrorIs(t, failClosed.EnsureActiveGuarantee(context.Background(), partnerID), ErrGuaranteeRequired)

	fixture, err := New(
		fakePool{state: state},
		newFakePartners(),
		&fakeIdentity{state: state},
		guaranteefixture.AlwaysValidGuarantee{},
		clk,
	)
	require.NoError(t, err)
	require.NoError(t, fixture.EnsureActiveGuarantee(context.Background(), partnerID))
	require.Error(t, fixture.EnsureActiveGuarantee(context.Background(), model.BusinessPartnerID{}))
}

func TestAssertCapacity(t *testing.T) {
	t.Parallel()

	state := &txState{}
	clk := adapterclock.NewFixed(time.Now(), time.UTC)
	partnerID := model.BusinessPartnerID(uuid.New())

	failClosed, err := New(fakePool{state: state}, newFakePartners(), &fakeIdentity{state: state}, RequireGuarantee{}, clk)
	require.NoError(t, err)

	_, err = failClosed.AssertCapacity(context.Background(), partnerID, 1)
	require.ErrorIs(t, err, ErrGuaranteeRequired)

	fixture, err := New(
		fakePool{state: state},
		newFakePartners(),
		&fakeIdentity{state: state},
		guaranteefixture.AlwaysValidGuarantee{},
		clk,
	)
	require.NoError(t, err)

	capacity, err := fixture.AssertCapacity(context.Background(), partnerID, 100)
	require.NoError(t, err)
	require.Equal(t, model.GuaranteeCapacity{}, capacity)

	_, err = fixture.AssertCapacity(context.Background(), model.BusinessPartnerID{}, 1)
	require.Error(t, err)
}

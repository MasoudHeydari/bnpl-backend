package merchantreferenceuc

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	adapterclock "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/clock"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/test/support/merchantversions"
)

// fakeProfileTx is an in-memory profile queryer that mirrors the contract of
// ApplyReferenceProjection: only display_name, commercial_status,
// aggregate_version, and updated_at change, and only for newer versions.
type fakeProfileTx struct {
	repo.MerchantProfileTxQueryer
	profile model.MerchantProfile
	applied int
}

func (f *fakeProfileTx) ApplyReferenceProjection(
	_ context.Context,
	merchantID model.ExternalMerchantID,
	contractingSubjectID *model.ExternalSubjectID,
	displayName string,
	commercialStatus model.MerchantCommercialStatus,
	aggregateVersion int64,
	updatedAt time.Time,
) (bool, error) {
	if f.profile.ExternalMerchantID != merchantID || f.profile.AggregateVersion > aggregateVersion ||
		(f.profile.AggregateVersion == aggregateVersion && (f.profile.ExternalSubjectID != nil || contractingSubjectID == nil ||
			f.profile.DisplayName != displayName || f.profile.CommercialStatus != commercialStatus)) {
		return false, nil
	}

	f.applied++
	if contractingSubjectID != nil {
		f.profile.ExternalSubjectID = contractingSubjectID
	}

	f.profile.DisplayName = displayName
	f.profile.CommercialStatus = commercialStatus
	f.profile.AggregateVersion = aggregateVersion
	f.profile.UpdatedAt = updatedAt

	return true, nil
}

func (f *fakeProfileTx) GetByMerchantID(
	_ context.Context,
	merchantID model.ExternalMerchantID,
) (model.MerchantProfile, error) {
	if f.profile.ExternalMerchantID != merchantID {
		return model.MerchantProfile{}, cerr.ResourceNotFound(fmt.Errorf("merchant profile not found"))
	}

	return f.profile, nil
}

type fakeInboxConn struct {
	repo.InboxConnQueryer
}

func (fakeInboxConn) GetBySourceAndEventID(context.Context, string, string) (model.Inbox, error) {
	return model.Inbox{}, cerr.ResourceNotFound(fmt.Errorf("inbox row not found"))
}

type fakeInboxTx struct {
	repo.InboxTxQueryer
	id model.InboxID
}

func (f fakeInboxTx) AcquireForProcessing(
	context.Context,
	model.InboxEvent,
	time.Time,
) (model.Inbox, model.InboxAcquireResult, error) {
	return model.Inbox{ID: f.id}, model.InboxAcquireNew, nil
}

func (f fakeInboxTx) MarkProcessed(
	_ context.Context,
	id model.InboxID,
	_ time.Time,
	_ time.Time,
) (model.Inbox, error) {
	return model.Inbox{ID: id, Status: model.ProcessedInboxStatus}, nil
}

type projectionHarness struct {
	uc         *UseCase
	profile    *fakeProfileTx
	reference  *mock.MerchantReferenceClient
	merchantID model.ExternalMerchantID
	before     model.MerchantProfile
	now        time.Time
}

func newProjectionHarness(t *testing.T, status model.MerchantStatus) *projectionHarness {
	t.Helper()

	now := time.Date(2026, time.August, 9, 12, 0, 0, 0, time.UTC)
	merchantID := model.ExternalMerchantID(uuid.New())

	profile := &fakeProfileTx{
		profile: model.MerchantProfile{
			ID:                 model.MerchantProfileID(uuid.New()),
			ExternalMerchantID: merchantID,
			DisplayName:        "Old Name",
			Status:             status,
			CommercialStatus:   model.UnspecifiedMerchantCommercialStatus,
			FundingModels:      []model.FundingModel{model.BankDirectFundingModel},
			SettlementModels:   []model.SettlementModel{model.BankSettlementModel},
			Currencies:         []model.Currency{model.IRRCurrency},
			RiskTier:           model.MediumRiskTier,
			MaxAmountMinor:     5_000_000,
			Currency:           model.IRRCurrency,
			MaxTenureMonths:    6,
			Jurisdiction:       model.IRJurisdiction,
			AggregateVersion:   1,
			CreatedAt:          now.Add(-time.Hour),
			UpdatedAt:          now.Add(-time.Hour),
		},
	}

	pool := mock.NewPool(t)
	conn := mock.NewConn(t)
	tx := mock.NewTx(t)
	pool.EXPECT().Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, handler repo.ConnHandler) error {
			return handler(ctx, conn)
		}).Maybe()
	conn.EXPECT().Tx(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, handler repo.TxHandler) error {
			return handler(ctx, tx)
		}).Maybe()

	inbox := mock.NewInbox(t)
	inbox.EXPECT().Conn(testifymock.Anything).Return(fakeInboxConn{}).Maybe()
	inbox.EXPECT().Tx(testifymock.Anything).Return(fakeInboxTx{id: model.InboxID(uuid.New())}).Maybe()

	profiles := mock.NewMerchantProfile(t)
	profiles.EXPECT().Tx(testifymock.Anything).Return(profile).Maybe()

	outlets := mock.NewMerchantOutlet(t)
	outlets.EXPECT().Tx(testifymock.Anything).Return(mock.NewMerchantOutletTxQueryer(t)).Maybe()

	reference := mock.NewMerchantReferenceClient(t)
	reference.EXPECT().ListMerchantOutlets(
		testifymock.Anything,
		merchantID,
		testifymock.Anything,
		testifymock.Anything,
	).Return(merchant.ListOutletsResult{}, nil).Maybe()

	uc, err := New(
		pool,
		inbox,
		profiles,
		outlets,
		reference,
		merchantversions.New(),
		adapterclock.NewFixed(now, time.UTC),
	)
	require.NoError(t, err)

	return &projectionHarness{
		uc:         uc,
		profile:    profile,
		reference:  reference,
		merchantID: merchantID,
		before:     profile.profile,
		now:        now,
	}
}

func (h *projectionHarness) process(t *testing.T, commercial merchant.OperationalStatus, version int64) {
	t.Helper()

	h.reference.EXPECT().GetMerchant(testifymock.Anything, h.merchantID).Return(
		merchant.MerchantRef{
			MerchantID:       h.merchantID,
			TradeName:        "New Trade Name",
			CommercialStatus: commercial,
			AggregateVersion: version,
		},
		nil,
	).Once()

	err := h.uc.ProcessMerchantLifecycle(context.Background(), LifecycleInput{
		Event: model.InboxEvent{
			EventID:            uuid.NewString(),
			SourceService:      "merchant",
			PayloadFingerprint: "fp-" + uuid.NewString(),
		},
		MerchantID:       h.merchantID,
		AggregateVersion: version,
	})
	require.NoError(t, err)
}

// requireBNPLOwnedFieldsUnchanged proves every BNPL-owned field, including
// status, funding, settlement, risk, and limits, is untouched.
func (h *projectionHarness) requireBNPLOwnedFieldsUnchanged(t *testing.T) {
	t.Helper()

	got := h.profile.profile
	want := h.before

	require.Equal(t, want.ID, got.ID)
	require.Equal(t, want.ExternalMerchantID, got.ExternalMerchantID)
	require.Equal(t, want.Status, got.Status)
	require.Equal(t, want.FundingModels, got.FundingModels)
	require.Equal(t, want.SettlementModels, got.SettlementModels)
	require.Equal(t, want.Currencies, got.Currencies)
	require.Equal(t, want.RiskTier, got.RiskTier)
	require.Equal(t, want.MaxAmountMinor, got.MaxAmountMinor)
	require.Equal(t, want.Currency, got.Currency)
	require.Equal(t, want.MaxTenureMonths, got.MaxTenureMonths)
	require.Equal(t, want.Jurisdiction, got.Jurisdiction)
	require.Equal(t, want.CreatedAt, got.CreatedAt)
}

func TestProcessMerchantLifecycleActiveCommercialDoesNotReactivateSuspendedBNPLStatus(t *testing.T) {
	h := newProjectionHarness(t, model.SuspendedMerchantStatus)

	h.process(t, merchant.OperationalStatusActive, 2)

	require.Equal(t, 1, h.profile.applied)
	require.Equal(t, model.SuspendedMerchantStatus, h.profile.profile.Status)
	require.Equal(t, model.ActiveMerchantCommercialStatus, h.profile.profile.CommercialStatus)
	require.Equal(t, "New Trade Name", h.profile.profile.DisplayName)
	require.Equal(t, int64(2), h.profile.profile.AggregateVersion)
	require.Equal(t, h.now, h.profile.profile.UpdatedAt)
	h.requireBNPLOwnedFieldsUnchanged(t)
}

func TestProcessMerchantLifecycleSuspendedCommercialDoesNotOverwriteBNPLStatus(t *testing.T) {
	for _, status := range []model.MerchantStatus{
		model.ActiveMerchantStatus,
		model.PendingReviewMerchantStatus,
		model.DeactivatedMerchantStatus,
	} {
		t.Run(string(status), func(t *testing.T) {
			h := newProjectionHarness(t, status)

			h.process(t, merchant.OperationalStatusSuspended, 2)

			require.Equal(t, status, h.profile.profile.Status)
			require.Equal(t, model.SuspendedMerchantCommercialStatus, h.profile.profile.CommercialStatus)
			h.requireBNPLOwnedFieldsUnchanged(t)
		})
	}
}

func TestProcessMerchantLifecycleClosedAndInactiveCommercialKeepBNPLStatus(t *testing.T) {
	cases := map[merchant.OperationalStatus]model.MerchantCommercialStatus{
		merchant.OperationalStatusClosed:   model.ClosedMerchantCommercialStatus,
		merchant.OperationalStatusInactive: model.InactiveMerchantCommercialStatus,
	}

	for commercial, want := range cases {
		t.Run(string(commercial), func(t *testing.T) {
			h := newProjectionHarness(t, model.ActiveMerchantStatus)

			h.process(t, commercial, 2)

			require.Equal(t, want, h.profile.profile.CommercialStatus)
			require.Equal(t, model.ActiveMerchantStatus, h.profile.profile.Status)
			h.requireBNPLOwnedFieldsUnchanged(t)
		})
	}
}

func TestProcessMerchantLifecycleStaleVersionLeavesProfileUntouched(t *testing.T) {
	h := newProjectionHarness(t, model.SuspendedMerchantStatus)

	h.profile.profile.AggregateVersion = 2
	h.before = h.profile.profile
	h.process(t, merchant.OperationalStatusActive, 1)

	require.Equal(t, 0, h.profile.applied)
	require.Equal(t, h.before, h.profile.profile)
}

func TestMapMerchantCommercialStatusRejectsUnknown(t *testing.T) {
	_, err := mapMerchantCommercialStatus(merchant.OperationalStatusUnspecified)
	require.ErrorIs(t, err, merchant.ErrProtocolFailure)
}

func TestMerchantLifecycleDoesNotUseLegacyEventAsOfficialVersion(t *testing.T) {
	t.Parallel()
	h := newProjectionHarness(t, model.ActiveMerchantStatus)
	h.reference.EXPECT().GetMerchant(testifymock.Anything, h.merchantID).Return(merchant.MerchantRef{
		MerchantID: h.merchantID, TradeName: "Old snapshot", CommercialStatus: merchant.OperationalStatusActive, AggregateVersion: 11,
	}, nil).Once()
	err := h.uc.ProcessMerchantLifecycle(context.Background(), LifecycleInput{
		MerchantID: h.merchantID, AggregateVersion: 12,
		Event: model.InboxEvent{EventID: uuid.NewString(), SourceService: "merchant", PayloadFingerprint: "event-12"},
	})
	require.NoError(t, err)
	require.Equal(t, 1, h.profile.applied)
	floor, err := h.uc.versions.Tx(nil).Observe(context.Background(), repo.MerchantReferenceVersion{MerchantID: h.merchantID, Version: 11})
	require.NoError(t, err)
	require.EqualValues(t, 11, floor)
}

func TestListAllOutletsRestartsExpiredCursorWithoutMixingPages(t *testing.T) {
	ctx := context.Background()
	merchantID := model.ExternalMerchantID(uuid.New())
	first := merchant.OutletRef{
		MerchantID: merchantID, OutletID: model.ExternalOutletID(uuid.MustParse("10000000-0000-4000-8000-000000000001")),
		AggregateVersion: 1, Versions: merchant.ReferenceVersions{OutletAggregateVersion: 1},
	}
	second := first
	second.OutletID = model.ExternalOutletID(uuid.MustParse("20000000-0000-4000-8000-000000000002"))

	t.Run("discard interrupted traversal", func(t *testing.T) {
		ref := mock.NewMerchantReferenceClient(t)
		ref.EXPECT().ListMerchantOutlets(ctx, merchantID, uint32(100), "").Return(merchant.ListOutletsResult{
			Outlets: []merchant.OutletRef{first}, NextPageToken: "expired",
		}, nil).Once()
		ref.EXPECT().ListMerchantOutlets(ctx, merchantID, uint32(100), "expired").Return(merchant.ListOutletsResult{}, merchant.ErrInvalidPageToken).Once()
		ref.EXPECT().ListMerchantOutlets(ctx, merchantID, uint32(100), "").Return(merchant.ListOutletsResult{
			Outlets: []merchant.OutletRef{second},
		}, nil).Once()
		uc := &UseCase{reference: ref}
		outlets, err := uc.listAllOutlets(ctx, merchantID)
		require.NoError(t, err)
		require.Equal(t, []merchant.OutletRef{second}, outlets)
	})

	t.Run("reject out of order across pages", func(t *testing.T) {
		ref := mock.NewMerchantReferenceClient(t)
		ref.EXPECT().ListMerchantOutlets(ctx, merchantID, uint32(100), "").Return(merchant.ListOutletsResult{
			Outlets: []merchant.OutletRef{second}, NextPageToken: "next",
		}, nil).Once()
		ref.EXPECT().ListMerchantOutlets(ctx, merchantID, uint32(100), "next").Return(merchant.ListOutletsResult{
			Outlets: []merchant.OutletRef{first},
		}, nil).Once()
		uc := &UseCase{reference: ref}
		outlets, err := uc.listAllOutlets(ctx, merchantID)
		require.ErrorIs(t, err, merchant.ErrProtocolFailure)
		require.Nil(t, outlets)
	})

	t.Run("restart only once", func(t *testing.T) {
		ref := mock.NewMerchantReferenceClient(t)
		ref.EXPECT().ListMerchantOutlets(ctx, merchantID, uint32(100), "").Return(merchant.ListOutletsResult{
			Outlets: []merchant.OutletRef{first}, NextPageToken: "expired",
		}, nil).Twice()
		ref.EXPECT().ListMerchantOutlets(ctx, merchantID, uint32(100), "expired").Return(merchant.ListOutletsResult{}, merchant.ErrInvalidPageToken).Twice()
		uc := &UseCase{reference: ref}
		outlets, err := uc.listAllOutlets(ctx, merchantID)
		require.ErrorIs(t, err, merchant.ErrInvalidPageToken)
		require.Nil(t, outlets)
	})
}

package merchantuc_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantuc"
)

func TestListOutlets_MissingMerchantID(t *testing.T) {
	t.Parallel()

	uc := merchantuc.New(nil, nil, nil, nil)
	_, err := uc.ListOutlets(context.Background(), merchantuc.ListOutletsInput{
		OutletScope: model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		Mode:        merchantuc.PaginationModeKeyset,
	})
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))
}

func TestListOutlets_Keyset_EmptyWhenMerchantMissing(t *testing.T) {
	t.Parallel()

	pool := mock.NewPool(t)
	merchantProfile := mock.NewMerchantProfile(t)
	merchantProfileQ := mock.NewMerchantProfileConnQueryer(t)
	branchProfile := mock.NewMerchantOutlet(t)

	merchantID := model.ExternalMerchantID(uuid.New())

	pool.EXPECT().
		Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, fn repo.ConnHandler) error {
			return fn(ctx, nil)
		})
	merchantProfile.EXPECT().Conn(testifymock.Anything).Return(merchantProfileQ)
	merchantProfileQ.EXPECT().
		GetByMerchantID(testifymock.Anything, merchantID).
		Return(model.MerchantProfile{}, cerr.ResourceNotFound(errors.New("missing")))

	uc := merchantuc.New(pool, merchantProfile, branchProfile, nil)

	out, err := uc.ListOutlets(context.Background(), merchantuc.ListOutletsInput{
		OutletScope:        model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		ExternalMerchantID: merchantID,
		Mode:               merchantuc.PaginationModeKeyset,
		Keyset:             pagination.KeysetRequest{Limit: 20},
	})
	require.NoError(t, err)
	require.Empty(t, out.Outlets)
	require.NotNil(t, out.Keyset)
	require.False(t, out.Keyset.HasNext)
}

func TestListOutlets_Keyset_ReturnsBranches(t *testing.T) {
	t.Parallel()

	pool := mock.NewPool(t)
	merchantProfile := mock.NewMerchantProfile(t)
	merchantProfileQ := mock.NewMerchantProfileConnQueryer(t)
	branchProfile := mock.NewMerchantOutlet(t)
	branchQ := mock.NewMerchantOutletConnQueryer(t)

	merchantID := model.ExternalMerchantID(uuid.New())
	branchProfileID := model.MerchantOutletID(uuid.New())
	createdAt := time.Date(
		2026,
		8,
		11,
		12,
		0,
		0,
		0,
		time.UTC,
	)

	pool.EXPECT().
		Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, fn repo.ConnHandler) error {
			return fn(ctx, nil)
		})
	merchantProfile.EXPECT().Conn(testifymock.Anything).Return(merchantProfileQ)
	merchantProfileQ.EXPECT().
		GetByMerchantID(testifymock.Anything, merchantID).
		Return(model.MerchantProfile{ID: model.MerchantProfileID(uuid.New()), ExternalMerchantID: merchantID}, nil)
	branchProfile.EXPECT().Conn(testifymock.Anything).Return(branchQ)
	branchQ.EXPECT().
		ListByMerchantIDKeyset(
			testifymock.Anything,
			merchantID,
			model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
			testifymock.MatchedBy(func(page pagination.KeysetRequest) bool {
				return page.Limit == 21 && page.Order == pagination.OrderDesc
			}),
		).
		Return([]model.MerchantOutlet{{
			ID:                 branchProfileID,
			ExternalMerchantID: merchantID,
			ExternalOutletID:   model.ExternalOutletID(uuid.New()),
			Presences:          []model.OutletPresence{model.OutletPresencePhysical},
			Status:             model.ActiveOutletStatus,
			CreatedAt:          createdAt,
			UpdatedAt:          createdAt,
		}}, nil)

	uc := merchantuc.New(pool, merchantProfile, branchProfile, nil)

	out, err := uc.ListOutlets(context.Background(), merchantuc.ListOutletsInput{
		OutletScope:        model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		ExternalMerchantID: merchantID,
		Mode:               merchantuc.PaginationModeKeyset,
		Keyset:             pagination.KeysetRequest{Limit: 20},
	})
	require.NoError(t, err)
	require.Len(t, out.Outlets, 1)
	require.Equal(t, branchProfileID, out.Outlets[0].ID)
	require.Equal(t, model.ActiveOutletStatus, out.Outlets[0].Status)
	require.NotNil(t, out.Keyset)
	require.False(t, out.Keyset.HasNext)
}

func TestListOutlets_Page_ReturnsTotals(t *testing.T) {
	t.Parallel()

	pool := mock.NewPool(t)
	merchantProfile := mock.NewMerchantProfile(t)
	merchantProfileQ := mock.NewMerchantProfileConnQueryer(t)
	branchProfile := mock.NewMerchantOutlet(t)
	branchQ := mock.NewMerchantOutletConnQueryer(t)

	merchantID := model.ExternalMerchantID(uuid.New())

	pool.EXPECT().
		Conn(testifymock.Anything, testifymock.Anything).
		RunAndReturn(func(ctx context.Context, fn repo.ConnHandler) error {
			return fn(ctx, nil)
		})
	merchantProfile.EXPECT().Conn(testifymock.Anything).Return(merchantProfileQ)
	merchantProfileQ.EXPECT().
		GetByMerchantID(testifymock.Anything, merchantID).
		Return(model.MerchantProfile{ID: model.MerchantProfileID(uuid.New()), ExternalMerchantID: merchantID}, nil)
	branchProfile.EXPECT().Conn(testifymock.Anything).Return(branchQ).Once()
	branchQ.EXPECT().
		CountByMerchantID(testifymock.Anything, merchantID, model.MerchantOutletScope{Kind: model.AllMerchantOutlets}).
		Return(int64(3), nil)
	branchQ.EXPECT().
		ListByMerchantIDOffset(
			testifymock.Anything,
			merchantID,
			model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
			testifymock.MatchedBy(func(page pagination.OffsetRequest) bool {
				return page.Page == 1 && page.Limit == 20
			}),
		).
		Return([]model.MerchantOutlet{{
			ID:                 model.MerchantOutletID(uuid.New()),
			ExternalMerchantID: merchantID,
			ExternalOutletID:   model.ExternalOutletID(uuid.New()),
			Presences:          []model.OutletPresence{model.OutletPresencePhysical},
			Status:             model.SuspendedOutletStatus,
			CreatedAt:          time.Now().UTC(),
			UpdatedAt:          time.Now().UTC(),
		}}, nil)

	uc := merchantuc.New(pool, merchantProfile, branchProfile, nil)

	out, err := uc.ListOutlets(context.Background(), merchantuc.ListOutletsInput{
		OutletScope:        model.MerchantOutletScope{Kind: model.AllMerchantOutlets},
		ExternalMerchantID: merchantID,
		Mode:               merchantuc.PaginationModePage,
		Offset: pagination.OffsetRequest{
			Page:  1,
			Limit: 20,
		},
	})
	require.NoError(t, err)
	require.Len(t, out.Outlets, 1)
	require.Equal(t, model.SuspendedOutletStatus, out.Outlets[0].Status)
	require.NotNil(t, out.Page)
	require.Equal(t, int64(3), out.Page.Total)
}

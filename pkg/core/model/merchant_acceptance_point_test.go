package model

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestNewMerchantAcceptancePoint(t *testing.T) {
	profile := MerchantProfile{
		ID:                 MerchantProfileID(uuid.New()),
		ExternalMerchantID: ExternalMerchantID(uuid.New()),
	}
	id := MerchantAcceptancePointID(uuid.New())
	channel := ExternalSalesChannelID("social-1")
	valid := SalesChannelSnapshot{
		ID:                  channel,
		ExternalMerchantID:  profile.ExternalMerchantID,
		Kind:                SocialMediaSalesChannel,
		Status:              ActiveSalesChannel,
		ReferenceVersion:    "ref-1",
		DestinationRevision: "destination-1",
		ObservedAt:          time.Unix(1, 0),
	}

	tests := []struct {
		name    string
		change  func(*SalesChannelSnapshot)
		wantErr error
	}{
		{name: "social only"},
		{name: "website", change: func(s *SalesChannelSnapshot) { s.Kind = WebsiteSalesChannel }},
		{name: "cross merchant", change: func(s *SalesChannelSnapshot) { s.ExternalMerchantID = ExternalMerchantID(uuid.New()) }, wantErr: ErrSalesChannelOwnerMismatch},
		{name: "wrong channel", change: func(s *SalesChannelSnapshot) { s.ID = "other" }, wantErr: ErrInvalidSalesChannelReference},
		{name: "missing version", change: func(s *SalesChannelSnapshot) { s.ReferenceVersion = "" }, wantErr: ErrInvalidSalesChannelReference},
		{name: "missing destination revision", change: func(s *SalesChannelSnapshot) { s.DestinationRevision = "" }, wantErr: ErrInvalidSalesChannelReference},
		{name: "missing observation time", change: func(s *SalesChannelSnapshot) { s.ObservedAt = time.Time{} }, wantErr: ErrInvalidSalesChannelReference},
		{name: "inactive channel", change: func(s *SalesChannelSnapshot) { s.Status = InactiveSalesChannel }, wantErr: ErrSalesChannelNotEligible},
		{name: "unknown status", change: func(s *SalesChannelSnapshot) { s.Status = "" }, wantErr: ErrSalesChannelNotEligible},
		{name: "unknown kind", change: func(s *SalesChannelSnapshot) { s.Kind = "physical" }, wantErr: ErrSalesChannelNotEligible},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snapshot := valid
			if tt.change != nil {
				tt.change(&snapshot)
			}

			point, err := NewMerchantAcceptancePoint(id, profile, channel, snapshot)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.Zero(t, point)
				return
			}

			require.NoError(t, err)
			require.Equal(t, MerchantAcceptancePoint{
				ID:                id,
				MerchantProfileID: profile.ID,
				SalesChannel:      snapshot,
				Status:            PendingReadinessAcceptancePointStatus,
			}, point)
		})
	}

	_, err := NewMerchantAcceptancePoint(MerchantAcceptancePointID{}, profile, channel, valid)
	require.ErrorIs(t, err, ErrInvalidAcceptancePoint)
}

func TestMerchantAcceptancePointSalesChannelContinuity(t *testing.T) {
	profile := MerchantProfile{
		ID:                 MerchantProfileID(uuid.New()),
		ExternalMerchantID: ExternalMerchantID(uuid.New()),
	}
	snapshot := SalesChannelSnapshot{
		ID:                  "social-1",
		ExternalMerchantID:  profile.ExternalMerchantID,
		Kind:                SocialMediaSalesChannel,
		Status:              ActiveSalesChannel,
		ReferenceVersion:    "ref-1",
		DestinationRevision: "destination-1",
		ObservedAt:          time.Unix(1, 0),
	}
	point, err := NewMerchantAcceptancePoint(MerchantAcceptancePointID(uuid.New()), profile, snapshot.ID, snapshot)
	require.NoError(t, err)

	current := snapshot
	current.ReferenceVersion = "ref-2"
	current.ObservedAt = time.Unix(2, 0)
	require.NoError(t, point.ValidateCurrentSalesChannel(current))

	current.DestinationRevision = "destination-2"
	require.ErrorIs(t, point.ValidateCurrentSalesChannel(current), ErrSalesChannelDestinationChanged)

	current.DestinationRevision = snapshot.DestinationRevision
	current.Kind = WebsiteSalesChannel
	require.ErrorIs(t, point.ValidateCurrentSalesChannel(current), ErrSalesChannelDestinationChanged)

	current.Kind = snapshot.Kind
	current.Status = InactiveSalesChannel
	require.ErrorIs(t, point.ValidateCurrentSalesChannel(current), ErrSalesChannelNotEligible)
	require.Equal(t, snapshot, point.SalesChannel)
	require.Equal(t, PendingReadinessAcceptancePointStatus, point.Status)
}

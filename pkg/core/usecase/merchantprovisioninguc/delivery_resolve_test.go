package merchantprovisioninguc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type resolveClient struct {
	ref    merchant.Reference
	refErr error
}

func (c resolveClient) GetParticipation(context.Context, model.MerchantParticipationRequestID) (merchant.Reference, error) {
	if c.refErr != nil {
		return merchant.Reference{}, c.refErr
	}

	return c.ref, nil
}

func (c resolveClient) ReportProgress(context.Context, merchant.Progress) (merchant.Snapshot, error) {
	return merchant.Snapshot{}, errors.New("report unused in resolve tests")
}

func TestResolveDeliveryResult_ConfirmedDelivery(t *testing.T) {
	t.Parallel()

	p := sampleParticipation(1, 1, model.MerchantParticipationReady)
	progress := merchant.Progress{
		RequestID:           p.RequestID,
		EventID:             p.EventID,
		OwnerVersion:        p.OwnerVersion,
		DeclarationRevision: p.DeclarationRevision,
		Status:              p.ProgressStatus,
		AccountReference:    "acct",
	}
	snapshot := merchant.Snapshot{
		RequestID:           p.RequestID,
		BusinessLine:        "bnpl",
		Status:              p.ProgressStatus,
		OwnerVersion:        p.OwnerVersion,
		DeclarationRevision: p.DeclarationRevision,
		AccountReference:    "acct",
	}

	result := resolveDeliveryResult(p, progress, snapshot, nil, time.Now().UTC(), resolveClient{}, context.Background())
	require.Equal(t, "delivered", result.Status)
	require.Empty(t, result.Reason)
}

func TestResolveDeliveryResult_DeclarationRevisionConflict_OwnerVersionRelations(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	p := sampleParticipation(1, 0, model.MerchantParticipationChangesRequested)
	progress := merchant.Progress{
		RequestID:           p.RequestID,
		EventID:             p.EventID,
		OwnerVersion:        p.OwnerVersion,
		DeclarationRevision: p.DeclarationRevision,
		Status:              p.ProgressStatus,
		Issues:              []model.MerchantParticipationIssue{{Field: "currency", Code: "required", Message: "required"}},
	}

	t.Run("remote owner version lower enables revision zero supersession", func(t *testing.T) {
		t.Parallel()
		client := resolveClient{ref: merchant.Reference{
			RequestID:           p.RequestID,
			MerchantID:          p.MerchantID,
			ApplicationID:       p.ApplicationID,
			BusinessLine:        "bnpl",
			DeclarationRevision: 1,
			OwnerVersion:        0,
		}}
		result := resolveDeliveryResult(
			p,
			progress,
			merchant.Snapshot{},
			merchant.ErrDeclarationRevisionConflict,
			now,
			client,
			context.Background(),
		)
		require.Equal(t, "superseded", result.Status)
		require.Equal(t, "declaration_completed_before_delivery", result.Reason)
	})

	t.Run("remote owner version equal blocks without delivered fall-through", func(t *testing.T) {
		t.Parallel()
		client := resolveClient{ref: merchant.Reference{
			RequestID:           p.RequestID,
			MerchantID:          p.MerchantID,
			ApplicationID:       p.ApplicationID,
			BusinessLine:        "bnpl",
			DeclarationRevision: 1,
			OwnerVersion:        p.OwnerVersion,
		}}
		result := resolveDeliveryResult(
			p,
			progress,
			merchant.Snapshot{},
			merchant.ErrDeclarationRevisionConflict,
			now,
			client,
			context.Background(),
		)
		require.Equal(t, "blocked", result.Status)
		require.Equal(t, "merchant_declaration_revision_conflict", result.Reason)
	})

	t.Run("remote owner version greater blocks without delivered fall-through", func(t *testing.T) {
		t.Parallel()
		client := resolveClient{ref: merchant.Reference{
			RequestID:           p.RequestID,
			MerchantID:          p.MerchantID,
			ApplicationID:       p.ApplicationID,
			BusinessLine:        "bnpl",
			DeclarationRevision: 1,
			OwnerVersion:        p.OwnerVersion + 3,
		}}
		result := resolveDeliveryResult(
			p,
			progress,
			merchant.Snapshot{},
			merchant.ErrDeclarationRevisionConflict,
			now,
			client,
			context.Background(),
		)
		require.Equal(t, "blocked", result.Status)
		require.Equal(t, "merchant_declaration_revision_conflict", result.Reason)
	})

	t.Run("reconciliation failure stays pending", func(t *testing.T) {
		t.Parallel()
		client := resolveClient{refErr: errors.New("temporary outage")}
		result := resolveDeliveryResult(
			p,
			progress,
			merchant.Snapshot{},
			merchant.ErrDeclarationRevisionConflict,
			now,
			client,
			context.Background(),
		)
		require.Equal(t, "pending", result.Status)
		require.Equal(t, "merchant_reconciliation_unavailable", result.Reason)
	})
}

func TestResolveDeliveryResult_AmbiguousProjectionMismatch(t *testing.T) {
	t.Parallel()

	p := sampleParticipation(2, 1, model.MerchantParticipationReady)
	progress := merchant.Progress{
		RequestID:           p.RequestID,
		EventID:             p.EventID,
		OwnerVersion:        p.OwnerVersion,
		DeclarationRevision: p.DeclarationRevision,
		Status:              p.ProgressStatus,
		AccountReference:    "acct",
	}
	snapshot := merchant.Snapshot{
		RequestID:           p.RequestID,
		BusinessLine:        "bnpl",
		Status:              model.MerchantParticipationProvisioning,
		OwnerVersion:        p.OwnerVersion,
		DeclarationRevision: p.DeclarationRevision,
		AccountReference:    "acct",
	}

	result := resolveDeliveryResult(p, progress, snapshot, nil, time.Now().UTC(), resolveClient{}, context.Background())
	require.Equal(t, "blocked", result.Status)
	require.Equal(t, "merchant_projection_mismatch", result.Reason)
}

func sampleParticipation(ownerVersion, declarationRevision int64, status string) model.MerchantParticipation {
	return model.MerchantParticipation{
		RequestID:           model.MerchantParticipationRequestID(uuid.New()),
		ApplicationID:       model.MerchantApplicationID(uuid.New()),
		MerchantID:          model.ExternalMerchantID(uuid.New()),
		EventID:             uuid.NewString(),
		OwnerVersion:        ownerVersion,
		DeclarationRevision: declarationRevision,
		ProgressStatus:      status,
		AttemptCount:        1,
		Issues: []model.MerchantParticipationIssue{
			{Field: "currency", Code: "required", Message: "required"},
		},
	}
}

func TestResolveDeliveryResult_AheadSnapshotIsNotReceipt(t *testing.T) {
	t.Parallel()
	p := sampleParticipation(1, 1, model.MerchantParticipationReady)
	progress := merchant.Progress{RequestID: p.RequestID, EventID: p.EventID, OwnerVersion: p.OwnerVersion, DeclarationRevision: p.DeclarationRevision, Status: p.ProgressStatus, AccountReference: "acct"}
	snapshot := merchant.Snapshot{RequestID: p.RequestID, BusinessLine: "bnpl", Status: p.ProgressStatus, OwnerVersion: p.OwnerVersion + 1, DeclarationRevision: p.DeclarationRevision, AccountReference: "acct"}
	result := resolveDeliveryResult(p, progress, snapshot, nil, time.Now().UTC(), resolveClient{}, context.Background())
	require.Equal(t, "blocked", result.Status)
	snapshot.OwnerVersion = p.OwnerVersion
	snapshot.DeclarationRevision++
	result = resolveDeliveryResult(p, progress, snapshot, nil, time.Now().UTC(), resolveClient{}, context.Background())
	require.Equal(t, "blocked", result.Status)
}

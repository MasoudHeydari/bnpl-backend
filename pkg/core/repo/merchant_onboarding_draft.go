package repo

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// MerchantOnboardingDraft stores resumable progress before submission.
type MerchantOnboardingDraft interface {
	Conn(Conn) MerchantOnboardingDraftReader
	Tx(Tx) MerchantOnboardingDraftWriter
}

// MerchantOnboardingDraftReader reads only by authorized Merchant. Current progress
// prefers the editable draft; commands and point admission use exact scoped evidence.
type MerchantOnboardingDraftReader interface {
	GetByMerchant(ctx context.Context, owner model.ExternalMerchantID) (model.MerchantOnboardingDraft, error)
	GetByID(ctx context.Context, owner model.ExternalMerchantID, id model.MerchantOnboardingDraftID) (model.MerchantOnboardingDraft, error)
	GetSealedByChannel(ctx context.Context, owner model.ExternalMerchantID, channel model.ExternalSalesChannelID, destinationRevision string) (model.MerchantOnboardingDraft, error)
}

// MerchantOnboardingDraftSelection is an internal command, not a transport DTO.
type MerchantOnboardingDraftSelection struct {
	DraftID          model.MerchantOnboardingDraftID
	Owner            model.ExternalMerchantID
	ExpectedRevision int64
	ChannelID        model.ExternalSalesChannelID
	Observation      model.SalesChannelSnapshot
	Actor            model.SubjectID
	At               time.Time
}

// MerchantOnboardingDraftWriter writes progress with a scoped revision fence.
type MerchantOnboardingDraftWriter interface {
	MerchantOnboardingDraftReader
	Insert(ctx context.Context, draft model.MerchantOnboardingDraft) (model.MerchantOnboardingDraft, error)
	SelectChannel(ctx context.Context, selection MerchantOnboardingDraftSelection) (model.MerchantOnboardingDraft, error)
	Seal(ctx context.Context, snapshot model.MerchantOnboardingSubmissionSnapshot, actor model.SubjectID, at time.Time) (model.MerchantOnboardingDraft, error)
}

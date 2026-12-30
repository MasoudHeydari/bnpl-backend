package merchant

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// MerchantType is a Merchant-owned registration fact, independent of status.
type MerchantType string

const (
	UnknownMerchantType     MerchantType = "unknown"
	IndividualMerchantType  MerchantType = "individual"
	LegalEntityMerchantType MerchantType = "legal_entity"
)

// BaseRegistrationStatus is distinct from commercial status and BNPL participation.
type BaseRegistrationStatus string

const (
	UnknownBaseRegistration      BaseRegistrationStatus = "unknown"
	NotCompletedBaseRegistration BaseRegistrationStatus = "not_completed"
	CompletedBaseRegistration    BaseRegistrationStatus = "completed"
)

// SalesChannelReference is a read of the channel's own status and identity.
// It is not permission to activate an Acceptance Point or to sell credit.
type SalesChannelReference struct {
	ID          model.ExternalSalesChannelID
	MerchantID  model.ExternalMerchantID
	Kind        model.SalesChannelKind
	Status      model.SalesChannelStatus
	DisplayName *string
	Version     int64
	ObservedAt  time.Time
	Website     *WebsiteDestination
	Social      *SocialDestination
}

// WebsiteDestination describes the Merchant-registered public URL.
type WebsiteDestination struct{ PublicURL string }

// SocialDestination describes the registered account, not proof of ownership.
type SocialDestination struct {
	PlatformCode  string
	AccountHandle string
	PlatformLabel string // Merchant catalog display label; not destination identity.
}

// BindingSnapshot keeps an internal, opaque identity check for a destination,
// not a provider revision. The official provider assigns a new ID on a
// material replacement. The fingerprint additionally detects changed facts on
// a reused ID while ignoring display-only changes.
func (r SalesChannelReference) BindingSnapshot() (model.SalesChannelSnapshot, error) {
	if r.Version <= 0 || r.ID.IsZero() || r.MerchantID.IsZero() || r.ObservedAt.IsZero() {
		return model.SalesChannelSnapshot{}, ErrReferenceFactsUnknown
	}

	var destination string
	switch {
	case r.Kind == model.WebsiteSalesChannel && r.Website != nil && r.Social == nil && r.Website.PublicURL != "":
		destination = fmt.Sprintf("website %q", r.Website.PublicURL)

	case r.Kind == model.SocialMediaSalesChannel && r.Social != nil && r.Website == nil &&
		r.Social.PlatformCode != "" && r.Social.AccountHandle != "":
		destination = fmt.Sprintf("social %q %q", r.Social.PlatformCode, r.Social.AccountHandle)

	default:
		return model.SalesChannelSnapshot{}, ErrProtocolFailure
	}

	return model.SalesChannelSnapshot{
		ID:                  r.ID,
		ExternalMerchantID:  r.MerchantID,
		Kind:                r.Kind,
		Status:              r.Status,
		ReferenceVersion:    strconv.FormatInt(r.Version, 10),
		DestinationRevision: fmt.Sprintf("%x", sha256.Sum256([]byte(destination))),
		ObservedAt:          r.ObservedAt,
	}, nil
}

// ListSalesChannelsResult is one provider page, including inactive and retired rows.
type ListSalesChannelsResult struct {
	Channels      []SalesChannelReference
	NextPageToken string
	ObservedAt    time.Time
}

// SalesChannelReferenceClient is implemented by the same adapter as Merchant
// and Outlet reference. Legacy consumers need not call the new RPCs.
type SalesChannelReferenceClient interface {
	GetSalesChannel(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
		channelID model.ExternalSalesChannelID,
	) (SalesChannelReference, error)
	ListSalesChannels(
		ctx context.Context,
		merchantID model.ExternalMerchantID,
		pageSize uint32,
		pageToken string,
	) (ListSalesChannelsResult, error)
}

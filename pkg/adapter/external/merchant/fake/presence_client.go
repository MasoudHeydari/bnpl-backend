package fake

import (
	"context"
	"sync"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var _ merchant.PresenceClient = (*PresenceClient)(nil)

// PresenceClient is a controllable PresenceClient for unit tests.
type PresenceClient struct {
	mu        sync.Mutex
	presences map[model.ExternalMerchantPresenceID]merchant.PresenceRef
	err       error
}

// NewPresenceClient constructs an empty presence fake.
func NewPresenceClient() *PresenceClient {
	return &PresenceClient{
		presences: make(map[model.ExternalMerchantPresenceID]merchant.PresenceRef),
	}
}

// SetPresence registers a presence projection returned by GetPresence.
func (c *PresenceClient) SetPresence(presence merchant.PresenceRef) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.presences[presence.PresenceID] = presence
}

// SetError forces GetPresence to return err.
func (c *PresenceClient) SetError(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.err = err
}

// GetPresence returns a configured presence or ErrReferenceNotFound.
func (c *PresenceClient) GetPresence(
	_ context.Context,
	merchantID model.ExternalMerchantID,
	presenceID model.ExternalMerchantPresenceID,
) (merchant.PresenceRef, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.err != nil {
		return merchant.PresenceRef{}, c.err
	}

	presence, ok := c.presences[presenceID]
	if !ok {
		return merchant.PresenceRef{}, merchant.ErrReferenceNotFound
	}

	if !merchantID.IsZero() && presence.MerchantID != merchantID {
		return merchant.PresenceRef{}, merchant.ErrReferenceNotFound
	}

	return presence, nil
}

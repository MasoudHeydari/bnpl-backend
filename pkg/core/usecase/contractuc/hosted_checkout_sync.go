package contractuc

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// HostedCheckoutSync aligns a hosted CheckoutSession when a payment_pending
// contract is safely expired. Implemented by checkoutsessionuc.UseCase.
type HostedCheckoutSync interface {
	ApplyPaymentPendingContractExpired(
		ctx context.Context,
		tx repo.Tx,
		contractID model.ContractID,
		now time.Time,
	) error
}

// HostedCheckoutExpiryLink bridges the cycle between the hosted Confirmation
// Saga (which needs Contract) and Contract expiry (which needs hosted checkout
// synchronization in the same transaction). Composition binds once and calls
// Validate before publishing either service.
type HostedCheckoutExpiryLink struct {
	mu     sync.RWMutex
	target HostedCheckoutSync
}

var errHostedCheckoutExpiryUnbound = errors.New("hosted checkout expiry link is not bound")

// NewHostedCheckoutExpiryLink creates an unpublished, fail-closed link.
func NewHostedCheckoutExpiryLink() *HostedCheckoutExpiryLink {
	return &HostedCheckoutExpiryLink{}
}

// Bind installs the final hosted checkout synchronizer exactly once.
func (l *HostedCheckoutExpiryLink) Bind(target HostedCheckoutSync) error {
	const op = "contractuc.HostedCheckoutExpiryLink.Bind"

	if missingDependency(target) {
		return fmt.Errorf("%s: hosted checkout synchronizer is required", op)
	}

	if _, chained := target.(*HostedCheckoutExpiryLink); chained {
		return fmt.Errorf("%s: target must be the final hosted checkout synchronizer, not another link", op)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.target != nil {
		return fmt.Errorf("%s: hosted checkout expiry link is already bound", op)
	}

	l.target = target

	return nil
}

// Validate must succeed before composition makes the constructed application
// available to transports or workers.
func (l *HostedCheckoutExpiryLink) Validate() error {
	if l.boundTarget() == nil {
		return errHostedCheckoutExpiryUnbound
	}

	return nil
}

func (l *HostedCheckoutExpiryLink) boundTarget() HostedCheckoutSync {
	if l == nil {
		return nil
	}

	l.mu.RLock()
	defer l.mu.RUnlock()

	return l.target
}

// ApplyPaymentPendingContractExpired fails closed while unbound. The caller's
// transaction therefore cannot commit Contract expiry without synchronization.
func (l *HostedCheckoutExpiryLink) ApplyPaymentPendingContractExpired(
	ctx context.Context,
	tx repo.Tx,
	contractID model.ContractID,
	now time.Time,
) error {
	target := l.boundTarget()
	if target == nil {
		return errHostedCheckoutExpiryUnbound
	}

	return target.ApplyPaymentPendingContractExpired(ctx, tx, contractID, now)
}

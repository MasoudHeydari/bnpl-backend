package merchantpaymentlinkuc

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func validateIdempotencyKey(key string) error {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" || trimmed != key {
		return idempotencyKeyRequiredError()
	}

	if utf8.RuneCountInString(key) > maxIdempotencyKeyLength {
		return idempotencyKeyTooLongError()
	}

	return nil
}

func (uc *UseCase) resolveGrace(requested *time.Duration) (time.Duration, error) {
	if requested == nil {
		return uc.cfg.DefaultGrace, nil
	}

	if *requested < 0 {
		return 0, gracePeriodInvalidError()
	}

	if *requested > uc.cfg.MaxGrace {
		return 0, gracePeriodTooLongError()
	}

	return *requested, nil
}

func (uc *UseCase) newPublicToken() (string, error) {
	const op = "merchantpaymentlinkuc.UseCase.newPublicToken"

	token, err := merchantpaymentlink.GeneratePublicToken(uc.random)
	if err != nil {
		return "", cerr.InternalError(fmt.Errorf("%s: generate token: %w", op, err))
	}

	return token, nil
}

func newLinkID() model.MerchantPaymentLinkID {
	return model.MerchantPaymentLinkID(uuid.New())
}

func toLinkView(link model.MerchantPaymentLink, now time.Time) LinkView {
	return LinkView{
		LinkID:             link.ID,
		RootLinkID:         link.RootLinkID,
		ExternalMerchantID: link.ExternalMerchantID,
		ExternalOutletID:   link.ExternalOutletID,
		ExternalPresenceID: link.ExternalPresenceID,
		PurchaseChannel:    link.PurchaseChannel,
		Version:            link.Version,
		Status:             link.Status,
		LifecycleUsable:    link.IsAcceptableAt(now),
		ValidFrom:          link.ValidFrom,
		ValidUntil:         link.ValidUntil,
		CreatedAt:          link.CreatedAt,
		UpdatedAt:          link.UpdatedAt,
	}
}

func mapLinkNotFound(err error) error {
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return linkNotFoundError(err)
	}

	return err
}

// authorizeOutlet preserves the existing ownership error for both a different
// merchant and an outlet outside the current workspace.
func authorizeOutlet(
	merchantID model.ExternalMerchantID,
	scope model.MerchantOutletScope,
	link model.MerchantPaymentLink,
) error {
	const op = "merchantpaymentlinkuc.authorizeOutlet"

	if link.ExternalMerchantID != merchantID || !scope.AllowsOutlet(link.ExternalOutletID) {
		return linkOwnershipError(fmt.Errorf("%s: link is outside the current merchant workspace", op))
	}

	return nil
}

func authorizeChainVersion(seed model.MerchantPaymentLink, link model.MerchantPaymentLink) error {
	const op = "merchantpaymentlinkuc.authorizeChainVersion"

	if link.RootLinkID != seed.RootLinkID ||
		link.ExternalMerchantID != seed.ExternalMerchantID ||
		link.ExternalOutletID != seed.ExternalOutletID ||
		link.ExternalPresenceID != seed.ExternalPresenceID ||
		link.MerchantProfileID != seed.MerchantProfileID ||
		link.MerchantOutletID != seed.MerchantOutletID ||
		link.MerchantPresenceID != seed.MerchantPresenceID {
		return fmt.Errorf("%s: inconsistent merchant payment link chain", op)
	}

	return nil
}

// lockLinkRoot fences mutations and repeats the source lookup after locking.
// Callers must not hold a version-row lock before the root lock.
func lockLinkRoot(
	ctx context.Context,
	linkQ repo.MerchantPaymentLinkTxQueryer,
	seed model.MerchantPaymentLink,
) (model.MerchantPaymentLink, error) {
	const op = "merchantpaymentlinkuc.lockLinkRoot"

	root, err := linkQ.LockByID(ctx, seed.RootLinkID)
	if err != nil {
		return model.MerchantPaymentLink{}, fmt.Errorf("%s: lock payment link root: %w", op, err)
	}

	err = authorizeChainVersion(seed, root)
	if err != nil {
		return model.MerchantPaymentLink{}, err
	}

	current, err := linkQ.GetByID(ctx, seed.ID)
	if err != nil {
		return model.MerchantPaymentLink{}, fmt.Errorf("%s: reload payment link source: %w", op, err)
	}

	err = authorizeChainVersion(seed, current)
	if err != nil {
		return model.MerchantPaymentLink{}, err
	}

	return current, nil
}

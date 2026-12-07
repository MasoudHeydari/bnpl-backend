package merchantpaymentlinkuc

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
	"github.com/parstis/bnpl-backend/pkg/core/model"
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

func toLinkView(link model.MerchantPaymentLink) LinkView {
	return LinkView{
		LinkID:             link.ID,
		RootLinkID:         link.RootLinkID,
		ExternalMerchantID: link.ExternalMerchantID,
		ExternalOutletID:   link.ExternalOutletID,
		ExternalPresenceID: link.ExternalPresenceID,
		PurchaseChannel:    link.PurchaseChannel,
		Version:            link.Version,
		Status:             link.Status,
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

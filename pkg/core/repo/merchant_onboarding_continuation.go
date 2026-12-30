package repo

import (
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// OnboardingContinuationClaim is a lease of one already committed consent.
// It grants no signing, acceptance, or finance permission of its own.
type OnboardingContinuationClaim struct {
	ConsentCommandID  uuid.UUID               `db:"consent_command_id"`
	AgreementID       model.AgreementID       `db:"agreement_id"`
	MerchantProfileID model.MerchantProfileID `db:"merchant_profile_id"`
	Generation        int64                   `db:"generation"`
	ClaimUntil        time.Time               `db:"claim_until"`
}

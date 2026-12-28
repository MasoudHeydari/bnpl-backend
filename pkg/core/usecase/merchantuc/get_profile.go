package merchantuc

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// GetProfile returns the authenticated merchant's BNPL profile and display attributes.
//
// Missing merchant profiles are resource-not-found; this endpoint does not
// auto-provision merchants. Client-safe error messages/details are produced in
// the application layer without referring to HTTP headers or transport types.
func (uc *UseCase) GetProfile(ctx context.Context, input GetProfileInput) (GetProfileOutput, error) {
	if input.ExternalMerchantID.IsZero() {
		return GetProfileOutput{}, merchantIDRequiredError()
	}

	var output GetProfileOutput
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		merchantProfileQ := uc.merchantProfile.Conn(conn)
		profile, err := merchantProfileQ.GetByMerchantID(ctx, input.ExternalMerchantID)
		if err != nil {
			if cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return merchantProfileNotFoundError(err)
			}

			return err
		}

		output = GetProfileOutput{
			ExternalMerchantID: profile.ExternalMerchantID,
			DisplayName:        profile.DisplayName,
			Status:             profile.Status,
			FundingModels:      profile.FundingModels,
			SettlementModels:   profile.SettlementModels,
			Currencies:         profile.Currencies,
			MaxAmountMinor:     profile.MaxAmountMinor,
			Currency:           profile.Currency,
			MaxTenureMonths:    profile.MaxTenureMonths,
			Jurisdiction:       profile.Jurisdiction,
			CreatedAt:          profile.CreatedAt,
			UpdatedAt:          profile.UpdatedAt,
		}

		return nil
	})
	if err != nil {
		return GetProfileOutput{}, err
	}

	return output, nil
}

// GetProfileInput identifies the authenticated external merchant.
//
// ExternalMerchantID is merchant_profiles.external_merchant_id from Merchant Workspace, not
// merchant_profiles.id.
type GetProfileInput struct {
	// ExternalMerchantID is the resolved Merchant identity mapped to merchant_profiles.external_merchant_id.
	ExternalMerchantID model.ExternalMerchantID
}

// GetProfileOutput carries merchant display attributes and BNPL participation settings.
//
// RiskTier is intentionally omitted from this merchant-facing projection.
type GetProfileOutput struct {
	// ExternalMerchantID is the resolved Merchant identity mapped to merchant_profiles.external_merchant_id.
	ExternalMerchantID model.ExternalMerchantID
	// DisplayName is the BNPL-owned Hosted Checkout/OTP projection.
	DisplayName string
	// Status is the current lifecycle status.
	Status model.MerchantStatus
	// FundingModels lists supported funding models.
	FundingModels []model.FundingModel
	// SettlementModels lists supported settlement models.
	SettlementModels []model.SettlementModel
	// Currencies lists supported currencies.
	Currencies []model.Currency
	// MaxAmountMinor is the maximum allowed purchase amount in minor currency units.
	MaxAmountMinor uint64
	// Currency is the currency for MaxAmountMinor.
	Currency model.Currency
	// MaxTenureMonths is the maximum tenure in months.
	MaxTenureMonths uint
	// Jurisdiction is the operating jurisdiction.
	Jurisdiction model.Jurisdiction
	// CreatedAt is when the record was created.
	CreatedAt time.Time
	// UpdatedAt is when the record was last updated.
	UpdatedAt time.Time
}

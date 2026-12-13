package model

import (
	"encoding/json"
	"errors"
)

// ErrMerchantAgreementCurrentSubjectUnconfirmed means the profile has not
// recorded a versioned contracting Subject from Merchant Reference.
var ErrMerchantAgreementCurrentSubjectUnconfirmed = errors.New("merchant profile contracting party is unconfirmed")

// ErrMerchantAgreementLocalReferenceStale means the local Merchant projection
// predates the official Merchant floor or the commercial reference frozen in the agreement.
var ErrMerchantAgreementLocalReferenceStale = errors.New("merchant profile commercial reference predates the agreement")

// CheckLocalMerchantAgreementAttribution checks only durable local evidence.
// A newer version for the same party does not invalidate an issued agreement.
// The legal evidence's expiry fences issuance, not use of an issued document.
func CheckLocalMerchantAgreementAttribution(snapshot []byte, profile MerchantProfile, officialFloor *int64) error {
	if officialFloor != nil && profile.AggregateVersion < *officialFloor {
		return ErrMerchantAgreementLocalReferenceStale
	}

	if profile.AggregateVersion <= 0 || profile.ExternalSubjectID == nil || profile.ExternalSubjectID.IsZero() {
		return ErrMerchantAgreementCurrentSubjectUnconfirmed
	}

	err := RequireMerchantAgreementAttribution(snapshot, profile.ExternalMerchantID, *profile.ExternalSubjectID)
	if err != nil {
		return err
	}

	var party AgreementPartySnapshot
	err = json.Unmarshal(snapshot, &party)
	if err != nil {
		return ErrMerchantAgreementAttributionUnconfirmed
	}

	if profile.AggregateVersion < party.Counterparty.MerchantVersion {
		return ErrMerchantAgreementLocalReferenceStale
	}

	return nil
}

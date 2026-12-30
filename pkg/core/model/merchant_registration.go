package model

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

// ValidateOnboardingRegistration requires explicit, supported registration facts.
// Physical outlet presence is not an eligibility fact for a sales-channel Point.
func ValidateOnboardingRegistration(kind *MerchantType, registration *BaseRegistrationStatus) error {
	if kind == nil || registration == nil || *kind == UnknownMerchantType || *registration == UnknownBaseRegistration {
		return ErrOnboardingRegistrationUnknown
	}

	if *kind != IndividualMerchantType && *kind != LegalEntityMerchantType {
		return ErrOnboardingRegistrationIneligible
	}

	if *registration != CompletedBaseRegistration {
		return ErrOnboardingRegistrationIneligible
	}

	return nil
}

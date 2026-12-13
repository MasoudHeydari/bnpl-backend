//go:build development

package fake

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

type fixture struct {
	Merchants []merchantFixture `yaml:"merchants"`
}

type merchantFixture struct {
	MerchantID           model.ExternalMerchantID   `yaml:"external_merchant_id"`
	ContractingSubjectID model.ExternalSubjectID    `yaml:"contracting_subject_id"`
	TradeName            string                     `yaml:"trade_name"`
	CommercialStatus     merchant.OperationalStatus `yaml:"commercial_status"`
	AggregateVersion     int64                      `yaml:"aggregate_version"`
	ObservedAt           time.Time                  `yaml:"observed_at"`
	Outlets              []outletFixture            `yaml:"outlets"`
	Legal                *legalFixture              `yaml:"legal_reference"`
}

type outletFixture struct {
	OutletID                   model.ExternalOutletID              `yaml:"external_outlet_id"`
	DisplayName                string                              `yaml:"display_name"`
	Status                     merchant.OperationalStatus          `yaml:"status"`
	AggregateVersion           int64                               `yaml:"aggregate_version"`
	Presences                  []model.OutletPresence              `yaml:"presences"`
	OrderPreparationOnly       *bool                               `yaml:"order_preparation_only"`
	VirtualPresenceAttestation merchant.VirtualPresenceAttestation `yaml:"virtual_presence_attestation"`
	ObservedAt                 time.Time                           `yaml:"observed_at"`
}

type legalFixture struct {
	LegalDataVersion  string                  `yaml:"legal_data_version"`
	EvidenceReference string                  `yaml:"evidence_reference"`
	VerifiedAt        time.Time               `yaml:"verified_at"`
	ObservedAt        time.Time               `yaml:"observed_at"`
	ValidUntil        *time.Time              `yaml:"valid_until"`
	Individual        *individualLegalFixture `yaml:"individual"`
	Company           *companyLegalFixture    `yaml:"company"`
	LegalAddress      *string                 `yaml:"legal_address"`
	PostalCode        *string                 `yaml:"postal_code"`
}

type individualLegalFixture struct {
	GivenName    string `yaml:"given_name"`
	FamilyName   string `yaml:"family_name"`
	NationalCode string `yaml:"national_code"`
}

type companyLegalFixture struct {
	RegisteredName     string  `yaml:"registered_name"`
	NationalIdentifier string  `yaml:"national_identifier"`
	RegistrationNumber *string `yaml:"registration_number"`
}

func (f merchantFixture) reference() (merchant.MerchantRef, error) {
	const op = "fake.merchantFixture.reference"

	if f.MerchantID.IsZero() || f.ContractingSubjectID.IsZero() || strings.TrimSpace(f.TradeName) == "" ||
		!f.CommercialStatus.IsValid() || f.AggregateVersion <= 0 || !validTime(f.ObservedAt) {
		return merchant.MerchantRef{}, fmt.Errorf("%s: invalid or missing merchant reference fields", op)
	}

	return merchant.MerchantRef{
		MerchantID:           f.MerchantID,
		ContractingSubjectID: f.ContractingSubjectID,
		TradeName:            f.TradeName,
		CommercialStatus:     f.CommercialStatus,
		AggregateVersion:     f.AggregateVersion,
		ObservedAt:           f.ObservedAt.UTC(),
	}, nil
}

func (f outletFixture) reference(parent model.ExternalMerchantID) (merchant.OutletRef, error) {
	const op = "fake.outletFixture.reference"

	if f.OutletID.IsZero() || strings.TrimSpace(f.DisplayName) == "" || !f.Status.IsValid() ||
		f.AggregateVersion <= 0 || f.OrderPreparationOnly == nil || !validTime(f.ObservedAt) {
		return merchant.OutletRef{}, fmt.Errorf("%s: invalid or missing outlet reference fields", op)
	}

	if len(f.Presences) == 0 || len(f.Presences) > 2 {
		return merchant.OutletRef{}, fmt.Errorf("%s: invalid number of outlet presences", op)
	}

	var previous model.OutletPresence
	for _, presence := range f.Presences {
		if !presence.IsValid() || presence <= previous {
			return merchant.OutletRef{}, fmt.Errorf("%s: invalid, duplicate, or unordered outlet presence", op)
		}

		previous = presence
	}

	virtual := slices.Contains(f.Presences, model.OutletPresenceVirtual)
	attestation := f.VirtualPresenceAttestation
	if (!virtual && attestation != merchant.VirtualPresenceNotApplicable) ||
		(virtual && attestation != merchant.VirtualPresenceNotAttested && attestation != merchant.VirtualPresenceAttested) {
		return merchant.OutletRef{}, fmt.Errorf("%s: attestation does not match outlet presence", op)
	}

	return merchant.OutletRef{
		OutletID:                   f.OutletID,
		MerchantID:                 parent,
		DisplayName:                f.DisplayName,
		Status:                     f.Status,
		AggregateVersion:           f.AggregateVersion,
		Versions:                   merchant.ReferenceVersions{OutletAggregateVersion: f.AggregateVersion},
		Presences:                  f.Presences,
		OrderPreparationOnly:       *f.OrderPreparationOnly,
		VirtualPresenceAttestation: attestation,
		ObservedAt:                 f.ObservedAt.UTC(),
	}, nil
}

func (f legalFixture) reference(parent merchant.MerchantRef) (merchant.LegalReference, error) {
	const op = "fake.legalFixture.reference"

	if strings.TrimSpace(f.LegalDataVersion) == "" || strings.TrimSpace(f.EvidenceReference) == "" ||
		!validTime(f.VerifiedAt) || !validTime(f.ObservedAt) || f.ObservedAt.Before(f.VerifiedAt) ||
		!validOptional(f.LegalAddress) || !validOptional(f.PostalCode) {
		return merchant.LegalReference{}, fmt.Errorf("%s: invalid or missing legal evidence", op)
	}

	if f.ValidUntil != nil && (!validTime(*f.ValidUntil) || !f.ValidUntil.After(f.ObservedAt)) {
		return merchant.LegalReference{}, fmt.Errorf("%s: invalid legal validity window", op)
	}

	result := merchant.LegalReference{
		MerchantID:           parent.MerchantID,
		ContractingSubjectID: parent.ContractingSubjectID,
		LegalDataVersion:     f.LegalDataVersion,
		EvidenceReference:    f.EvidenceReference,
		VerifiedAt:           f.VerifiedAt.UTC(),
		ObservedAt:           f.ObservedAt.UTC(),
		LegalAddress:         f.LegalAddress,
		PostalCode:           f.PostalCode,
	}

	if f.ValidUntil != nil {
		until := f.ValidUntil.UTC()
		result.ValidUntil = &until
	}

	switch {
	case f.Individual != nil && f.Company == nil:
		if strings.TrimSpace(f.Individual.GivenName) == "" || strings.TrimSpace(f.Individual.FamilyName) == "" ||
			!asciiDigits(f.Individual.NationalCode, 10) {
			return merchant.LegalReference{}, fmt.Errorf("%s: invalid individual legal party", op)
		}

		result.Individual = &merchant.IndividualLegalParty{
			GivenName:    f.Individual.GivenName,
			FamilyName:   f.Individual.FamilyName,
			NationalCode: f.Individual.NationalCode,
		}

	case f.Company != nil && f.Individual == nil:
		if strings.TrimSpace(f.Company.RegisteredName) == "" || !asciiDigits(f.Company.NationalIdentifier, 11) ||
			!validOptional(f.Company.RegistrationNumber) {
			return merchant.LegalReference{}, fmt.Errorf("%s: invalid company legal party", op)
		}

		result.Company = &merchant.CompanyLegalParty{
			RegisteredName:     f.Company.RegisteredName,
			NationalIdentifier: f.Company.NationalIdentifier,
			RegistrationNumber: f.Company.RegistrationNumber,
		}

	default:
		return merchant.LegalReference{}, fmt.Errorf("%s: exactly one legal party is required", op)
	}

	return result, nil
}

func validTime(t time.Time) bool {
	return !t.IsZero() && t.Year() >= 1 && t.Year() <= 9999
}

func validOptional(value *string) bool {
	return value == nil || strings.TrimSpace(*value) != ""
}

func asciiDigits(value string, length int) bool {
	if len(value) != length {
		return false
	}

	for i := range len(value) {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}

	return true
}

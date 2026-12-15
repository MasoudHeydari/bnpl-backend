package grpc

import (
	"context"
	"fmt"
	"strings"
	"time"

	grpcclient "google.golang.org/grpc"

	referencev1 "github.com/parstis/bnpl-backend/gen/proto/parstis/merchant/reference/v1"
	"github.com/parstis/bnpl-backend/pkg/core/circuitbreaker"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const circuitMerchantLegalReference = "external.merchant.legal_reference"

var _ merchant.LegalReferenceClient = (*LegalReferenceClient)(nil)

// LegalReferenceClient implements the separately authorized legal service.
type LegalReferenceClient struct {
	client  referencev1.MerchantLegalReferenceServiceClient
	timeout time.Duration
	breaker circuitbreaker.CircuitBreaker
}

// NewLegalReferenceClient uses the private mTLS channel and independent breaker key.
func NewLegalReferenceClient(
	conn grpcclient.ClientConnInterface,
	timeout time.Duration,
	breaker circuitbreaker.CircuitBreaker,
) (*LegalReferenceClient, error) {
	const op = "grpc.NewLegalReferenceClient"

	if conn == nil || timeout <= 0 || breaker == nil {
		return nil, fmt.Errorf("%s: connection, positive timeout and circuit breaker are required", op)
	}

	return &LegalReferenceClient{
		client:  referencev1.NewMerchantLegalReferenceServiceClient(conn),
		timeout: timeout,
		breaker: breaker,
	}, nil
}

// GetMerchantLegalReference never substitutes a different contracting subject.
func (c *LegalReferenceClient) GetMerchantLegalReference(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	subjectID model.ExternalSubjectID,
) (merchant.LegalReference, error) {
	const op = "grpc.LegalReferenceClient.GetMerchantLegalReference"

	if merchantID.IsZero() || subjectID.IsZero() {
		return merchant.LegalReference{}, fmt.Errorf("%s: merchant and subject required: %w", op, merchant.ErrInvalidRequest)
	}

	request := &referencev1.GetMerchantLegalReferenceRequest{
		MerchantId:                   merchantID.String(),
		ExpectedContractingSubjectId: subjectID.String(),
	}
	var result merchant.LegalReference
	err := executeReference(
		ctx,
		c.timeout,
		c.breaker,
		circuitMerchantLegalReference,
		op,
		func(ctx context.Context) error {
			response, err := c.client.GetMerchantLegalReference(ctx, request)
			if err != nil {
				return err
			}

			result, err = toLegalReference(response, merchantID, subjectID)
			return err
		},
	)
	if err != nil {
		return merchant.LegalReference{}, err
	}

	return result, nil
}

func toLegalReference(
	response *referencev1.GetMerchantLegalReferenceResponse,
	merchantID model.ExternalMerchantID,
	subjectID model.ExternalSubjectID,
) (merchant.LegalReference, error) {
	const op = "grpc.toLegalReference"

	if response == nil || response.GetMerchantId() != merchantID.String() ||
		response.GetContractingSubjectId() != subjectID.String() {
		return merchant.LegalReference{}, fmt.Errorf("%s: invalid legal reference identity: %w", op, merchant.ErrProtocolFailure)
	}

	if response.GetVerificationStatus() != referencev1.LegalVerificationStatus_LEGAL_VERIFICATION_STATUS_VERIFIED ||
		strings.TrimSpace(response.GetLegalDataVersion()) == "" ||
		strings.TrimSpace(response.GetEvidenceReference()) == "" {
		return merchant.LegalReference{}, fmt.Errorf("%s: incomplete legal evidence: %w", op, merchant.ErrProtocolFailure)
	}

	verified, err := referenceTime(response.GetVerifiedAt())
	if err != nil {
		return merchant.LegalReference{}, fmt.Errorf("%s: invalid verification time: %w", op, merchant.ErrProtocolFailure)
	}

	observed, err := referenceTime(response.GetObservedAt())
	if err != nil || observed.Before(verified) {
		return merchant.LegalReference{}, fmt.Errorf("%s: invalid observation time: %w", op, merchant.ErrProtocolFailure)
	}

	ref := merchant.LegalReference{
		MerchantID:           merchantID,
		ContractingSubjectID: subjectID,
		LegalDataVersion:     response.GetLegalDataVersion(),
		EvidenceReference:    response.GetEvidenceReference(),
		VerifiedAt:           verified,
		ObservedAt:           observed,
		LegalAddress:         response.LegalAddress,
		PostalCode:           response.PostalCode,
	}

	if response.ValidUntil != nil {
		until, timeErr := referenceTime(response.ValidUntil)
		if timeErr != nil || !until.After(observed) {
			return merchant.LegalReference{}, fmt.Errorf("%s: invalid legal validity window: %w", op, merchant.ErrProtocolFailure)
		}

		ref.ValidUntil = &until
	}

	if !verifiedOptional(ref.LegalAddress) || !verifiedOptional(ref.PostalCode) {
		return merchant.LegalReference{}, fmt.Errorf("%s: invalid optional legal facts: %w", op, merchant.ErrProtocolFailure)
	}

	switch party := response.GetContractingParty().(type) {
	case *referencev1.GetMerchantLegalReferenceResponse_Individual:
		facts := party.Individual
		if facts == nil || strings.TrimSpace(facts.GetLegalGivenName()) == "" ||
			strings.TrimSpace(facts.GetLegalFamilyName()) == "" || !asciiDigits(facts.GetNationalCode(), 10) {
			return merchant.LegalReference{}, fmt.Errorf("%s: invalid individual facts: %w", op, merchant.ErrProtocolFailure)
		}

		ref.Individual = &merchant.IndividualLegalParty{
			GivenName:    facts.GetLegalGivenName(),
			FamilyName:   facts.GetLegalFamilyName(),
			NationalCode: facts.GetNationalCode(),
		}

	case *referencev1.GetMerchantLegalReferenceResponse_Company:
		facts := party.Company
		if facts == nil || strings.TrimSpace(facts.GetRegisteredLegalName()) == "" ||
			!asciiDigits(facts.GetNationalIdentifier(), 11) || !verifiedOptional(facts.CompanyRegistrationNumber) {
			return merchant.LegalReference{}, fmt.Errorf("%s: invalid company facts: %w", op, merchant.ErrProtocolFailure)
		}

		ref.Company = &merchant.CompanyLegalParty{
			RegisteredName:     facts.GetRegisteredLegalName(),
			NationalIdentifier: facts.GetNationalIdentifier(),
			RegistrationNumber: facts.CompanyRegistrationNumber,
		}

	default:
		return merchant.LegalReference{}, fmt.Errorf("%s: contracting party required: %w", op, merchant.ErrProtocolFailure)
	}

	return ref, nil
}

func asciiDigits(s string, size int) bool {
	if len(s) != size {
		return false
	}

	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}

	return true
}

func verifiedOptional(value *string) bool {
	return value == nil || strings.TrimSpace(*value) != ""
}

//go:build development

package fake

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/parstis/bnpl-backend/pkg/adapter/external/fakefixture"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

var (
	_ merchant.ReferenceClient      = (*Client)(nil)
	_ merchant.LegalReferenceClient = (*Client)(nil)
)

// Client holds one immutable snapshot for both Merchant reference ports.
type Client struct {
	merchants map[model.ExternalMerchantID]merchantRecord
	outlets   map[model.ExternalOutletID]merchant.OutletRef
}

type merchantRecord struct {
	reference merchant.MerchantRef
	legal     *merchant.LegalReference
	outlets   []merchant.OutletRef
}

// New loads and validates the development-only Merchant reference fixture.
func New(path string) (*Client, error) {
	const op = "fake.New"

	var data fixture
	err := fakefixture.Load(path, &data)
	if err != nil {
		return nil, fmt.Errorf("%s: load Merchant reference fixture: %w", op, err)
	}

	if len(data.Merchants) == 0 {
		return nil, fmt.Errorf("%s: merchants must contain at least one entry", op)
	}

	client := &Client{
		merchants: make(map[model.ExternalMerchantID]merchantRecord, len(data.Merchants)),
		outlets:   make(map[model.ExternalOutletID]merchant.OutletRef),
	}
	for i, entry := range data.Merchants {
		err := client.loadMerchant(entry)
		if err != nil {
			return nil, fmt.Errorf("%s: merchants[%d]: %w", op, i, err)
		}
	}

	return client, nil
}

func (c *Client) loadMerchant(entry merchantFixture) error {
	const op = "fake.Client.loadMerchant"

	ref, err := entry.reference()
	if err != nil {
		return fmt.Errorf("%s: validate merchant: %w", op, err)
	}

	if _, exists := c.merchants[ref.MerchantID]; exists {
		return fmt.Errorf("%s: duplicate merchant id", op)
	}

	record := merchantRecord{
		reference: ref,
		outlets:   make([]merchant.OutletRef, 0, len(entry.Outlets)),
	}
	if entry.Legal != nil {
		legal, err := entry.Legal.reference(ref)
		if err != nil {
			return fmt.Errorf("%s: validate legal reference: %w", op, err)
		}

		record.legal = &legal
	}

	for i, entry := range entry.Outlets {
		outlet, err := entry.reference(ref.MerchantID)
		if err != nil {
			return fmt.Errorf("%s: outlets[%d]: %w", op, i, err)
		}

		if _, exists := c.outlets[outlet.OutletID]; exists {
			return fmt.Errorf("%s: outlets[%d] uses duplicate outlet id", op, i)
		}

		c.outlets[outlet.OutletID] = outlet
		record.outlets = append(record.outlets, outlet)
	}

	slices.SortFunc(record.outlets, func(a, b merchant.OutletRef) int {
		return cmp.Compare(a.OutletID.String(), b.OutletID.String())
	})
	c.merchants[ref.MerchantID] = record

	return nil
}

// GetMerchant returns the configured commercial facts without BNPL eligibility.
func (c *Client) GetMerchant(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
) (merchant.MerchantRef, error) {
	if merchantID.IsZero() {
		return merchant.MerchantRef{}, merchant.ErrInvalidRequest
	}

	if err := ctx.Err(); err != nil {
		return merchant.MerchantRef{}, err
	}

	result, ok := c.merchants[merchantID]
	if !ok {
		return merchant.MerchantRef{}, merchant.ErrReferenceNotFound
	}

	return result.reference, nil
}

// GetOutlet returns a mapped outlet only if the requested merchant owns it.
func (c *Client) GetOutlet(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
) (merchant.OutletRef, error) {
	if merchantID.IsZero() || outletID.IsZero() {
		return merchant.OutletRef{}, merchant.ErrInvalidRequest
	}

	if err := ctx.Err(); err != nil {
		return merchant.OutletRef{}, err
	}

	result, ok := c.outlets[outletID]
	if !ok || result.MerchantID != merchantID {
		return merchant.OutletRef{}, merchant.ErrReferenceNotFound
	}

	result.Presences = slices.Clone(result.Presences)

	return result, nil
}

// GetMerchantLegalReference requires the exact configured contracting subject.
func (c *Client) GetMerchantLegalReference(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	subjectID model.ExternalSubjectID,
) (merchant.LegalReference, error) {
	if merchantID.IsZero() || subjectID.IsZero() {
		return merchant.LegalReference{}, merchant.ErrInvalidRequest
	}

	if err := ctx.Err(); err != nil {
		return merchant.LegalReference{}, err
	}

	record, ok := c.merchants[merchantID]
	if !ok {
		return merchant.LegalReference{}, merchant.ErrReferenceNotFound
	}

	if record.reference.ContractingSubjectID != subjectID {
		return merchant.LegalReference{}, merchant.ErrContractingSubjectMismatch
	}

	if record.legal == nil {
		return merchant.LegalReference{}, merchant.ErrLegalDataNotVerified
	}

	result := *record.legal
	result.ValidUntil = cloneOptional(result.ValidUntil)
	result.LegalAddress = cloneOptional(result.LegalAddress)
	result.PostalCode = cloneOptional(result.PostalCode)
	result.Individual = cloneOptional(result.Individual)
	result.Company = cloneOptional(result.Company)
	if result.Company != nil {
		result.Company.RegistrationNumber = cloneOptional(result.Company.RegistrationNumber)
	}

	return result, nil
}

func cloneOptional[T any](value *T) *T {
	if value == nil {
		return nil
	}

	copy := *value

	return &copy
}

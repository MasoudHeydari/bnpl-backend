package noop

import (
	"context"

	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// LegalReferenceClient cannot attest any legal evidence when disabled.
type LegalReferenceClient struct{}

// NewLegalReferenceClient returns a fail-closed legal reference.
func NewLegalReferenceClient() *LegalReferenceClient { return &LegalReferenceClient{} }

// GetMerchantLegalReference fails closed in development without a provider.
func (*LegalReferenceClient) GetMerchantLegalReference(
	context.Context,
	model.ExternalMerchantID,
	model.ExternalSubjectID,
) (merchant.LegalReference, error) {
	return merchant.LegalReference{}, merchant.ErrDependencyUnavailable
}

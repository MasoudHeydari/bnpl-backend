package customer

import (
	"context"
	"errors"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ErrInvalidSubjectReference identifies a malformed successful provider reply.
var ErrInvalidSubjectReference = errors.New("invalid customer subject reference response")

// SubjectResolver is the Customer Reference Service boundary for authenticated credit and Payment Link origination.
// Implementations perform network I/O and must be called outside database transactions.
type SubjectResolver interface {
	// ResolveBySubject reads the existing Customer for the authenticated Identity
	// subject. The Customer team owns and guarantees the identity evidence:
	//
	//   - On every call Customer obtains current evidence from Identity, not
	//     from a stale Customer profile or from the subject's mobile.
	//   - A returned national code is verified for exactly the requested subject
	//     and present only while verification is valid and the subject has an
	//     active link to the natural person.
	//   - After revocation Customer does not return the former national code.
	//   - Independently verified subjects linked to the same person receive the
	//     same national code, even when their Customer IDs differ.
	//
	// BNPL trusts Customer for this evidence and does not call Identity directly
	// to reverify the code in this flow. An absent code is not a mismatch and
	// cannot authorize credit. Local Fake tests are not proof of provider behavior.
	ResolveBySubject(ctx context.Context, input ResolveBySubjectInput) (ResolveBySubjectOutput, error)
}

// ResolveBySubjectInput identifies the subject from the trusted authentication context.
type ResolveBySubjectInput struct {
	SubjectID model.ExternalSubjectID
}

// ResolveBySubjectOutput is the Customer account identity and current evidence.
type ResolveBySubjectOutput struct {
	ExternalCustomerID model.ExternalCustomerID
	Status             Status

	// NationalCode is sensitive verified evidence. Nil means absent; it is not
	// equivalent to a present but empty value. Never log or expose it to clients.
	NationalCode *string
}

// ReferenceResolver is the configured customer adapter used for credit and checkout.
type ReferenceResolver interface {
	Resolver
	SubjectResolver
}

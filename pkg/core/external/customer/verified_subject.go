package customer

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ErrVerifiedEvidenceRequired denotes a deterministic rejection before a
// new checkout commitment. It never indicates a payment outcome.
var ErrVerifiedEvidenceRequired = errors.New("current verified customer evidence is required")

var nationalCodePattern = regexp.MustCompile(`^[0-9]{10}$`)

// VerifiedEvidenceRequired rejects origination without disclosing identity evidence.
func VerifiedEvidenceRequired() error {
	return cerr.NewPublic(
		cerr.CodeForbidden,
		"error.customer_reference_not_active",
		ErrVerifiedEvidenceRequired,
		cerr.Details{},
	)
}

// ResolveVerifiedSubject obtains the current Customer binding for a new
// commitment. Invoke it outside transactions, never for financial recovery.
func ResolveVerifiedSubject(ctx context.Context, resolver SubjectResolver, subject model.ExternalSubjectID) (ResolveBySubjectOutput, error) {
	const op = "customer.ResolveVerifiedSubject"

	out, err := resolver.ResolveBySubject(ctx, ResolveBySubjectInput{SubjectID: subject})
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return ResolveBySubjectOutput{}, VerifiedEvidenceRequired()
	}

	if err != nil {
		return ResolveBySubjectOutput{}, fmt.Errorf("%s: lookup: %w", op, err)
	}

	if out.ExternalCustomerID.IsZero() || (out.Status != ActiveStatus && out.Status != SuspendedStatus) ||
		(out.NationalCode != nil && (out.Status != ActiveStatus || !nationalCodePattern.MatchString(*out.NationalCode))) {
		return ResolveBySubjectOutput{}, cerr.InternalError(fmt.Errorf("%s: %w", op, ErrInvalidSubjectReference))
	}

	if out.Status != ActiveStatus || out.NationalCode == nil {
		return ResolveBySubjectOutput{}, VerifiedEvidenceRequired()
	}

	return out, nil
}

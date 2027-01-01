package agreementuc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/objectstorage"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ArtifactStatus identifies the observable state of an exact known agreement.
type ArtifactStatus string

const (
	ArtifactUnreserved       ArtifactStatus = "unreserved"
	ArtifactReservedMissing  ArtifactStatus = "reserved_pdf_missing"
	ArtifactReservedVerified ArtifactStatus = "reserved_pdf_verified"
	ArtifactIssuedMissing    ArtifactStatus = "issued_pdf_missing"
	ArtifactIssuedVerified   ArtifactStatus = "issued_pdf_verified"
	ArtifactHashMismatch     ArtifactStatus = "artifact_hash_mismatch"
	ArtifactInconsistent     ArtifactStatus = "artifact_inconsistent"
)

// ArtifactInspection carries no PDF, storage path, or legal party data.
type ArtifactInspection struct {
	Status           ArtifactStatus
	OlderReservation bool
}

// InspectArtifact checks an exact agreement ID already authorized by the
// caller. olderThan is an operational observation cutoff, not an expiry or a
// permission to change state. Inspection neither renders nor repairs data.
func (uc *UseCase) InspectArtifact(
	ctx context.Context,
	id model.AgreementID,
	olderThan time.Time,
) (ArtifactInspection, error) {
	const op = "agreementuc.UseCase.InspectArtifact"

	if id.IsZero() {
		return ArtifactInspection{}, cerr.InvalidArgument(fmt.Errorf("%s: agreement id is required", op))
	}

	var g generation
	var inconsistent bool
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		q := uc.agreements.Conn(conn)
		var err error
		g.draft, err = q.GetByID(ctx, id)
		if err != nil {
			return fmt.Errorf("%s: read agreement: %w", op, err)
		}
		if g.draft.Status != model.DraftAgreementStatus || g.draft.GenerationFingerprint == "" ||
			g.draft.DocumentStorageKey != "" || g.draft.DocumentSHA256 != "" {
			return nil
		}

		g.template, err = q.GetTemplateByID(ctx, g.draft.TemplateID)
		if err != nil {
			return fmt.Errorf("%s: read exact template: %w", op, err)
		}
		g.version, err = q.GetTemplateVersion(ctx, g.draft.TemplateID, g.draft.TemplateVersion)
		if err != nil {
			return fmt.Errorf("%s: read exact template version: %w", op, err)
		}
		inconsistent = !g.version.IsPublished() || g.template.AgreementType != g.draft.AgreementType
		return nil
	})
	if err != nil {
		return ArtifactInspection{}, err
	}

	hasKey := g.draft.DocumentStorageKey != ""
	hasDigest := g.draft.DocumentSHA256 != ""
	if inconsistent || hasKey != hasDigest ||
		(hasKey && g.draft.Status == model.DraftAgreementStatus) {
		return ArtifactInspection{Status: ArtifactInconsistent}, nil
	}
	if hasKey {
		_, err := uc.readIssuedDocument(ctx, op, g.draft)
		switch {
		case err == nil:
			return ArtifactInspection{Status: ArtifactIssuedVerified}, nil
		case errors.Is(err, objectstorage.ErrNotFound):
			return ArtifactInspection{Status: ArtifactIssuedMissing}, nil
		case errors.Is(err, errAgreementDocumentDigestMismatch):
			return ArtifactInspection{Status: ArtifactHashMismatch}, nil
		case cerr.IsCode(err, cerr.CodeInternalError):
			return ArtifactInspection{Status: ArtifactInconsistent}, nil
		default:
			return ArtifactInspection{}, err
		}
	}
	if g.draft.Status != model.DraftAgreementStatus {
		return ArtifactInspection{Status: ArtifactInconsistent}, nil
	}
	if g.draft.GenerationFingerprint == "" {
		return ArtifactInspection{Status: ArtifactUnreserved}, nil
	}

	result := ArtifactInspection{
		OlderReservation: !olderThan.IsZero() && g.draft.CreatedAt.Before(olderThan),
	}
	digest, err := generationSnapshotDigest(g)
	if err != nil {
		result.Status = ArtifactInconsistent
		return result, nil
	}

	_, err = uc.readReservedArtifact(ctx, "agreements/"+id.String()+"/issued.pdf", digest)
	switch {
	case err == nil:
		result.Status = ArtifactReservedVerified
	case errors.Is(err, objectstorage.ErrNotFound):
		result.Status = ArtifactReservedMissing
	case errors.Is(err, errAgreementDocumentDigestMismatch):
		result.Status = ArtifactHashMismatch
	case cerr.IsCode(err, cerr.CodeInternalError):
		result.Status = ArtifactInconsistent
	default:
		return ArtifactInspection{}, err
	}
	return result, nil
}

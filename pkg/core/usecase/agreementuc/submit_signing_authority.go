package agreementuc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/objectstorage"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// SubmitAuthorityInput identifies a proposed immutable signing grant and its evidence.
type SubmitAuthorityInput struct {
	CommandID         uuid.UUID
	Signer            model.SubjectID
	PartyType         model.AgreementPartyType
	PartyID           uuid.UUID
	Title             string
	Scope             model.SigningScope
	ValidFrom         time.Time
	ValidTo           *time.Time
	EvidenceSource    string
	EvidenceReference string
	EvidenceDocument  []byte
	SupersedesID      *model.SigningAuthorityID
}

// SubmitSigningAuthority freezes a complete version in pending review. Storage
// remains private. Uploads use content addressing so retries never overwrite evidence.
func (uc *UseCase) SubmitSigningAuthority(ctx context.Context, in SubmitAuthorityInput) (model.SigningAuthority, error) {
	const op = "agreementuc.UseCase.SubmitSigningAuthority"

	actor, err := authorityAdmin(ctx, permission.SigningAuthoritiesManageAny)
	if err != nil {
		return model.SigningAuthority{}, err
	}

	if in.CommandID == uuid.Nil || in.Signer.IsZero() || in.PartyID == uuid.Nil {
		return model.SigningAuthority{}, cerr.InvalidArgument(fmt.Errorf("command, signer and party are required"))
	}

	if err := in.Scope.Validate(in.PartyType); err != nil {
		return model.SigningAuthority{}, cerr.InvalidArgument(err)
	}

	in.EvidenceReference = strings.TrimSpace(in.EvidenceReference)
	in.EvidenceSource = strings.TrimSpace(in.EvidenceSource)
	if in.EvidenceReference == "" || len(in.EvidenceSource) == 0 || len(in.EvidenceSource) > 128 ||
		len(in.EvidenceDocument) > MaxSigningAuthorityEvidenceBytes ||
		!bytes.HasPrefix(in.EvidenceDocument, []byte("%PDF-")) {
		return model.SigningAuthority{}, cerr.InvalidArgument(fmt.Errorf("source, reference and bounded PDF evidence are required"))
	}

	raw, err := json.Marshal(in.Scope)
	if err != nil {
		return model.SigningAuthority{}, err
	}

	// Use only server-derived digest for storage and command identity.
	sum := sha256.Sum256(in.EvidenceDocument)
	digest := hex.EncodeToString(sum[:])
	key := model.SigningAuthorityEvidenceKey(digest)
	document := in.EvidenceDocument
	in.EvidenceDocument = nil
	draft := model.SigningAuthority{
		SubjectID:          in.Signer,
		PartyType:          in.PartyType,
		PartyID:            in.PartyID,
		Title:              in.Title,
		Scope:              raw,
		ValidFrom:          in.ValidFrom,
		ValidTo:            in.ValidTo,
		EvidenceReference:  in.EvidenceReference,
		EvidenceSource:     in.EvidenceSource,
		EvidenceSHA256:     digest,
		EvidenceStorageKey: key,
		SubmittedBy:        &actor.Subject,
		SupersedesID:       in.SupersedesID,
		Status:             model.PendingReviewSigningAuthorityStatus,
	}
	if err := draft.Validate(); err != nil {
		return model.SigningAuthority{}, cerr.InvalidArgument(err)
	}

	intent := struct {
		Actor  authorityAdminIdentity
		Input  SubmitAuthorityInput
		SHA256 string
	}{actor, in, digest}
	const operation = "signing_authority.submit.v1"
	if prior, found, err := commandreceipt.Read[model.SigningAuthority](
		ctx,
		uc.pool,
		uc.commandReceipts,
		in.CommandID,
		operation,
		intent,
	); err != nil || found {
		return prior, err
	}

	if _, err := uc.store.PutIfAbsent(
		ctx,
		key,
		bytes.NewReader(document),
		int64(len(document)),
		objectstorage.PutOptions{
			ContentType: pdfContentType, Metadata: map[string]string{"sha256": digest},
		},
	); err != nil && !errors.Is(err, objectstorage.ErrExists) {
		return model.SigningAuthority{}, cerr.ServiceUnavailable(fmt.Errorf("%s: store supporting document: %w", op, err))
	}

	if _, err := uc.readAuthorityEvidence(ctx, draft); err != nil {
		return model.SigningAuthority{}, err
	}

	out, _, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		in.CommandID,
		operation,
		intent,
		func(ctx context.Context, tx repo.Tx) (model.SigningAuthority, error) {
			q := uc.signingAuthorities.Tx(tx)
			if in.SupersedesID != nil {
				previous, err := q.LockByID(ctx, *in.SupersedesID)
				if err != nil {
					return model.SigningAuthority{}, err
				}

				if previous.SubjectID != in.Signer || !previous.CoversParty(in.PartyType, in.PartyID) ||
					previous.Status == model.PendingReviewSigningAuthorityStatus {
					return model.SigningAuthority{}, cerr.Conflict(fmt.Errorf("predecessor authority is not eligible for replacement"))
				}
			}

			now := uc.clock.Now().UTC()
			if in.ValidTo != nil && !now.Before(*in.ValidTo) {
				return model.SigningAuthority{}, cerr.Conflict(fmt.Errorf("authority has already expired"))
			}

			return q.Create(ctx, repo.CreateSigningAuthorityParams{
				SubjectID:          in.Signer,
				PartyType:          in.PartyType,
				PartyID:            in.PartyID,
				Title:              in.Title,
				Scope:              raw,
				EvidenceReference:  in.EvidenceReference,
				EvidenceStorageKey: key,
				EvidenceSHA256:     digest,
				EvidenceSource:     in.EvidenceSource,
				SubmittedBy:        &actor.Subject,
				SupersedesID:       in.SupersedesID,
				ValidFrom:          in.ValidFrom,
				ValidTo:            in.ValidTo,
				CreatedAt:          now,
			})
		},
	)
	return out, err
}

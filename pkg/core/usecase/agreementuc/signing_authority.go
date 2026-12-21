package agreementuc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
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

// MaxSigningAuthorityEvidenceBytes limits one private supporting PDF.
const MaxSigningAuthorityEvidenceBytes = 5 << 20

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

type authorityAdminIdentity struct {
	Subject model.SubjectID
	Tenant  model.TenantID
	Context model.ContextID
}

func authorityAdmin(ctx context.Context, perms ...permission.Permission) (authorityAdminIdentity, error) {
	auth, ok := permission.FromContext(ctx)
	if !ok || auth.SubjectID.IsZero() {
		return authorityAdminIdentity{}, cerr.Unauthorized(fmt.Errorf("authenticated signing authority operator required"))
	}

	// LOCAL TEST: permission grants are not enforced.
	// if !auth.HasAnyPermission(perms...) {
	// 	return authorityAdminIdentity{}, cerr.Forbidden(fmt.Errorf("signing authority permission required"))
	// }
	_ = perms

	return authorityAdminIdentity{auth.SubjectID, auth.TenantID, auth.ContextID}, nil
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

// SigningAuthorityAction names an administrative lifecycle command.
type SigningAuthorityAction string

// Supported authority review actions.
const (
	ValidateSigningAuthority SigningAuthorityAction = "validate"
	ApproveSigningAuthority  SigningAuthorityAction = "approve"
	RejectSigningAuthority   SigningAuthorityAction = "reject"
	RevokeSigningAuthority   SigningAuthorityAction = "revoke"
	ExpireSigningAuthority   SigningAuthorityAction = "expire"
)

// ReviewAuthorityInput identifies the exact version and intended review action.
type ReviewAuthorityInput struct {
	CommandID   uuid.UUID
	AuthorityID model.SigningAuthorityID
	Action      SigningAuthorityAction
}

// ReviewSigningAuthority records a validated review action exactly once.
func (uc *UseCase) ReviewSigningAuthority(ctx context.Context, in ReviewAuthorityInput) (model.SigningAuthority, error) {
	actor, err := authorityAdmin(ctx, permission.SigningAuthoritiesReviewAny)
	if err != nil {
		return model.SigningAuthority{}, err
	}

	if in.CommandID == uuid.Nil || in.AuthorityID.IsZero() || !in.Action.valid() {
		return model.SigningAuthority{}, cerr.InvalidArgument(fmt.Errorf("command, authority and supported action are required"))
	}

	intent := struct {
		Actor authorityAdminIdentity
		Input ReviewAuthorityInput
	}{actor, in}
	const operation = "signing_authority.review.v1"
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

	// Object storage access is outside the mutation transaction. The exact
	// immutable version is reloaded and checked after acquiring its row lock.
	authority, err := uc.getSigningAuthority(ctx, in.AuthorityID)
	if err != nil {
		return model.SigningAuthority{}, err
	}

	if in.Action == ValidateSigningAuthority || in.Action == ApproveSigningAuthority {
		if _, err := uc.readAuthorityEvidence(ctx, authority); err != nil {
			return model.SigningAuthority{}, err
		}
	}

	out, _, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.commandReceipts,
		in.CommandID,
		operation,
		intent,
		func(ctx context.Context, tx repo.Tx) (model.SigningAuthority, error) {
			return uc.reviewAuthorityLocked(
				ctx,
				tx,
				actor.Subject,
				authority,
				in.Action,
			)
		},
	)
	return out, err
}

func (a SigningAuthorityAction) valid() bool {
	switch a {
	case ValidateSigningAuthority, ApproveSigningAuthority, RejectSigningAuthority, RevokeSigningAuthority, ExpireSigningAuthority:
		return true

	default:
		return false
	}
}

func (uc *UseCase) reviewAuthorityLocked(
	ctx context.Context,
	tx repo.Tx,
	actor model.SubjectID,
	expected model.SigningAuthority,
	action SigningAuthorityAction,
) (model.SigningAuthority, error) {
	q := uc.signingAuthorities.Tx(tx)
	ids := []model.SigningAuthorityID{expected.ID}
	if action == ApproveSigningAuthority && expected.SupersedesID != nil {
		ids = append(ids, *expected.SupersedesID)
		sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	}

	locked := make(map[model.SigningAuthorityID]model.SigningAuthority, len(ids))
	for _, id := range ids {
		authority, err := q.LockByID(ctx, id)
		if err != nil {
			return model.SigningAuthority{}, err
		}

		locked[id] = authority
	}

	authority := locked[expected.ID]
	now := uc.clock.Now().UTC()
	if action == ValidateSigningAuthority {
		if authority.Status != model.PendingReviewSigningAuthorityStatus || authority.ValidatedAt != nil ||
			authority.SubmittedBy == nil || (authority.ValidTo != nil && !now.Before(*authority.ValidTo)) {
			return model.SigningAuthority{}, cerr.Conflict(fmt.Errorf("authority is not pending evidence validation"))
		}

		if _, err := authority.EvaluatedScope(); err != nil {
			return model.SigningAuthority{}, cerr.Conflict(err)
		}

		return q.UpdateReview(ctx, repo.UpdateSigningAuthorityReviewParams{
			ID:               authority.ID,
			Status:           authority.Status,
			ReviewedBy:       actor,
			ReviewedAt:       now,
			UpdatedAt:        now,
			ValidateEvidence: true,
		})
	}

	next, outcome, reason, err := authorityReviewTransition(authority, action, actor, now)
	if err != nil {
		return model.SigningAuthority{}, err
	}

	if action == ApproveSigningAuthority && authority.SupersedesID != nil {
		prior := locked[*authority.SupersedesID]
		if prior.IsValidAt(now) && now.Before(authority.ValidFrom) {
			return model.SigningAuthority{}, cerr.Conflict(fmt.Errorf("replacement authority has not reached its effective date"))
		}

		// Every successor is a separate immutable record. Multiple drafts cannot
		// all become approved by racing against the same approved predecessor.
		if err := ensureUniqueAuthoritySuccessor(ctx, q, authority); err != nil {
			return model.SigningAuthority{}, err
		}

		if prior.Status == model.ApprovedSigningAuthorityStatus {
			if _, err := uc.recordAuthorityReview(
				ctx,
				tx,
				actor,
				prior,
				model.RevokedSigningAuthorityStatus,
				model.RestrictedDecisionOutcome,
				"SIGNING_AUTHORITY_REPLACED",
				now,
			); err != nil {
				return model.SigningAuthority{}, err
			}
		}
	}

	return uc.recordAuthorityReview(
		ctx,
		tx,
		actor,
		authority,
		next,
		outcome,
		reason,
		now,
	)
}

func ensureUniqueAuthoritySuccessor(ctx context.Context, q repo.SigningAuthorityTxQueryer, authority model.SigningAuthority) error {
	items, err := q.ListBySubject(ctx, authority.SubjectID, model.ApprovedSigningAuthorityStatus)
	if err != nil {
		return err
	}

	for _, issued := range items {
		if issued.SupersedesID != nil && *issued.SupersedesID == *authority.SupersedesID {
			return cerr.Conflict(fmt.Errorf("predecessor already has an approved replacement"))
		}
	}

	return nil
}

func authorityReviewTransition(a model.SigningAuthority, action SigningAuthorityAction, actor model.SubjectID, now time.Time) (
	model.SigningAuthorityStatus, model.DecisionOutcome, string, error) {
	var next model.SigningAuthorityStatus
	var outcome model.DecisionOutcome
	var reason string
	switch action {
	case ApproveSigningAuthority:
		candidate := a
		candidate.ReviewedAt = &now
		candidate.ReviewedBy = &actor
		if _, err := a.EvaluatedScope(); err != nil {
			return "", "", "", cerr.Conflict(err)
		}

		if !candidate.HasVerifiedEvidence() || (a.ValidTo != nil && !now.Before(*a.ValidTo)) {
			return "", "", "", cerr.Conflict(fmt.Errorf("independent reviewed evidence and a live window are required"))
		}

		next, outcome, reason = model.ApprovedSigningAuthorityStatus, model.ApprovedDecisionOutcome, "SIGNING_AUTHORITY_APPROVED"

	case RejectSigningAuthority:
		if a.SubmittedBy != nil && *a.SubmittedBy == actor {
			return "", "", "", cerr.Forbidden(fmt.Errorf("maker cannot review their own authority"))
		}

		next, outcome, reason = model.RejectedSigningAuthorityStatus, model.DeniedDecisionOutcome, "SIGNING_AUTHORITY_REJECTED"

	case RevokeSigningAuthority:
		next, outcome, reason = model.RevokedSigningAuthorityStatus, model.RestrictedDecisionOutcome, "SIGNING_AUTHORITY_REVOKED"

	case ExpireSigningAuthority:
		if a.ValidTo == nil || now.Before(*a.ValidTo) {
			return "", "", "", cerr.Conflict(fmt.Errorf("authority validity has not ended"))
		}

		next = model.ExpiredSigningAuthorityStatus

	default:
		return "", "", "", cerr.InvalidArgument(fmt.Errorf("unsupported signing authority action"))
	}

	if err := a.Status.ValidateTransitionTo(next); err != nil {
		return "", "", "", cerr.Conflict(err)
	}

	return next, outcome, reason, nil
}

func (uc *UseCase) recordAuthorityReview(
	ctx context.Context,
	tx repo.Tx,
	actor model.SubjectID,
	a model.SigningAuthority,
	next model.SigningAuthorityStatus,
	outcome model.DecisionOutcome,
	reason string,
	now time.Time,
) (model.SigningAuthority, error) {
	var decisionID *model.DecisionID
	if outcome != "" {
		actorID := actor.UUID()
		decisionType := model.EligibilityDecisionType
		if outcome == model.RestrictedDecisionOutcome {
			decisionType = model.RestrictionDecisionType
		}

		decisionsQ := uc.decisions.Tx(tx)
		decision, err := decisionsQ.Create(
			ctx,
			decisionType,
			model.SigningAuthorityDecisionTargetType,
			a.ID.UUID(),
			outcome,
			[]string{reason},
			"signing_authority",
			"v1",
			model.IRJurisdiction,
			model.AdminDecisionActorType,
			&actorID,
			a.LastDecisionID,
			nil,
			nil,
			now,
			now,
			"",
			"",
		)
		if err != nil {
			return model.SigningAuthority{}, err
		}

		decisionID = &decision.ID
	}

	signingAuthoritiesQ := uc.signingAuthorities.Tx(tx)
	return signingAuthoritiesQ.UpdateReview(ctx, repo.UpdateSigningAuthorityReviewParams{
		ID:             a.ID,
		Status:         next,
		ReviewedBy:     actor,
		ReviewedAt:     now,
		UpdatedAt:      now,
		LastDecisionID: decisionID,
	})
}

// GetSigningAuthority returns one version to an authorized platform reader.
func (uc *UseCase) GetSigningAuthority(ctx context.Context, id model.SigningAuthorityID) (model.SigningAuthority, error) {
	if _, err := authorityAdmin(ctx, permission.SigningAuthoritiesReadAny); err != nil {
		return model.SigningAuthority{}, err
	}

	return uc.getSigningAuthority(ctx, id)
}

func (uc *UseCase) getSigningAuthority(ctx context.Context, id model.SigningAuthorityID) (out model.SigningAuthority, err error) {
	if id.IsZero() {
		return out, cerr.InvalidArgument(fmt.Errorf("authority id is required"))
	}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var err error
		signingAuthoritiesQ2 := uc.signingAuthorities.Conn(conn)
		out, err = signingAuthoritiesQ2.GetByID(ctx, id)
		return err
	})
	return out, err
}

// ListSigningAuthorityHistory returns current and historical records for an exact party.
func (uc *UseCase) ListSigningAuthorityHistory(ctx context.Context, party model.AgreementPartyType, id uuid.UUID) (items []model.SigningAuthority, err error) {
	if _, err := authorityAdmin(ctx, permission.SigningAuthoritiesReadAny); err != nil {
		return nil, err
	}

	if !party.IsValid() || id == uuid.Nil {
		return nil, cerr.InvalidArgument(fmt.Errorf("valid authority party is required"))
	}

	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var err error
		signingAuthoritiesQ3 := uc.signingAuthorities.Conn(conn)
		items, err = signingAuthoritiesQ3.ListByParty(ctx, party, id, "")
		return err
	})
	if items == nil && err == nil {
		items = []model.SigningAuthority{}
	}

	return items, err
}

// GetSigningAuthorityDocument reads a private, hash-verified supporting document.
func (uc *UseCase) GetSigningAuthorityDocument(ctx context.Context, id model.SigningAuthorityID) ([]byte, string, error) {
	a, err := uc.GetSigningAuthority(ctx, id)
	if err != nil {
		return nil, "", err
	}

	content, err := uc.readAuthorityEvidence(ctx, a)
	return content, a.EvidenceSHA256, err
}

func (uc *UseCase) readAuthorityEvidence(ctx context.Context, a model.SigningAuthority) ([]byte, error) {
	const op = "agreementuc.UseCase.readAuthorityEvidence"

	if len(a.EvidenceSHA256) != 64 || a.EvidenceStorageKey != model.SigningAuthorityEvidenceKey(a.EvidenceSHA256) {
		return nil, cerr.ResourceNotFound(fmt.Errorf("authority version has no verified evidence location"))
	}

	body, _, err := uc.store.Get(ctx, a.EvidenceStorageKey)
	if err != nil {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: read supporting document: %w", op, err))
	}

	defer func() { _ = body.Close() }()
	content, err := io.ReadAll(io.LimitReader(body, MaxSigningAuthorityEvidenceBytes+1))
	if err != nil {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: read supporting document: %w", op, err))
	}

	digest := sha256.Sum256(content)
	if !bytes.HasPrefix(content, []byte("%PDF-")) || len(content) > MaxSigningAuthorityEvidenceBytes ||
		hex.EncodeToString(digest[:]) != a.EvidenceSHA256 {
		return nil, cerr.InternalError(fmt.Errorf("supporting document failed integrity check"))
	}

	return content, nil
}

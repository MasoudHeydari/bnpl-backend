package agreementuc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// MaxSigningAuthorityEvidenceBytes limits one private supporting PDF.
const MaxSigningAuthorityEvidenceBytes = 5 << 20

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

	if !auth.HasAnyPermission(perms...) {
		return authorityAdminIdentity{}, cerr.Forbidden(fmt.Errorf("signing authority permission required"))
	}

	return authorityAdminIdentity{auth.SubjectID, auth.TenantID, auth.ContextID}, nil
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

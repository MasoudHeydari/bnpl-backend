package merchantcommercialtermsuc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

const (
	proposeOperation = "merchant.commercial_terms.propose"
	reviewOperation  = "merchant.commercial_terms.review"
	ruleID           = "merchant_commercial_terms"
	ruleVersion      = "v1"
	proposedReason   = "MERCHANT_COMMERCIAL_TERMS_PROPOSED"
	approvedReason   = "MERCHANT_COMMERCIAL_TERMS_APPROVED"
	rejectedReason   = "MERCHANT_COMMERCIAL_TERMS_REJECTED"
)

type proposal struct {
	MerchantProfileID      model.MerchantProfileID       `json:"merchant_profile_id"`
	AgreementID            model.AgreementID             `json:"agreement_id"`
	FinancingPlanVersionID model.FinancingPlanVersionID  `json:"financing_plan_version_id"`
	Channel                model.PurchaseChannel         `json:"purchase_channel"`
	Terms                  model.MerchantCommercialTerms `json:"terms"`
}

type proposalEvidence struct {
	proposal
	actor
	Qualified qualification `json:"qualification"`
	Reason    string        `json:"reason"`
}

type reviewIntent struct {
	Actor      actor
	ProfileID  model.MerchantProfileID
	ProposalID model.DecisionID
	Approve    bool
	Reason     string
}

// Propose records an immutable pending decision. It does not grant any terms.
func (uc *UseCase) Propose(ctx context.Context, input ProposeInput) (Output, error) {
	const op = "merchantcommercialtermsuc.UseCase.Propose"

	maker, err := requireActor(ctx, input.Auth, permission.MerchantCommercialTermsProposeAny)
	if err != nil {
		return Output{}, err
	}

	intent := proposalEvidence{
		proposal: proposal{
			MerchantProfileID:      input.MerchantProfileID,
			AgreementID:            input.AgreementID,
			FinancingPlanVersionID: input.FinancingPlanVersionID,
			Channel:                input.Channel,
			Terms:                  input.Terms,
		},
		actor:  maker,
		Reason: strings.TrimSpace(input.Reason),
	}
	if input.CommandID == uuid.Nil || !validReason(intent.Reason) {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: command and reason are required", op))
	}

	err = intent.validate()
	if err != nil {
		return Output{}, err
	}

	out, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.receipts,
		input.CommandID,
		proposeOperation,
		intent,
		func(ctx context.Context, tx repo.Tx) (Output, error) {
			now := uc.clock.Now().UTC().Truncate(time.Microsecond)
			profilesQ := uc.profiles.Tx(tx)
			profile, err := profilesQ.LockByID(ctx, intent.MerchantProfileID)
			if err != nil {
				return Output{}, fmt.Errorf("%s: lock merchant profile: %w", op, err)
			}

			evidence := intent
			evidence.Qualified, err = uc.qualify(
				ctx,
				tx,
				profile,
				intent.proposal,
				now,
			)
			if err != nil {
				return Output{}, err
			}

			decision, err := uc.record(
				ctx,
				tx,
				writeDecision{
					profile: profile, actor: maker, at: now, commandID: input.CommandID, operation: proposeOperation,
					code: proposedReason, outcome: model.ConditionalDecisionOutcome, intent: intent, evidence: evidence,
				},
			)
			if err != nil {
				return Output{}, err
			}

			return Output{
				ProposalID: decision.ID, MerchantProfileID: profile.ID, DecisionID: decision.ID, Status: "pending",
			}, nil
		},
	)
	out.Replayed = replayed

	return out, err
}

// Review records the independent checker's decision and provisions approved
// terms in the same transaction. Rejection never changes the profile.
func (uc *UseCase) Review(ctx context.Context, input ReviewInput) (Output, error) {
	const op = "merchantcommercialtermsuc.UseCase.Review"

	checker, err := requireActor(ctx, input.Auth, permission.MerchantCommercialTermsReviewAny)
	if err != nil {
		return Output{}, err
	}

	intent := reviewIntent{
		Actor: checker, ProfileID: input.MerchantProfileID, ProposalID: input.ProposalID,
		Approve: input.Approve, Reason: strings.TrimSpace(input.Reason),
	}
	if input.CommandID == uuid.Nil || intent.ProfileID.IsZero() || intent.ProposalID.IsZero() || !validReason(intent.Reason) {
		return Output{}, cerr.InvalidArgument(fmt.Errorf("%s: command, merchant profile, proposal and reason are required", op))
	}

	out, replayed, err := commandreceipt.RunInPool(
		ctx,
		uc.pool,
		uc.receipts,
		input.CommandID,
		reviewOperation,
		intent,
		func(ctx context.Context, tx repo.Tx) (Output, error) {
			return uc.reviewTx(ctx, tx, input.CommandID, intent)
		},
	)
	out.Replayed = replayed

	return out, err
}

func (uc *UseCase) reviewTx(ctx context.Context, tx repo.Tx, commandID uuid.UUID, intent reviewIntent) (Output, error) {
	const op = "merchantcommercialtermsuc.UseCase.reviewTx"

	profilesQ := uc.profiles.Tx(tx)
	profile, err := profilesQ.LockByID(ctx, intent.ProfileID)
	if err != nil {
		return Output{}, fmt.Errorf("%s: lock merchant profile: %w", op, err)
	}

	decisionsQ := uc.decisions.Tx(tx)
	evidenceQ := uc.evidence.Tx(tx)
	pending, err := readProposal(
		ctx,
		decisionsQ,
		evidenceQ,
		intent,
		profile.ID,
	)
	if err != nil {
		return Output{}, err
	}

	finished, err := decisionsQ.ListByPriorDecisionID(ctx, intent.ProposalID)
	if err != nil {
		return Output{}, fmt.Errorf("%s: check for review: %w", op, err)
	}

	if len(finished) != 0 {
		return Output{}, cerr.Conflict(fmt.Errorf("%s: proposal already reviewed", op))
	}

	now := uc.clock.Now().UTC().Truncate(time.Microsecond)
	status, code, outcome := "rejected", rejectedReason, model.DeniedDecisionOutcome
	checked := pending.Qualified
	if intent.Approve {
		checked, err = uc.qualify(
			ctx,
			tx,
			profile,
			pending.proposal,
			now,
		)
		if err != nil {
			return Output{}, err
		}

		if checked != pending.Qualified {
			return Output{}, cerr.Conflict(fmt.Errorf("%s: qualifying agreement or policy evidence changed", op))
		}

		status, code, outcome = "approved", approvedReason, model.ApprovedDecisionOutcome
	}

	decision, err := uc.record(
		ctx,
		tx,
		writeDecision{
			profile: profile, actor: intent.Actor, at: now, commandID: commandID, operation: reviewOperation,
			code: code, outcome: outcome, prior: &intent.ProposalID, intent: intent,
			evidence: struct {
				proposal
				actor
				ProposalID model.DecisionID `json:"proposal_id"`
				Qualified  qualification    `json:"qualification"`
				Maker      actor            `json:"maker"`
				Reason     string           `json:"reason"`
			}{pending.proposal, intent.Actor, intent.ProposalID, checked, pending.actor, intent.Reason},
		},
	)
	if err != nil {
		return Output{}, err
	}

	if intent.Approve {
		_, err = uc.writer.ProvisionInitialCommercialTerms(
			ctx,
			tx,
			profile.ID,
			decision.ID,
			pending.Terms,
			now,
		)
		if err != nil {
			return Output{}, fmt.Errorf("%s: provision approved commercial terms: %w", op, err)
		}
	}

	return Output{
		ProposalID: intent.ProposalID, MerchantProfileID: profile.ID, DecisionID: decision.ID, Status: status,
	}, nil
}

func readProposal(
	ctx context.Context,
	decisionsQ repo.DecisionQueryer,
	evidenceQ repo.ManagedPolicyReader,
	intent reviewIntent,
	profileID model.MerchantProfileID,
) (proposalEvidence, error) {
	const op = "merchantcommercialtermsuc.readProposal"

	pending, err := decisionsQ.GetByID(ctx, intent.ProposalID)
	if err != nil {
		return proposalEvidence{}, fmt.Errorf("%s: get pending decision: %w", op, err)
	}

	if pending.TargetID != profileID.UUID() ||
		pending.TargetType != model.MerchantProfileDecisionTargetType ||
		pending.Type != model.PolicyGovernanceDecisionType || pending.Outcome != model.ConditionalDecisionOutcome ||
		pending.ActorType != model.AdminDecisionActorType || pending.ActorID == nil || *pending.ActorID == uuid.Nil ||
		pending.PriorDecisionID != nil || pending.PolicyID != ruleID || pending.PolicyVersion != ruleVersion ||
		len(pending.ReasonCodes) != 1 || pending.ReasonCodes[0] != proposedReason {
		return proposalEvidence{}, cerr.ResourceNotFound(fmt.Errorf("%s: proposal not found for merchant profile", op))
	}

	rows, err := evidenceQ.ListDecisionReasons(ctx, pending.ID)
	if err != nil {
		return proposalEvidence{}, fmt.Errorf("%s: read immutable proposal evidence: %w", op, err)
	}

	if len(rows) != 1 || rows[0].Sequence != 1 || rows[0].Code != proposedReason ||
		rows[0].RuleCode != ruleID || rows[0].RuleVersion != ruleVersion || rows[0].Outcome != "passed" {
		return proposalEvidence{}, cerr.Conflict(fmt.Errorf("%s: proposal evidence is unconfirmed", op))
	}

	var evidence proposalEvidence
	err = json.Unmarshal(rows[0].Evidence, &evidence)
	if err != nil {
		return proposalEvidence{}, cerr.Conflict(fmt.Errorf("%s: decode proposal evidence: %w", op, err))
	}

	if evidence.Subject.UUID() != *pending.ActorID || evidence.MerchantProfileID != profileID ||
		evidence.Tenant != intent.Actor.Tenant || evidence.Context != intent.Actor.Context {
		return proposalEvidence{}, cerr.Forbidden(fmt.Errorf("%s: review must use the proposal's platform scope", op))
	}

	if evidence.Subject == intent.Actor.Subject {
		return proposalEvidence{}, cerr.Forbidden(fmt.Errorf("%s: maker cannot review their own proposal", op))
	}

	if err := evidence.validate(); err != nil {
		return proposalEvidence{}, cerr.Conflict(fmt.Errorf("%s: invalid proposal evidence: %w", op, err))
	}

	return evidence, nil
}

type writeDecision struct {
	profile   model.MerchantProfile
	actor     actor
	at        time.Time
	commandID uuid.UUID
	operation string
	code      string
	outcome   model.DecisionOutcome
	prior     *model.DecisionID
	intent    any
	evidence  any
}

func (uc *UseCase) record(ctx context.Context, tx repo.Tx, record writeDecision) (model.Decision, error) {
	const op = "merchantcommercialtermsuc.UseCase.record"

	digest, err := commandreceipt.Fingerprint(record.intent)
	if err != nil {
		return model.Decision{}, fmt.Errorf("%s: fingerprint command: %w", op, err)
	}

	raw, err := json.Marshal(record.evidence)
	if err != nil {
		return model.Decision{}, fmt.Errorf("%s: encode decision evidence: %w", op, err)
	}

	actorID := record.actor.Subject.UUID()
	decisionsQ := uc.decisions.Tx(tx)
	decision, err := decisionsQ.Create(
		ctx,
		model.PolicyGovernanceDecisionType,
		model.MerchantProfileDecisionTargetType,
		record.profile.ID.UUID(),
		record.outcome,
		[]string{record.code},
		ruleID,
		ruleVersion,
		record.profile.Jurisdiction,
		model.AdminDecisionActorType,
		&actorID,
		record.prior,
		nil,
		nil,
		record.at,
		record.at,
		record.operation+":"+record.commandID.String(),
		"sha256:"+digest,
	)
	if err != nil {
		return model.Decision{}, fmt.Errorf("%s: append decision: %w", op, err)
	}

	evidenceQ := uc.evidence.Tx(tx)
	err = evidenceQ.InsertDecisionReason(ctx, model.DecisionReason{
		DecisionID: decision.ID, Sequence: 1, Code: record.code, RuleCode: ruleID,
		RuleVersion: ruleVersion, Outcome: "passed", Evidence: raw, CreatedAt: record.at,
	})
	if err != nil {
		return model.Decision{}, fmt.Errorf("%s: append decision evidence: %w", op, err)
	}

	return decision, nil
}

func validReason(reason string) bool { return len(reason) > 0 && len(reason) <= 512 }

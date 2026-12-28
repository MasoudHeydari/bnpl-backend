package policymanagementuc

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func (uc *UseCase) policy(ctx context.Context, id uuid.UUID) (out model.ManagedPolicy, err error) {
	err = uc.read(ctx, func(ctx context.Context, r repo.ManagedPolicyReader) error {
		out, err = r.GetPolicy(ctx, id)
		return err
	})
	return
}

func (uc *UseCase) read(ctx context.Context, fn func(context.Context, repo.ManagedPolicyReader) error) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		policiesQ := uc.policies.Conn(c)

		return fn(ctx, policiesQ)
	})
}

func (uc *UseCase) record(
	ctx context.Context,
	t repo.Tx,
	q repo.ManagedPolicyTx,
	target model.DecisionTargetType,
	id uuid.UUID,
	policyID string,
	version string,
	actor uuid.UUID,
	code string,
	reason string,
	evidence map[string]any,
	now time.Time,
) error {
	decisionsQ := uc.decisions.Tx(t)
	d, err := decisionsQ.Create(
		ctx,
		model.PolicyGovernanceDecisionType,
		target,
		id,
		model.ApprovedDecisionOutcome,
		[]string{code},
		policyID,
		version,
		model.IRJurisdiction,
		model.AdminDecisionActorType,
		&actor,
		nil,
		nil,
		nil,
		now,
		now,
		"",
		"",
	)
	if err != nil {
		return err
	}

	evidence["reason"] = reason
	raw, err := json.Marshal(evidence)
	if err != nil {
		return err
	}

	return q.InsertDecisionReason(ctx, model.DecisionReason{DecisionID: d.ID, Sequence: 1, Code: code, RuleCode: "policy_governance", RuleVersion: "v1", Outcome: "passed", Evidence: raw, CreatedAt: now})
}

func (uc *UseCase) tx(ctx context.Context, family string, fn func(context.Context, repo.Tx, repo.ManagedPolicyTx) error) error {
	return uc.pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		return c.Tx(ctx, func(ctx context.Context, t repo.Tx) error {
			q := uc.policies.Tx(t)
			if err := q.LockFamily(ctx, family, true); err != nil {
				return err
			}

			return fn(ctx, t, q)
		})
	})
}

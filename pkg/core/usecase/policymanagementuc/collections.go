package policymanagementuc

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	v3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CurrentCollections freezes commercial terms when obligations are originated.
func (r *Runtime) CurrentCollections(ctx context.Context, tx repo.Tx, loc *time.Location) (collections.ManagedPolicy, error) {
	p, _, err := r.CurrentCollectionsWithEvidence(ctx, tx, loc)
	return p, err
}

// CurrentCollectionsWithEvidence returns live terms and the exact assignment that supplied them.
func (r *Runtime) CurrentCollectionsWithEvidence(ctx context.Context, tx repo.Tx, loc *time.Location) (collections.ManagedPolicy, EvidenceInput, error) {
	c, evidence, err := r.selectForEvidence(ctx, tx, v3.FamilyCode, nil)
	if err != nil {
		return nil, EvidenceInput{}, err
	}

	p, err := dynamicpolicy.BuildCandidate[collections.ManagedPolicy](r.registry, c, loc)
	return p, evidence, err
}

// HistoricalCollections resolves the persisted identity, not current assignments.
func (r *Runtime) HistoricalCollections(ctx context.Context, q repo.Queryer, legacy *collections.Registry, id, version string, loc *time.Location) (collections.Policy, error) {
	const op = "policymanagementuc.Runtime.HistoricalCollections"

	if _, err := uuid.Parse(id); err != nil {
		if legacy == nil {
			return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: compiled collections policy %q is not resolvable without an explicit legacy registry", op, id))
		}

		return legacy.Resolve(id, version)
	}

	return r.CollectionsTerms(ctx, q, id, version, loc)
}

// CollectionsTerms loads the exact evaluator recorded on an existing obligation.
func (r *Runtime) CollectionsTerms(ctx context.Context, q repo.Queryer, id, version string, loc *time.Location) (collections.ManagedPolicy, error) {
	ref := policy.Ref{ID: id, Version: version}
	return buildHistoricalEvaluator[collections.ManagedPolicy](
		ctx,
		r,
		q,
		v3.FamilyCode,
		ref,
		loc,
	)
}

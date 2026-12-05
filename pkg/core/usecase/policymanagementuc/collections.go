package policymanagementuc

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections"
	v3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CurrentCollections freezes commercial terms when obligations are originated.
func (r *Runtime) CurrentCollections(ctx context.Context, tx repo.Tx, loc *time.Location) (v3.Policy, error) {
	c, err := r.Resolve(ctx, tx, v3.FamilyCode, nil)
	if err != nil {
		return v3.Policy{}, err
	}
	return v3.NewConfigured(policy.Ref{ID: c.PolicyID, Version: c.Version}, loc, c.Configuration)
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

func (r *Runtime) CollectionsTerms(ctx context.Context, q repo.Queryer, id, version string, loc *time.Location) (v3.Policy, error) {
	ref := policy.Ref{ID: id, Version: version}
	v, err := r.Historical(ctx, q, v3.FamilyCode, ref)
	if err != nil {
		return v3.Policy{}, err
	}
	return v3.NewConfigured(ref, loc, v.Configuration)
}

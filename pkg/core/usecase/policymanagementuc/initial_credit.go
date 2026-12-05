package policymanagementuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CurrentInitialCredit selects the managed initial-credit terms for fresh
// origination only. It holds the family fence until the enclosing transaction
// commits and never falls back to a compiled default: a missing or conflicting
// business configuration fails closed.
func (r *Runtime) CurrentInitialCredit(
	ctx context.Context,
	tx repo.Tx,
	kind model.CreditKind,
	currency model.Currency,
	scope model.CreditAllocationScope,
	owner model.CreditOwnerID,
) (initialcreditlimit.Policy, error) {
	const op = "policymanagementuc.Runtime.CurrentInitialCredit"

	scopes, err := r.OwnerScopes(ctx, tx, owner)
	if err != nil {
		return nil, fmt.Errorf("%s: resolve owner scopes: %w", op, err)
	}

	candidate, err := r.Resolve(
		ctx,
		tx,
		initialcreditlimit.FamilyCode,
		initialcreditlimit.Facts(kind, currency, scope),
		scopes...,
	)
	if err != nil {
		return nil, fmt.Errorf("%s: resolve managed policy: %w", op, err)
	}

	selected, err := initialcreditlimit.NewConfigured(
		policy.Ref{ID: candidate.PolicyID, Version: candidate.Version},
		candidate.Configuration,
	)
	if err != nil {
		return nil, fmt.Errorf("%s: build configured policy: %w", op, err)
	}

	return selected, nil
}

// HistoricalInitialCredit resolves a persisted policy identity independently
// of current assignments. A managed UUID reference is resolved only through the
// shared Runtime history and fails closed on an unregistered evaluator; it never
// falls back to a compiled policy. A non-UUID reference is a legacy compiled
// identity and is resolved only through the explicit legacy registry.
func (r *Runtime) HistoricalInitialCredit(
	ctx context.Context,
	q repo.Queryer,
	legacy *initialcreditlimit.Registry,
	ref policy.Ref,
) (initialcreditlimit.Policy, error) {
	const op = "policymanagementuc.Runtime.HistoricalInitialCredit"

	if _, err := uuid.Parse(ref.ID); err != nil {
		return resolveLegacyInitialCredit(op, legacy, ref)
	}

	version, err := r.Historical(ctx, q, initialcreditlimit.FamilyCode, ref)
	if err != nil {
		return nil, fmt.Errorf("%s: load managed version: %w", op, err)
	}

	selected, err := initialcreditlimit.NewConfigured(ref, version.Configuration)
	if err != nil {
		return nil, fmt.Errorf("%s: build configured policy: %w", op, err)
	}

	return selected, nil
}

// ReadInitialCredit is for callers outside any database connection or
// transaction. In transaction-scoped code use HistoricalInitialCredit with the
// existing scope. A legacy (non-UUID) reference never acquires a connection.
func (r *Runtime) ReadInitialCredit(
	ctx context.Context,
	pool repo.Pool,
	legacy *initialcreditlimit.Registry,
	ref policy.Ref,
) (initialcreditlimit.Policy, error) {
	const op = "policymanagementuc.Runtime.ReadInitialCredit"

	if _, err := uuid.Parse(ref.ID); err != nil {
		return resolveLegacyInitialCredit(op, legacy, ref)
	}

	var selected initialcreditlimit.Policy

	err := pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var err error

		selected, err = r.HistoricalInitialCredit(ctx, conn, legacy, ref)

		return err
	})
	if err != nil {
		return nil, fmt.Errorf("%s: read historical policy: %w", op, err)
	}

	return selected, nil
}

// resolveLegacyInitialCredit resolves a compiled identity only through an
// explicitly supplied registry. A missing registry is an error, never a silent
// fallback.
func resolveLegacyInitialCredit(
	op string,
	legacy *initialcreditlimit.Registry,
	ref policy.Ref,
) (initialcreditlimit.Policy, error) {
	if legacy == nil {
		return nil, fmt.Errorf("%s: legacy initial credit registry is required for compiled policy %s", op, ref)
	}

	selected, err := legacy.Resolve(ref)
	if err != nil {
		return nil, fmt.Errorf("%s: resolve legacy policy: %w", op, err)
	}

	return selected, nil
}

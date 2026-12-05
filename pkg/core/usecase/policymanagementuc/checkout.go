package policymanagementuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	configured "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// CurrentCheckout is used only for fresh origination. Compiled policies are
// never a fallback for a missing business configuration in production wiring.
func (r *Runtime) CurrentCheckout(ctx context.Context, tx repo.Tx, kind model.CreditKind, currency model.Currency, amount uint64, owner model.CreditOwnerID, merchant model.MerchantProfileID) (checkout.Policy, error) {
	scopes, err := r.OwnerScopes(ctx, tx, owner)
	if err != nil {
		return nil, err
	}
	if !merchant.IsZero() {
		scopes = append(scopes, dynamicpolicy.Scope{Type: "merchant_profile", ID: merchant.String()})
	}
	c, err := r.Resolve(ctx, tx, configured.FamilyCode, configured.Facts(kind, currency, amount), scopes...)
	if err != nil {
		return nil, err
	}
	p, err := configured.New(policy.Ref{ID: c.PolicyID, Version: c.Version}, c.Configuration)
	if err != nil {
		return nil, err
	}
	if model.EffectiveCreditKind(p.Terms().CreditKind) != model.EffectiveCreditKind(kind) {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("checkout policy selected for wrong credit kind"))
	}
	return p, nil
}

// HistoricalCheckout keeps historical references independent of active
// assignment selection. A managed UUID is always resolved by exact version
// through the Runtime and never falls back to a compiled default. A non-UUID
// reference is a compiled identity and is resolved only through the explicitly
// injected legacy registry; a nil registry is an error, not a silent default.
func (r *Runtime) HistoricalCheckout(ctx context.Context, q repo.Queryer, legacy *checkout.Registry, ref policy.Ref) (checkout.Policy, error) {
	const op = "policymanagementuc.Runtime.HistoricalCheckout"

	if _, err := uuid.Parse(ref.ID); err != nil {
		return resolveLegacyCheckout(op, legacy, ref)
	}

	v, err := r.Historical(ctx, q, configured.FamilyCode, ref)
	if err != nil {
		return nil, err
	}

	return configured.New(ref, v.Configuration)
}

// ReadCheckout is for callers outside any database connection or transaction.
// In transaction-scoped code use HistoricalCheckout with the existing scope.
func (r *Runtime) ReadCheckout(ctx context.Context, pool repo.Pool, legacy *checkout.Registry, ref policy.Ref) (p checkout.Policy, err error) {
	const op = "policymanagementuc.Runtime.ReadCheckout"

	if _, e := uuid.Parse(ref.ID); e != nil {
		return resolveLegacyCheckout(op, legacy, ref)
	}

	err = pool.Conn(ctx, func(ctx context.Context, c repo.Conn) error {
		p, err = r.HistoricalCheckout(ctx, c, legacy, ref)
		return err
	})

	return
}

func resolveLegacyCheckout(op string, legacy *checkout.Registry, ref policy.Ref) (checkout.Policy, error) {
	if legacy == nil {
		return nil, cerr.ServiceUnavailable(fmt.Errorf("%s: compiled checkout policy %q is not resolvable without an explicit legacy registry", op, ref.ID))
	}

	return legacy.Resolve(ref)
}

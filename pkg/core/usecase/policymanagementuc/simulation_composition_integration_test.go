//go:build integration

package policymanagementuc_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	reminderv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/repaymentreminder/v1"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

func TestPostgreSQLPolicyMaker_CompositionRuntimeSimulationAndReorder(t *testing.T) {
	for _, strategy := range []dynamicpolicy.Composition{dynamicpolicy.CompositionFirstMatch, dynamicpolicy.CompositionCollectMatches, dynamicpolicy.CompositionDenyOverrides} {
		t.Run(string(strategy), func(t *testing.T) {
			f := newPolicyFixture(t)
			family := reminderv1.Family()
			family.Scopes = []string{"global", "credit_owner"}
			family.ScopePrecedence = []string{"credit_owner", "global"}
			family.Composition = strategy
			family.ClassifyEffect = func(raw json.RawMessage) (dynamicpolicy.Effect, error) {
				c, err := reminderv1.DecodeConfiguration(raw)
				if c.PreDueHour == 8 {
					return dynamicpolicy.EffectDeny, err
				}

				return dynamicpolicy.EffectAllow, err
			}
			reg, err := dynamicpolicy.NewRegistry(family)
			require.NoError(t, err)
			f.uc, err = policymanagementuc.New(
				f.pool,
				f.store,
				decisionrp.New(),
				f.clock,
				reg,
			)
			require.NoError(t, err)
			f.runtime, err = policymanagementuc.NewRuntime(f.store, reg, f.clock)
			require.NoError(t, err)
			owner := f.seedOwner(t)
			_, allow := f.newPublished(t, family.Code, reminderConfig)
			_, deny := f.newPublished(t, family.Code, reminderAltCfg)
			higher := f.mustActivate(
				t,
				allow,
				"credit_owner",
				owner.String(),
				1,
			)
			lower := f.mustActivate(
				t,
				deny,
				"global",
				"*",
				99,
			)
			_, collision := f.activate(
				allow,
				"global",
				"*",
				99,
				uuid.New(),
			)
			if strategy == dynamicpolicy.CompositionCollectMatches {
				require.NoError(t, collision)
			} else {
				require.Error(t, collision)
			}

			_, future := f.newPublished(t, family.Code, reminderThirdCfg)
			futureID := uuid.New()
			_, err = f.uc.Activate(f.ctx, policymanagementuc.AssignmentInput{ID: futureID, Scope: "global", SubjectID: "*", VersionID: future, Priority: 101, ValidFrom: f.clock.Now().Add(time.Hour), Reason: "future fixture"}, uuid.New())
			require.NoError(t, err)

			read := func() dynamicpolicy.Selection {
				var out dynamicpolicy.Selection
				require.NoError(t, f.pool.Conn(f.ctx, func(ctx context.Context, c repo.Conn) error {
					return c.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
						var e error
						out, e = f.runtime.Select(
							ctx,
							tx,
							family.Code,
							nil,
							ownerScope(owner),
						)
						return e
					})
				}))
				return out
			}
			live := read()
			before := f.scalar(t, "SELECT count(*) FROM decisions")
			sim, err := f.uc.SimulateRuntime(f.ctx, family.Code, policymanagementuc.RuntimeSimulationInput{Scopes: []dynamicpolicy.Scope{ownerScope(owner)}})
			require.NoError(t, err)
			require.Equal(t, before, f.scalar(t, "SELECT count(*) FROM decisions"))
			require.Len(t, sim.NotEffective, 1)
			require.Equal(t, futureID.String(), sim.NotEffective[0].AssignmentID)
			require.Len(t, sim.Selected, len(live.Selected))
			for i, item := range live.Selected {
				require.Equal(t, item.AssignmentID, sim.Selected[i].AssignmentID)
			}
			switch strategy {
			case dynamicpolicy.CompositionFirstMatch:
				require.Equal(t, higher.ID.String(), sim.Selected[0].AssignmentID)
				require.Len(t, sim.Shadowed, 1)
				require.JSONEq(t, `{"pre_due_hour":9,"due_today_hour":10,"grace_hour":11}`, string(sim.Output))

			case dynamicpolicy.CompositionCollectMatches:
				require.Len(t, sim.Outputs, 3)
				require.Empty(t, sim.Output)
				require.Empty(t, sim.Shadowed)

			case dynamicpolicy.CompositionDenyOverrides:
				require.True(t, sim.Denied)
				require.Equal(t, lower.ID.String(), sim.Denials[0].AssignmentID)
				require.Empty(t, sim.Outputs)
			}

			bad := policymanagementuc.RuntimeSimulationDraft{Scope: "credit_owner", SubjectID: uuid.NewString(), Priority: 10, Configuration: json.RawMessage(reminderConfig)}
			_, err = f.uc.SimulateRuntime(f.ctx, family.Code, policymanagementuc.RuntimeSimulationInput{Scopes: []dynamicpolicy.Scope{ownerScope(owner)}, Draft: &bad})
			require.ErrorContains(t, err, "draft scope is not applicable")
			bad.SubjectID = owner.String()
			bad.Priority = 100001
			_, err = f.uc.SimulateRuntime(f.ctx, family.Code, policymanagementuc.RuntimeSimulationInput{Scopes: []dynamicpolicy.Scope{ownerScope(owner)}, Draft: &bad})
			require.ErrorContains(t, err, "invalid draft")
			bad.Priority = 1
			sim, err = f.uc.SimulateRuntime(f.ctx, family.Code, policymanagementuc.RuntimeSimulationInput{Scopes: []dynamicpolicy.Scope{ownerScope(owner)}, Draft: &bad})
			require.NoError(t, err)
			if strategy == dynamicpolicy.CompositionFirstMatch {
				require.Len(t, sim.Conflicts, 2)
			}

			require.Equal(t, before, f.scalar(t, "SELECT count(*) FROM decisions"))
			require.Equal(t, live, read())
			replacement := uuid.New()
			_, err = f.uc.Reorder(f.ctx, policymanagementuc.ReorderInput{
				Family: family.Code, Scope: "credit_owner", SubjectID: owner.String(), CommandID: uuid.New(), Reason: "composition test reorder",
				Items: []policymanagementuc.ReorderItem{{AssignmentID: higher.ID, ReplacementID: replacement, Priority: 2}},
			}, uuid.New())
			require.NoError(t, err)
			after := read()
			if strategy == dynamicpolicy.CompositionDenyOverrides {
				require.Equal(t, lower.ID.String(), after.Denying.AssignmentID)
			} else {
				require.Equal(t, replacement.String(), after.Selected[0].AssignmentID)
			}
		})
	}
}

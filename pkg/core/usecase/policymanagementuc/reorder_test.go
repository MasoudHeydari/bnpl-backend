package policymanagementuc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type reorderPool struct{ repo.Pool }

func (reorderPool) Conn(ctx context.Context, fn repo.ConnHandler) error {
	return fn(ctx, reorderConn{})
}

type reorderConn struct{ repo.Conn }

func (reorderConn) Tx(ctx context.Context, fn repo.TxHandler) error { return fn(ctx, reorderTx{}) }

type reorderTx struct{ repo.Tx }

type reorderPolicies struct {
	repo.ManagedPolicy
	store *reorderStore
}

func (p reorderPolicies) Tx(repo.Tx) repo.ManagedPolicyTx { return p.store }

type reorderStore struct {
	*receiptStore
	assignment model.ManagedPolicyAssignment
	closed     int
}

func (s *reorderStore) LockFamily(context.Context, string, bool) error { return nil }

func (s *reorderStore) GetAssignment(context.Context, uuid.UUID) (model.ManagedPolicyAssignment, error) {
	return s.assignment, nil
}

func (s *reorderStore) CloseAssignment(context.Context, uuid.UUID, time.Time, time.Time) error {
	s.closed++

	return nil
}

func (s *reorderStore) HasPriorityConflict(context.Context, model.ManagedPolicyAssignment) (bool, error) {
	return false, nil
}

func (s *reorderStore) CountRuntimeCandidates(context.Context, string, string, string, time.Time) (int, error) {
	return 0, nil
}

func (s *reorderStore) InsertAssignment(context.Context, model.ManagedPolicyAssignment) error {
	return nil
}

func reorderInput(scope, subject string) ReorderInput {
	return ReorderInput{
		CommandID: uuid.New(),
		Family:    initialcreditlimit.FamilyCode,
		Scope:     scope,
		SubjectID: subject,
		Reason:    "rebalance priorities",
		Items: []ReorderItem{{
			AssignmentID:  uuid.New(),
			ReplacementID: uuid.New(),
			Priority:      5,
		}},
	}
}

func newReorderUseCase(t *testing.T, assignment model.ManagedPolicyAssignment) (*UseCase, *reorderStore) {
	t.Helper()

	uc := newSimulationUseCase(t)
	store := &reorderStore{receiptStore: &receiptStore{}, assignment: assignment}
	uc.pool = reorderPool{}
	uc.policies = reorderPolicies{store: store}

	return uc, store
}

func TestReorderRejectsCrossSubjectAssignment(t *testing.T) {
	now := time.Now().Add(-time.Hour)
	uc, store := newReorderUseCase(t, model.ManagedPolicyAssignment{
		Family:    initialcreditlimit.FamilyCode,
		Scope:     "credit_owner",
		SubjectID: uuid.NewString(),
		Priority:  1,
		ValidFrom: now,
	})

	// Defaults to global/*; the stored assignment belongs to a credit owner.
	_, err := uc.Reorder(context.Background(), reorderInput("", ""), uuid.New())
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	require.Zero(t, store.closed)
}

func TestReorderRejectsDifferentSubjectInSameScope(t *testing.T) {
	now := time.Now().Add(-time.Hour)
	owner := uuid.NewString()
	uc, store := newReorderUseCase(t, model.ManagedPolicyAssignment{
		Family:    initialcreditlimit.FamilyCode,
		Scope:     "credit_owner",
		SubjectID: owner,
		Priority:  1,
		ValidFrom: now,
	})

	_, err := uc.Reorder(context.Background(), reorderInput("credit_owner", uuid.NewString()), uuid.New())
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	require.Zero(t, store.closed)
}

func TestReorderRejectsInvalidScope(t *testing.T) {
	uc, _ := newReorderUseCase(t, model.ManagedPolicyAssignment{})

	_, err := uc.Reorder(context.Background(), reorderInput("merchant_profile", uuid.NewString()), uuid.New())
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))

	_, err = uc.Reorder(context.Background(), reorderInput("global", "someone"), uuid.New())
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))

	_, err = uc.Reorder(context.Background(), reorderInput("credit_owner", ""), uuid.New())
	require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))
}

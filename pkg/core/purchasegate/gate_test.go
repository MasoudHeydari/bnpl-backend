package purchasegate_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/purchasegate"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func stateOf(
	scope *model.CreditScope,
	status *model.BusinessPartnerMembershipStatus,
) model.CreditOwnerCreditState {
	state := model.CreditOwnerCreditState{
		CreditOwnerID:        model.CreditOwnerID(uuid.New()),
		ActiveScope:          scope,
		OpenMembershipStatus: status,
	}

	if status != nil {
		id := model.BusinessPartnerMembershipID(uuid.New())
		state.OpenMembershipID = &id
	}

	return state
}

func scopePtr(s model.CreditScope) *model.CreditScope { return &s }

func statusPtr(s model.BusinessPartnerMembershipStatus) *model.BusinessPartnerMembershipStatus {
	return &s
}

func TestEvaluate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		state   model.CreditOwnerCreditState
		allowed bool
		reason  purchasegate.Reason
	}{
		{
			name:    "no membership and no scope uses personal credit",
			state:   stateOf(nil, nil),
			allowed: true,
			reason:  purchasegate.ReasonNone,
		},
		{
			name:    "no membership and personal scope is allowed",
			state:   stateOf(scopePtr(model.PersonalCreditScope), nil),
			allowed: true,
			reason:  purchasegate.ReasonNone,
		},
		{
			name: "active membership with organizational scope is allowed",
			state: stateOf(
				scopePtr(model.OrganizationalCreditScope),
				statusPtr(model.ActiveBusinessPartnerMembershipStatus),
			),
			allowed: true,
			reason:  purchasegate.ReasonNone,
		},
		{
			name: "active membership without organizational scope fails closed",
			state: stateOf(
				scopePtr(model.PersonalCreditScope),
				statusPtr(model.ActiveBusinessPartnerMembershipStatus),
			),
			allowed: false,
			reason:  purchasegate.ReasonScopeInconsistent,
		},
		{
			name: "pending membership blocks personal credit",
			state: stateOf(
				nil,
				statusPtr(model.PendingBusinessPartnerMembershipStatus),
			),
			allowed: false,
			reason:  purchasegate.ReasonMembershipPending,
		},
		{
			name: "suspended membership blocks purchases",
			state: stateOf(
				scopePtr(model.OrganizationalCreditScope),
				statusPtr(model.SuspendedBusinessPartnerMembershipStatus),
			),
			allowed: false,
			reason:  purchasegate.ReasonMembershipSuspended,
		},
		{
			name: "pending termination blocks purchases",
			state: stateOf(
				scopePtr(model.OrganizationalCreditScope),
				statusPtr(model.PendingTerminationBusinessPartnerMembershipStatus),
			),
			allowed: false,
			reason:  purchasegate.ReasonMembershipPendingTermination,
		},
		{
			name:    "organizational scope without membership fails closed",
			state:   stateOf(scopePtr(model.OrganizationalCreditScope), nil),
			allowed: false,
			reason:  purchasegate.ReasonScopeInconsistent,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			allowed, reason := purchasegate.Evaluate(tc.state)

			require.Equal(t, tc.allowed, allowed)
			require.Equal(t, tc.reason, reason)
		})
	}
}

func TestOrganizationalCreditEnded(t *testing.T) {
	t.Parallel()

	state := stateOf(scopePtr(model.PersonalCreditScope), nil)
	state.ScopeGeneration = 1
	require.False(t, purchasegate.OrganizationalCreditEnded(state))
	state.ScopeGeneration = 3
	require.True(t, purchasegate.OrganizationalCreditEnded(state))
	require.False(t, purchasegate.OrganizationalCreditEnded(stateOf(nil, nil)))
	require.False(t, purchasegate.OrganizationalCreditEnded(stateOf(
		scopePtr(model.OrganizationalCreditScope),
		statusPtr(model.ActiveBusinessPartnerMembershipStatus),
	)))
}

func TestNewBlockedErrorHidesScope(t *testing.T) {
	t.Parallel()

	err := purchasegate.NewBlockedError(purchasegate.ReasonMembershipSuspended)

	var blocked *purchasegate.BlockedError

	require.True(t, errors.As(err, &blocked))
	require.Equal(t, purchasegate.ReasonMembershipSuspended, blocked.Reason)
}

type fakeDecider struct {
	purchasegate.AllowAll

	allowed bool
	reason  purchasegate.Reason
}

func (f fakeDecider) PurchaseAllowedForCustomer(
	context.Context,
	repo.Tx,
	model.CustomerID,
) (bool, purchasegate.Reason, error) {
	return f.allowed, f.reason, nil
}

type fakeInner struct {
	assertCalls int
	assertErr   error
}

func (f *fakeInner) LockCreditOwnerForCheckout(
	context.Context,
	repo.Tx,
	model.ExternalSubjectID,
) error {
	return nil
}

func (f *fakeInner) AssertNewCreditAllowed(
	context.Context,
	repo.Tx,
	model.CustomerID,
	time.Time,
) error {
	f.assertCalls++

	return f.assertErr
}

// personalCreditOwners returns personal-scope state so Guard skips guarantee checks.
type personalCreditOwners struct{}

func (personalCreditOwners) Conn(repo.Conn) repo.CreditOwnerConnQueryer {
	return personalCreditOwnersQ{}
}

func (personalCreditOwners) Tx(repo.Tx) repo.CreditOwnerTxQueryer { return personalCreditOwnersQ{} }

type personalCreditOwnersQ struct{}

func (personalCreditOwnersQ) GetCreditState(context.Context, model.CreditOwnerID) (model.CreditOwnerCreditState, error) {
	return model.CreditOwnerCreditState{}, errors.New("unexpected GetCreditState")
}

func (personalCreditOwnersQ) GetCreditStateByCustomer(
	_ context.Context,
	_ model.CustomerID,
) (model.CreditOwnerCreditState, error) {
	return model.CreditOwnerCreditState{
		CreditOwnerID: model.CreditOwnerID(uuid.New()),
	}, nil
}

func (personalCreditOwnersQ) CountOpenObligations(context.Context, model.CreditOwnerID) (model.CreditOwnerObligations, error) {
	return model.CreditOwnerObligations{}, errors.New("unexpected CountOpenObligations")
}

func (personalCreditOwnersQ) LockCreditState(context.Context, model.CreditOwnerID) (model.CreditOwnerCreditState, error) {
	return model.CreditOwnerCreditState{}, errors.New("unexpected LockCreditState")
}

func (q personalCreditOwnersQ) LockCreditStateByCustomer(ctx context.Context, id model.CustomerID) (model.CreditOwnerCreditState, error) {
	return q.GetCreditStateByCustomer(ctx, id)
}

type unusedProfiles struct{ repo.CustomerProfile }

type unusedCheckoutGuarantee struct {
	purchasegate.AllowOrganizationalGuarantee
}

func (unusedCheckoutGuarantee) ResolveForOwner(context.Context, repo.Tx, model.CreditOwnerID, model.Currency) (*model.AgreementID, error) {
	return nil, errors.New("unexpected organizational guarantee lookup")
}

func (personalCreditOwnersQ) SetCreditScope(context.Context, model.CreditOwnerID, *model.CreditScope, *model.BusinessPartnerMembershipID) error {
	return errors.New("unexpected SetCreditScope")
}

func (personalCreditOwnersQ) ExpireCreditAccounts(context.Context, model.CreditOwnerID, time.Time) ([]model.CreditAccount, error) {
	return nil, errors.New("unexpected ExpireCreditAccounts")
}

func TestGuardSuspendedMembershipBlocksBeforeInnerGuard(t *testing.T) {
	t.Parallel()

	inner := &fakeInner{}

	guard, err := purchasegate.NewGuard(
		fakeDecider{allowed: false, reason: purchasegate.ReasonMembershipSuspended},
		inner,
		personalCreditOwners{},
		unusedProfiles{},
		unusedCheckoutGuarantee{},
	)
	require.NoError(t, err)

	err = guard.AssertNewCreditAllowed(
		context.Background(),
		nil,
		model.CustomerID(uuid.New()),
		model.IRRCurrency,
		time.Now(),
	)

	var blocked *purchasegate.BlockedError

	require.ErrorAs(t, err, &blocked)
	require.Equal(t, purchasegate.ReasonMembershipSuspended, blocked.Reason)
	require.Zero(t, inner.assertCalls, "scope gate must run before the collections guard")
}

// A reactivated membership passes the scope gate, but an unrelated
// collections credit_usage restriction must still block purchases.
func TestGuardReactivatedMembershipKeepsCollectionsRestriction(t *testing.T) {
	t.Parallel()

	restricted := errors.New("collections restriction active")
	inner := &fakeInner{assertErr: restricted}

	guard, err := purchasegate.NewGuard(
		fakeDecider{allowed: true, reason: purchasegate.ReasonNone},
		inner,
		personalCreditOwners{},
		unusedProfiles{},
		unusedCheckoutGuarantee{},
	)
	require.NoError(t, err)

	err = guard.AssertNewCreditAllowed(
		context.Background(),
		nil,
		model.CustomerID(uuid.New()),
		model.IRRCurrency,
		time.Now(),
	)

	require.ErrorIs(t, err, restricted)
	require.Equal(t, 1, inner.assertCalls)
}

func TestNewGuardRequiresDependencies(t *testing.T) {
	t.Parallel()

	_, err := purchasegate.NewGuard(
		nil,
		&fakeInner{},
		personalCreditOwners{},
		unusedProfiles{},
		unusedCheckoutGuarantee{},
	)
	require.Error(t, err)

	_, err = purchasegate.NewGuard(
		purchasegate.AllowAll{},
		nil,
		personalCreditOwners{},
		unusedProfiles{},
		unusedCheckoutGuarantee{},
	)
	require.Error(t, err)

	_, err = purchasegate.NewGuard(
		purchasegate.AllowAll{},
		&fakeInner{},
		nil,
		unusedProfiles{},
		unusedCheckoutGuarantee{},
	)
	require.Error(t, err)

	_, err = purchasegate.NewGuard(
		purchasegate.AllowAll{},
		&fakeInner{},
		personalCreditOwners{},
		unusedProfiles{},
		nil,
	)
	require.Error(t, err)
}

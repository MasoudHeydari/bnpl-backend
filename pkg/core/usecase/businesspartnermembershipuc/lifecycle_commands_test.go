package businesspartnermembershipuc_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnermembershipuc"
)

func TestSuspend_BlocksPurchase(t *testing.T) {
	t.Parallel()

	h := newMembershipHarness(t)
	membership := h.seedActiveMembership()
	commandID := uuid.New()

	output, err := h.uc.Suspend(context.Background(), h.commandInput(membership.ID, commandID))
	require.NoError(t, err)
	require.False(t, output.Replayed)
	require.Equal(t, model.SuspendedBusinessPartnerMembershipStatus, output.Membership.Status)
	require.False(t, output.Membership.PurchaseAllowed())
	require.NotNil(t, output.Decision)
}

func TestReactivate_RestoresActivePurchase(t *testing.T) {
	t.Parallel()

	h := newMembershipHarness(t)
	membership := h.seedActiveMembership()

	_, err := h.uc.Suspend(context.Background(), h.commandInput(membership.ID, uuid.New()))
	require.NoError(t, err)

	output, err := h.uc.Reactivate(context.Background(), h.commandInput(membership.ID, uuid.New()))
	require.NoError(t, err)
	require.Equal(t, model.ActiveBusinessPartnerMembershipStatus, output.Membership.Status)
	require.True(t, output.Membership.PurchaseAllowed())
}

func TestRequestTermination_DiffersFromSuspend(t *testing.T) {
	t.Parallel()

	h := newMembershipHarness(t)
	membership := h.seedActiveMembership()
	before := h.decisionStore.count()

	output, err := h.uc.RequestTermination(context.Background(), h.commandInput(membership.ID, uuid.New()))
	require.NoError(t, err)
	require.Equal(t, model.PendingTerminationBusinessPartnerMembershipStatus, output.Membership.Status)
	require.False(t, output.Membership.PurchaseAllowed())
	require.NotNil(t, output.Decision)
	require.Equal(t, model.RestrictedDecisionOutcome, output.Decision.Outcome)
	require.Equal(t, before+1, h.decisionStore.count())

	_, err = h.uc.Suspend(context.Background(), h.commandInput(membership.ID, uuid.New()))
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
}

func TestTerminate_RejectedWhenOpenObligations(t *testing.T) {
	t.Parallel()

	h := newMembershipHarness(t)
	membership := h.seedActiveMembership()
	h.creditOwners.setObligations(h.creditOwnerID, model.CreditOwnerObligations{OpenContracts: 1})

	_, err := h.uc.Terminate(context.Background(), h.commandInput(membership.ID, uuid.New()))
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))

	stored, getErr := h.memberships.Conn(nil).GetByID(context.Background(), membership.ID)
	require.NoError(t, getErr)
	require.Equal(t, model.ActiveBusinessPartnerMembershipStatus, stored.Status)
	require.Equal(t, 1, h.decisionStore.count())
}

func TestActivate_RejectedWhenOpenObligations(t *testing.T) {
	t.Parallel()

	h := newMembershipHarness(t)
	membershipID := model.BusinessPartnerMembershipID(uuid.New())
	membership := model.BusinessPartnerMembership{
		ID:                    membershipID,
		EligibilityDecisionID: model.DecisionID(uuid.New()),
		BusinessPartnerID:     h.partnerID,
		CreditOwnerID:         h.creditOwnerID,
		Status:                model.PendingBusinessPartnerMembershipStatus,
		CreatedAt:             h.now,
		UpdatedAt:             h.now,
	}
	h.memberships.put(membership)
	require.NoError(t, h.memberships.Tx(nil).InsertEligibility(context.Background(), membership.EligibilityDecisionID, h.partnerID, h.creditOwnerID))
	h.creditOwners.put(h.creditOwnerID, membershipID)
	h.creditOwners.setObligations(h.creditOwnerID, model.CreditOwnerObligations{UnreleasedCheckoutClaims: 1})
	before := h.decisionStore.count()

	_, err := h.uc.Activate(context.Background(), h.commandInput(membershipID, uuid.New()))
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	require.Equal(t, before+1, h.decisionStore.count())

	stored, getErr := h.memberships.Conn(nil).GetByID(context.Background(), membershipID)
	require.NoError(t, getErr)
	require.Equal(t, model.PendingBusinessPartnerMembershipStatus, stored.Status)

	decision := h.decisionStore.lastCreated()
	require.Equal(t, model.DeniedDecisionOutcome, decision.Outcome)
	require.Equal(
		t,
		[]string{model.MembershipActivationDeniedOpenObligationsDecisionReason},
		decision.ReasonCodes,
	)
}

func TestTransfer_RejectedWhenOpenObligations(t *testing.T) {
	t.Parallel()

	h := newMembershipHarness(t)
	h.creditOwners.putPersonal(h.creditOwnerID)
	eligibilityID := model.DecisionID(uuid.New())
	h.decisionStore.seed(model.Decision{
		ID:          eligibilityID,
		Type:        model.EligibilityDecisionType,
		Outcome:     model.ApprovedDecisionOutcome,
		TargetType:  model.CreditOwnerDecisionTargetType,
		TargetID:    h.creditOwnerID.UUID(),
		ReasonCodes: []string{model.MembershipEligibilityApprovedDecisionReason},
	})
	require.NoError(t, h.memberships.Tx(nil).InsertEligibility(context.Background(), eligibilityID, h.partnerID, h.creditOwnerID))
	h.creditOwners.setObligations(h.creditOwnerID, model.CreditOwnerObligations{UnreleasedCheckoutClaims: 1})
	before := h.decisionStore.count()

	_, err := h.uc.Transfer(context.Background(), businesspartnermembershipuc.TransferInput{
		BusinessPartnerID:     h.partnerID,
		CreditOwnerID:         h.creditOwnerID,
		EligibilityDecisionID: eligibilityID,
		CommandID:             uuid.New(),
		ActorID:               h.actorID,
	})
	require.Error(t, err)
	require.True(t, cerr.IsCode(err, cerr.CodeConflict))
	require.Equal(t, before+1, h.decisionStore.count())
}

func TestSuspend_IdempotentReplay(t *testing.T) {
	t.Parallel()

	h := newMembershipHarness(t)
	membership := h.seedActiveMembership()
	commandID := uuid.New()
	input := h.commandInput(membership.ID, commandID)

	first, err := h.uc.Suspend(context.Background(), input)
	require.NoError(t, err)
	require.False(t, first.Replayed)

	second, err := h.uc.Suspend(context.Background(), input)
	require.NoError(t, err)
	require.True(t, second.Replayed)
	require.Equal(t, model.SuspendedBusinessPartnerMembershipStatus, second.Membership.Status)
	require.Equal(t, first.Decision.ID, second.Decision.ID)
	require.Equal(t, 1, h.decisionStore.count())
}

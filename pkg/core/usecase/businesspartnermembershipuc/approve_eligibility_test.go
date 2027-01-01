package businesspartnermembershipuc_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/businesspartnermembershipuc"
)

func TestApproveEligibility_RecordsDecision(t *testing.T) {
	t.Parallel()

	h := newMembershipHarness(t)
	h.creditOwners.putPersonal(h.creditOwnerID)
	commandID := uuid.New()

	output, err := h.uc.ApproveEligibility(context.Background(), businesspartnermembershipuc.ApproveEligibilityInput{
		BusinessPartnerID: h.partnerID,
		CreditOwnerID:     h.creditOwnerID,
		CommandID:         commandID,
		ActorID:           h.actorID,
	})
	require.NoError(t, err)
	require.False(t, output.Replayed)
	require.NotNil(t, output.Decision)
	require.Equal(t, model.EligibilityDecisionType, output.Decision.Type)
	require.Equal(t, model.ApprovedDecisionOutcome, output.Decision.Outcome)
	require.Equal(t, model.CreditOwnerDecisionTargetType, output.Decision.TargetType)
	require.Equal(t, h.creditOwnerID.UUID(), output.Decision.TargetID)
	require.Equal(t, []string{model.MembershipEligibilityApprovedDecisionReason}, output.Decision.ReasonCodes)
	require.Equal(t, 1, h.decisionStore.count())
}

func TestApproveEligibility_IdempotentReplay(t *testing.T) {
	t.Parallel()

	h := newMembershipHarness(t)
	h.creditOwners.putPersonal(h.creditOwnerID)
	commandID := uuid.New()
	input := businesspartnermembershipuc.ApproveEligibilityInput{
		BusinessPartnerID: h.partnerID,
		CreditOwnerID:     h.creditOwnerID,
		CommandID:         commandID,
		ActorID:           h.actorID,
	}

	first, err := h.uc.ApproveEligibility(context.Background(), input)
	require.NoError(t, err)

	second, err := h.uc.ApproveEligibility(context.Background(), input)
	require.NoError(t, err)
	require.True(t, second.Replayed)
	require.Equal(t, first.Decision.ID, second.Decision.ID)
	require.Equal(t, 1, h.decisionStore.count())
}

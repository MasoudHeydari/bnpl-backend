package checkoutsessionuc

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestPointConfirmationRequiresExplicitCommandAndRevision(t *testing.T) {
	uc := &UseCase{}
	for _, input := range []PointConfirmationInput{
		{ActivationRevision: 3},
		{CommandID: uuid.New()},
	} {
		_, err := uc.ConfirmPublishedPointCheckout(t.Context(), PointCommitmentSources{}, input)
		require.True(t, cerr.IsCode(err, cerr.CodeInvalidArgument))
	}
}

func TestPointConfirmationReplayRejectsDifferentIntent(t *testing.T) {
	claim := model.PointCheckoutFinancialConfirmation{
		CommandID: uuid.New(), ActivationRevision: 2, BuyerSubjectID: model.ExternalSubjectID{1},
		Source:     model.PointCheckoutSource{SessionID: model.CheckoutSessionID{2}, EvaluationGeneration: 1},
		ContractID: model.ContractID{3}, DecisionID: model.DecisionID{4},
		ClaimedAt: time.Unix(2, 0).UTC(),
		Destination: model.SettlementDestinationReference{
			ID: model.ExternalSettlementDestinationID{5}, Version: 2, ObservedAt: time.Unix(1, 0).UTC(),
		},
	}
	input := PointConfirmationInput{
		Commitment: PointCommitmentInput{Checkout: claim.Source, Subject: claim.BuyerSubjectID},
		CommandID:  claim.CommandID, ActivationRevision: claim.ActivationRevision,
	}
	progress := PointCommitmentProgress{
		ContractID: claim.ContractID, DecisionID: claim.DecisionID, SettlementDestination: claim.Destination,
	}
	require.True(t, matchesPointConfirmationReplay(claim, input, progress))

	wrongCommand := input
	wrongCommand.CommandID = uuid.New()
	require.False(t, matchesPointConfirmationReplay(claim, wrongCommand, progress))
	wrongBuyer := input
	wrongBuyer.Commitment.Subject[0]++
	require.False(t, matchesPointConfirmationReplay(claim, wrongBuyer, progress))
	newPublication := input
	newPublication.ActivationRevision++
	require.False(t, matchesPointConfirmationReplay(claim, newPublication, progress))
	missingClaimAt := claim
	missingClaimAt.ClaimedAt = time.Time{}
	require.False(t, matchesPointConfirmationReplay(missingClaimAt, input, progress))
	retargeted := progress
	retargeted.SettlementDestination.Version++
	require.False(t, matchesPointConfirmationReplay(claim, input, retargeted))
}

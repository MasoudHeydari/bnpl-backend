package commandreceipt

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func TestCheckoutSepDispatchRejectionDoesNotProveBankFailureOrAllowAmbiguousCompetingAdmission(t *testing.T) {
	t.Parallel()
	refusal := &extcheckoutpayment.ClassifiedFailure{Class: extcheckoutpayment.FailureClassPermanentFailedPrecondition, SepRetryReason: extcheckoutpayment.SepRetryNotEligible, Err: fmt.Errorf("synthetic typed refusal")}
	evidence := CheckoutSepRejectionEvidence(1, refusal)
	require.NotEmpty(t, evidence)
	require.Empty(t, CheckoutSepRejectionEvidence(1, extcheckoutpayment.NewFailure(extcheckoutpayment.FailureClassAmbiguous, fmt.Errorf("synthetic timeout"))))
	raw, err := json.Marshal(evidence)
	require.NoError(t, err)
	tokens, err := json.Marshal(map[string]uuid.UUID{"1": uuid.New()})
	require.NoError(t, err)
	row := repo.FinancialCommandExecution{Status: repo.FinancialCommandDispatching, Generation: 1, DispatchTokens: tokens, Evidence: raw}
	allowed, err := CheckoutSepAdmissionAllowsAnotherExplicitCommand(row)
	require.NoError(t, err)
	require.True(t, allowed)
	row.Generation = 2
	recovery, refused, mayEvaluate, err := CheckoutSepPriorDispatch(row)
	require.NoError(t, err)
	require.False(t, recovery)
	require.True(t, refused)
	require.True(t, mayEvaluate, "a subsequent explicit evaluation must pass fresh domain admission")
	row.DispatchTokens, err = json.Marshal(map[string]uuid.UUID{"1": uuid.New(), "2": uuid.New()})
	require.NoError(t, err)
	allowed, err = CheckoutSepAdmissionAllowsAnotherExplicitCommand(row)
	require.NoError(t, err)
	require.False(t, allowed, "a later unknown send blocks any competing operation")
	row.Generation = 3
	recovery, refused, _, err = CheckoutSepPriorDispatch(row)
	require.NoError(t, err)
	require.True(t, recovery)
	require.False(t, refused)
	row.Generation = 1
	row.DispatchTokens = tokens
	row.Status = repo.FinancialCommandSucceeded
	allowed, err = CheckoutSepAdmissionAllowsAnotherExplicitCommand(row)
	require.NoError(t, err)
	require.False(t, allowed, "an accepted grant cannot be superseded")
	row.Status = repo.FinancialCommandDispatching
	lease := uuid.New()
	row.LeaseToken = &lease
	allowed, err = CheckoutSepAdmissionAllowsAnotherExplicitCommand(row)
	require.NoError(t, err)
	require.False(t, allowed, "active lease cannot be superseded")
}

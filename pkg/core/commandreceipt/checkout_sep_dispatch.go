package commandreceipt

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	extcheckoutpayment "github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// checkoutSepRejection records a structured refusal of the attempted command,
// not a terminal financial outcome of the predecessor or any bank debit.
type checkoutSepRejection struct {
	Class  extcheckoutpayment.FailureClass          `json:"class"`
	Reason extcheckoutpayment.SepRetryFailureReason `json:"reason"`
}

func checkoutSepRejectionKey(generation int64) string {
	return "sep_dispatch_rejection_" + strconv.FormatInt(generation, 10)
}

// CheckoutSepRejectionEvidence is retained by the existing command journal,
// without creating a success receipt. Unavailable/ambiguous errors carry no
// definitive refusal evidence and continue to fence competing instructions.
func CheckoutSepRejectionEvidence(generation int64, err error) map[string]any {
	var failure *extcheckoutpayment.ClassifiedFailure
	if generation < 1 || !errors.As(err, &failure) || failure == nil || !failure.SepRetryReason.IsValid() ||
		failure.Class.AllowsAutomaticRetry() || failure.SepRetryReason == extcheckoutpayment.SepRetryOutcomeUnavailable {
		return nil
	}
	return map[string]any{checkoutSepRejectionKey(generation): checkoutSepRejection{Class: failure.Class, Reason: failure.SepRetryReason}}
}

func checkoutSepRejections(row repo.FinancialCommandExecution) (map[string]json.RawMessage, error) {
	evidence := map[string]json.RawMessage{}
	if len(row.Evidence) != 0 {
		if err := json.Unmarshal(row.Evidence, &evidence); err != nil {
			return nil, err
		}
	}
	return evidence, nil
}

func checkoutSepReadRejection(evidence map[string]json.RawMessage, generation int64) (checkoutSepRejection, bool, error) {
	var rejected checkoutSepRejection
	raw, ok := evidence[checkoutSepRejectionKey(generation)]
	if !ok {
		return rejected, false, nil
	}
	if err := json.Unmarshal(raw, &rejected); err != nil {
		return rejected, false, err
	}
	if !rejected.Reason.IsValid() || rejected.Class.AllowsAutomaticRetry() || rejected.Reason == extcheckoutpayment.SepRetryOutcomeUnavailable {
		return rejected, false, fmt.Errorf("invalid definitive SEP refusal evidence")
	}
	return rejected, true, nil
}

func (r checkoutSepRejection) permitsNewExplicitEvaluation() bool {
	if r.Class != extcheckoutpayment.FailureClassPermanentFailedPrecondition {
		return false
	}
	switch r.Reason {
	case extcheckoutpayment.SepRetryNotEnabled, extcheckoutpayment.SepRetryRiskPolicyDisabled, extcheckoutpayment.SepRetryNotEligible:
		return true
	default:
		return false
	}
}

// CheckoutSepPriorDispatch distinguishes exact ambiguous replay from a prior
// structured refusal. A new explicit admission must be reauthorized in the
// latter case. Replacement consumption refusals never auto-replay.
func CheckoutSepPriorDispatch(row repo.FinancialCommandExecution) (recovery bool, refused bool, mayEvaluate bool, err error) {
	if row.Generation <= 1 {
		return false, false, false, nil
	}
	evidence, err := checkoutSepRejections(row)
	if err != nil {
		return false, false, false, err
	}
	rejected, found, err := checkoutSepReadRejection(evidence, row.Generation-1)
	if err != nil {
		return false, false, false, err
	}
	if found {
		return false, true, rejected.permitsNewExplicitEvaluation(), nil
	}
	return true, false, false, nil
}

// CheckoutSepAdmissionAllowsAnotherExplicitCommand returns true only if the
// exact admission operation has no grant/conflict/active lease and every
// dispatched generation was authoritatively refused with an eligible policy
// reason. It never proves the financial outcome of the old payment.
func CheckoutSepAdmissionAllowsAnotherExplicitCommand(row repo.FinancialCommandExecution) (bool, error) {
	if row.Status == repo.FinancialCommandSucceeded || len(row.Result) != 0 || row.HasFinancialConflict() || row.LeaseToken != nil || row.Generation < 1 {
		return false, nil
	}
	var tokens map[string]json.RawMessage
	if err := json.Unmarshal(row.DispatchTokens, &tokens); err != nil {
		return false, err
	}
	if int64(len(tokens)) != row.Generation {
		return false, nil
	}
	evidence, err := checkoutSepRejections(row)
	if err != nil {
		return false, err
	}
	for generation := int64(1); generation <= row.Generation; generation++ {
		if _, ok := tokens[strconv.FormatInt(generation, 10)]; !ok {
			return false, nil
		}
		rejected, found, err := checkoutSepReadRejection(evidence, generation)
		if err != nil {
			return false, err
		}
		if !found || !rejected.permitsNewExplicitEvaluation() {
			return false, nil
		}
	}
	return true, nil
}

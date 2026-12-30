package checkoutsessionuc

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/contractuc"
)

// otpSepRetryInstruction is scoped to the exact buyer command. A challenge
// issued for ordinary Confirm, another attempt, or another disclosure cannot
// authenticate a SEP replacement. OTP never constitutes financial admission.
type otpSepRetryInstruction struct {
	Selection commandreceipt.CheckoutSepRetrySelection
	CommandID uuid.UUID
}

func newOTPSepRetryInstruction(session model.CheckoutSessionID, customer model.ExternalCustomerID, key string, selection *commandreceipt.CheckoutSepRetrySelection) *otpSepRetryInstruction {
	if selection == nil {
		return nil
	}

	return &otpSepRetryInstruction{Selection: *selection, CommandID: ConfirmInput{CheckoutSessionID: session, ExternalCustomerID: customer, IdempotencyKey: key}.commandIdentity()}
}

// checkoutOTPDeadlineAllows keeps ordinary OTP tied to the effective payment
// deadline; explicit SEP consent can request new FC authority while the
// original contract is valid, even after the old bank link has expired.
func checkoutOTPDeadlineAllows(contract model.Contract, now time.Time, sep *otpSepRetryInstruction) bool {
	if sep != nil {
		return contract.AllowsCheckoutSEPAdmissionAt(now)
	}

	return contract.AllowsCheckoutPaymentInitiationAt(now)
}

func checkoutOTPContextVersion(generation int, sep *otpSepRetryInstruction) (string, error) {
	if sep == nil {
		return strconv.Itoa(generation), nil
	}

	if sep.CommandID == uuid.Nil {
		return "", cerr.InvalidArgument(fmt.Errorf("explicit SEP OTP command requires Idempotency-Key"))
	}

	if err := sep.Selection.Validate(); err != nil {
		return "", err
	}

	digest, err := commandreceipt.Fingerprint(struct {
		Generation  int
		Instruction otpSepRetryInstruction
	}{Generation: generation, Instruction: *sep})
	if err != nil {
		return "", err
	}

	return "sep-retry:" + digest, nil
}

// checkOTPSepRetryInstruction runs under the same Saga/Contract/Attempt locks
// as ordinary hosted continuation. It merely allows authentication of a
// known unresolved attempt or its exact prior command; FC alone grants retry.
func checkOTPSepRetryInstruction(ctx context.Context, q repo.PaymentAttemptTxQueryer, session model.CheckoutSession, current model.PaymentAttempt, sep *otpSepRetryInstruction) error {
	const op = "checkoutsessionuc.checkOTPSepRetryInstruction"
	if sep == nil || sep.CommandID == uuid.Nil || (session.ConfirmationAttemptID != nil && session.ConfirmationAttemptID.UUID() == sep.CommandID) {
		return checkoutOTPIssuanceNotAllowedError(fmt.Errorf("%s: distinct SEP buyer instruction required", op))
	}

	if err := sep.Selection.Validate(); err != nil {
		return err
	}

	if current.ID == sep.Selection.PreviousAttemptID && model.CheckoutSEPPredecessorHasUnresolvedEvidence(current) &&
		(current.ClosedBySepAdmissionCommandID == nil || *current.ClosedBySepAdmissionCommandID == commandreceipt.CheckoutSepRetryAdmissionCommandID(current.ID, sep.CommandID)) {
		return nil
	}

	// The buyer can reauthenticate the exact already-dispatched command after
	// a lost response. Never retarget consent to the latest different attempt.
	known, err := contractuc.ReadCheckoutBuyerPaymentCommand(ctx, q, current, contractuc.CheckoutBuyerPaymentCommand{ID: sep.CommandID})
	if err == nil {
		if known.ID == current.ID && known.RetryOfAttemptID != nil && *known.RetryOfAttemptID == sep.Selection.PreviousAttemptID && known.ReplacementSepAdmissionCommandID != nil &&
			known.FinancialPaidAt == nil && known.AppliedAt == nil && !known.FinancialOutcomeResolved && known.State != model.SucceededPaymentAttemptState && known.State != model.ManualReviewRequiredPaymentAttemptState {
			return nil
		}
	} else if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return err
	}

	return checkoutOTPIssuanceNotAllowedError(fmt.Errorf("%s: predecessor or exact recovered instruction no longer matches", op))
}

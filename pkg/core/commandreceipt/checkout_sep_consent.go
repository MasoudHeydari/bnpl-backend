package commandreceipt

import (
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// CheckoutSepRetrySelection is the buyer's explicit action after the server
// presents a versioned disclosure. No client-supplied evidence digest is used.
type CheckoutSepRetrySelection struct {
	PreviousAttemptID model.PaymentAttemptID
	Mode              model.SepRetryMode
	DisclosureVersion string
	Confirmed         bool
}

// Validate checks the explicit buyer instruction before any financial dispatch.
// It does not establish consent identity or FC eligibility.
func (s CheckoutSepRetrySelection) Validate() error {
	if s.PreviousAttemptID.IsZero() || !s.Confirmed || s.Mode.DisclosureVersion() == "" || s.DisclosureVersion != s.Mode.DisclosureVersion() {
		return cerr.InvalidArgument(fmt.Errorf("exact predecessor and affirmative versioned disclosure required"))
	}

	return nil
}

// CheckoutSepRetryDisclosure returns the server-owned versioned text. The
// warnings intentionally promise neither bank finality nor a refund SLA.
func CheckoutSepRetryDisclosure(mode model.SepRetryMode) string {
	switch mode {
	case model.SepRetryNeverDispatched:
		return "نتیجه برداشتِ موقت تلاش قبلی قطعی نیست. حتی اگر مرجع مالی تأیید کند بررسی قبلی ارسال نشده، پرداخت دوباره ممکن است موجب کسر موقت مجدد وجه شود. وضعیت هر دو تلاش از مسیر پیگیری پرداخت بررسی می‌شود."

	case model.SepRetryUnresolvedAfterWindow:
		return "نتیجه تلاش قبلی هنوز قطعی نیست. پرداخت دوباره ممکن است موجب کسر موقت مجدد وجه شود. صرف گذشت زمان مجوز پرداخت نیست؛ صلاحیت را مرجع مالی بررسی می‌کند و وضعیت هر دو تلاش از مسیر پیگیری پرداخت دنبال می‌شود."

	default:
		return ""
	}
}

// BuildCheckoutSepRetryIntent derives an auditable receipt from an authenticated
// buyer, the explicit affirmative instruction, the server's exact disclosure,
// and the immutable persisted predecessor. Consent never establishes FC
// eligibility. Different client commands cannot silently reuse the same grant.
func BuildCheckoutSepRetryIntent(
	buyer model.CustomerProfile,
	subject model.ExternalSubjectID,
	attempt model.PaymentAttempt,
	clientCommandID uuid.UUID,
	selection CheckoutSepRetrySelection,
) (CheckoutSepRetryIntent, error) {
	const op = "commandreceipt.BuildCheckoutSepRetryIntent"

	if err := selection.Validate(); err != nil {
		return CheckoutSepRetryIntent{}, err
	}

	if !buyer.IsActive() || buyer.ID.IsZero() || subject.IsZero() || buyer.ExternalSubjectID != subject ||
		buyer.ExternalCustomerID.IsZero() || clientCommandID == uuid.Nil || selection.PreviousAttemptID != attempt.ID {
		return CheckoutSepRetryIntent{}, cerr.InvalidArgument(fmt.Errorf("%s: authenticated buyer, exact predecessor and affirmative disclosure required", op))
	}

	if attempt.FinancialPaymentIntentID == nil || attempt.FinancialPaymentAttemptID == nil ||
		attempt.FinancialCollectionObligationID == nil {
		return CheckoutSepRetryIntent{}, cerr.Conflict(fmt.Errorf("%s: predecessor has no complete FC identity", op))
	}

	intent := CheckoutSepRetryIntent{
		BuyerSubjectID: subject, ExternalCustomerID: buyer.ExternalCustomerID, ClientCommandID: clientCommandID,
		DisclosureText: CheckoutSepRetryDisclosure(selection.Mode),
		CustomerID:     buyer.ID, ContractID: attempt.ContractID, InstallmentID: attempt.InstallmentID, PredecessorID: attempt.ID,
		CollectionObligationID: *attempt.FinancialCollectionObligationID,
		PreviousIntentID:       *attempt.FinancialPaymentIntentID, PreviousAttemptID: *attempt.FinancialPaymentAttemptID,
		AmountMinor: attempt.AmountMinor, Currency: attempt.Currency,
		Consent: model.SepRetryConsent{
			OperationID: CheckoutSepRetryAdmissionCommandID(attempt.ID, clientCommandID), Mode: selection.Mode,
			DisclosureVersion: selection.DisclosureVersion, Confirmed: selection.Confirmed,
		},
	}
	proof, err := Fingerprint(intent)
	if err != nil {
		return CheckoutSepRetryIntent{}, err
	}

	intent.Consent.EvidenceSHA256 = proof
	if err := intent.ValidatePredecessor(buyer.ID, attempt); err != nil {
		return CheckoutSepRetryIntent{}, err
	}

	return intent, nil
}

// ValidateConsentEvidence verifies the server-derived consent, including the
// authenticated identity and the exact client command and disclosure. It is
// pure and can be repeated under the locked financial dispatch transaction.
func (i CheckoutSepRetryIntent) ValidateConsentEvidence(buyer model.CustomerProfile, attempt model.PaymentAttempt) error {
	const op = "commandreceipt.CheckoutSepRetryIntent.ValidateConsentEvidence"

	if err := i.ValidatePredecessor(buyer.ID, attempt); err != nil {
		return err
	}

	if i.BuyerSubjectID.IsZero() || i.BuyerSubjectID != buyer.ExternalSubjectID ||
		i.ExternalCustomerID.IsZero() || i.ExternalCustomerID != buyer.ExternalCustomerID ||
		i.ClientCommandID == uuid.Nil || i.DisclosureText == "" || i.DisclosureText != CheckoutSepRetryDisclosure(i.Consent.Mode) {
		return cerr.Conflict(fmt.Errorf("%s: buyer or original disclosure evidence differs", op))
	}

	originalProof := i.Consent.EvidenceSHA256
	i.Consent.EvidenceSHA256 = ""
	proof, err := Fingerprint(i)
	if err != nil {
		return err
	}

	if originalProof != proof {
		return cerr.IdempotencyConflict(fmt.Errorf("%s: consent evidence digest differs", op))
	}

	return nil
}

package checkoutsessionuc

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/merchantpaymentlink"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type publishedPointBuyerSessionReader interface {
	ReadPublishedPointBuyerSession(context.Context, repo.Conn, repo.PublishedPointBuyerSessionQuery) (repo.PublishedPointBuyerSession, error)
}

// PublishedPointCheckoutSessionInput is an opaque session token and the
// authenticated buyer. LinkToken is required by nested routes to prevent a
// session being reused under another version; session-only routes omit it.
type PublishedPointCheckoutSessionInput struct {
	Token     model.CheckoutSessionToken
	Subject   model.ExternalSubjectID
	LinkToken string
	// ConfirmationObservation is populated only from the server's earlier
	// classification read in the same Confirm request.
	ConfirmationObservation *PointConfirmationObservation
}

// PointConfirmationObservation is the internal predecessor fence captured by
// the first published Point read. It must not be serialized into public DTOs.
type PointConfirmationObservation struct {
	SessionID        model.CheckoutSessionID
	FinancialClaim   bool
	CurrentAttemptID *model.PaymentAttemptID
}

// CreatePublishedPointCheckoutSession returns the stored token and a truthful
// create/replay result, never the temporary token generated for a retry.
func (uc *UseCase) CreatePublishedPointCheckoutSession(
	ctx context.Context,
	in PointCheckoutFromLinkInput,
	readPublication func(context.Context, string) (model.PublishedMerchantPointPaymentLink, error),
) (CreateFromPaymentLinkOutput, error) {
	const op = "checkoutsessionuc.UseCase.CreatePublishedPointCheckoutSession"

	source, proposed, err := uc.preparePublishedPointCheckoutFromLink(ctx, in, readPublication)
	if err != nil {
		return CreateFromPaymentLinkOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	stored, err := uc.readPublishedPointBuyerSession(ctx, repo.PublishedPointBuyerSessionQuery{
		SessionID: source.SessionID, Subject: in.Subject, LinkToken: in.LinkToken,
	})
	if err != nil {
		return CreateFromPaymentLinkOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	result := CreateResultAlreadyExists
	if stored.Session.PublicToken == proposed {
		result = CreateResultCreated
	}

	return CreateFromPaymentLinkOutput{Session: stored.Session, Result: result}, nil
}

// GetPublishedPointCheckoutSession reads the authenticated buyer's session.
// A revoked or suspended source never erases an offer or financial result.
func (uc *UseCase) GetPublishedPointCheckoutSession(
	ctx context.Context,
	sources PointCommitmentSources,
	in PublishedPointCheckoutSessionInput,
) (GetPaymentLinkSessionOutput, error) {
	const op = "checkoutsessionuc.UseCase.GetPublishedPointCheckoutSession"

	stored, err := uc.ownedPublishedPointBuyerSession(ctx, in)
	if err != nil {
		return GetPaymentLinkSessionOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	out := GetPaymentLinkSessionOutput{
		Session:                stored.Session,
		CreditOptions:          []CreditOption{},
		PaymentActionAttemptID: stored.PaymentActionAttemptID,
		PointConfirmationObservation: &PointConfirmationObservation{
			SessionID:        stored.Session.ID,
			FinancialClaim:   stored.FinancialClaim,
			CurrentAttemptID: stored.CurrentPaymentAttemptID,
		},
	}
	sourceOpen := stored.Session.Status == model.OpenCheckoutSessionStatus
	financialConfigured := sources.RequireNewConfirmation != nil && sources.RequireNewConfirmation() == nil
	out.NewCommitmentAllowed = sourceOpen && !stored.FinancialClaim && stored.SourceUsable && financialConfigured
	out.RetryPaymentAvailable = stored.RetryPaymentAvailable && stored.SourceUsable && financialConfigured
	if stored.Session.DecisionID != nil {
		offer, err := uc.publicPointBuyerOffer(ctx, stored.Session)
		if err != nil {
			return GetPaymentLinkSessionOutput{}, fmt.Errorf("%s: project stored offer: %w", op, err)
		}

		out.Offer = &offer
		out.NewCommitmentAllowed = out.NewCommitmentAllowed && offer.Outcome == ApprovedOfferOutcome &&
			(offer.OfferExpiresAt == nil || uc.clock.Now().UTC().Before(*offer.OfferExpiresAt))

		return out, nil
	}

	if !sourceOpen || sources.Preparation.Review.Agreements == nil {
		out.NewCommitmentAllowed = false
		return out, nil
	}

	review := sources.Preparation.Review
	assessment, err := uc.EvaluatePreparedPointCheckout(
		ctx,
		review.Agreements,
		review.Annex,
		stored.Source,
		in.Subject,
		stored.PlanKind,
	)
	if err != nil {
		return GetPaymentLinkSessionOutput{}, fmt.Errorf("%s: preview exact point plan: %w", op, err)
	}

	available := offerOutcome(assessment.Financing.Outcome) == ApprovedOfferOutcome
	option := CreditOption{
		CreditKind: stored.PlanKind, Available: available, PurchaseAllowed: available && out.NewCommitmentAllowed,
		FinancingPlan: stored.Plan, InstallmentCount: stored.Plan.InstallmentCount,
	}
	if !available {
		option.Reason = checkoutPreviewDenial(assessment.Financing.ReasonCodes)
	}

	out.CreditOptions = append(out.CreditOptions, option)

	return out, nil
}

// SelectPublishedPointCheckout stores one exact Decision for the published
// Checkout generation. Repeated selection returns the stored offer without
// a new evaluation; a different kind cannot reuse that same decision.
func (uc *UseCase) SelectPublishedPointCheckout(
	ctx context.Context,
	sources PointCommitmentSources,
	in PublishedPointCheckoutSessionInput,
	kind model.CreditKind,
	expectedGeneration int,
) (SelectSelectionOutput, error) {
	const op = "checkoutsessionuc.UseCase.SelectPublishedPointCheckout"

	stored, err := uc.ownedPublishedPointBuyerSession(ctx, in)
	if err != nil {
		return SelectSelectionOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	if !kind.IsValid() || kind != stored.PlanKind {
		return SelectSelectionOutput{}, validationError("INVALID", "credit_kind", "error.credit_kind_invalid")
	}

	if expectedGeneration <= 0 || expectedGeneration != stored.Session.EvaluationGeneration {
		return SelectSelectionOutput{}, cerr.Conflict(fmt.Errorf("%s: checkout generation differs", op))
	}

	if stored.Session.DecisionID == nil {
		if stored.Session.Status != model.OpenCheckoutSessionStatus {
			return SelectSelectionOutput{}, newCheckoutNotAllowedError(fmt.Errorf("%s: source inactive or expired", op))
		}

		review := sources.Preparation.Review
		if review.Agreements == nil {
			return SelectSelectionOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: point review not configured", op))
		}

		_, err = uc.CreatePreparedPointCheckoutDecision(
			ctx,
			review.Agreements,
			review.Annex,
			stored.Source,
			in.Subject,
			kind,
		)
		if err != nil {
			return SelectSelectionOutput{}, fmt.Errorf("%s: %w", op, err)
		}

		stored, err = uc.ownedPublishedPointBuyerSession(ctx, in)
		if err != nil {
			return SelectSelectionOutput{}, fmt.Errorf("%s: reload selected offer: %w", op, err)
		}
	}

	if stored.Session.EvaluationGeneration != expectedGeneration || stored.Session.SelectedCreditKind != kind {
		return SelectSelectionOutput{}, cerr.Conflict(fmt.Errorf("%s: stored checkout selection differs", op))
	}

	offer, err := uc.publicPointBuyerOffer(ctx, stored.Session)
	if err != nil {
		return SelectSelectionOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	return SelectSelectionOutput{
		Session: stored.Session, Offer: offer, EvaluationGeneration: expectedGeneration,
	}, nil
}

// ConfirmPublishedPointCheckoutSession passes only server-loaded source,
// publication revision and selected credit kind to the financial operation.
func (uc *UseCase) ConfirmPublishedPointCheckoutSession(
	ctx context.Context,
	sources PointCommitmentSources,
	in PublishedPointCheckoutSessionInput,
	kind model.CreditKind,
	expectedGeneration int,
	command uuid.UUID,
) (PointConfirmationOutput, error) {
	const op = "checkoutsessionuc.UseCase.ConfirmPublishedPointCheckoutSession"

	stored, err := uc.ownedPublishedPointBuyerSession(ctx, in)
	if err != nil {
		return PointConfirmationOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	if expectedGeneration <= 0 || expectedGeneration != stored.Session.EvaluationGeneration {
		return PointConfirmationOutput{}, cerr.Conflict(fmt.Errorf("%s: checkout generation differs", op))
	}

	selected := stored.Session.SelectedCreditKind
	if stored.Session.DecisionID == nil || !selected.IsValid() || (kind != "" && kind != selected) {
		return PointConfirmationOutput{}, checkoutOfferNotReadyError(fmt.Errorf("%s: exact stored checkout offer is required", op))
	}

	// Do not use current liveness as a condition to recover a prior claim.
	if !stored.FinancialClaim && stored.Session.Status != model.OpenCheckoutSessionStatus {
		return PointConfirmationOutput{}, newCheckoutNotAllowedError(fmt.Errorf("%s: source inactive or expired", op))
	}

	// The HTTP classifier may already have observed predecessor A before this
	// re-read. Retain that observation; selecting the new current attempt here
	// would silently retarget an overlapping command when B has since failed.
	observation := in.ConfirmationObservation
	if observation == nil {
		observation = &PointConfirmationObservation{
			SessionID:        stored.Session.ID,
			FinancialClaim:   stored.FinancialClaim,
			CurrentAttemptID: stored.CurrentPaymentAttemptID,
		}
	}

	if observation.SessionID != stored.Session.ID {
		return PointConfirmationOutput{}, cerr.Conflict(fmt.Errorf("%s: confirmation observation belongs to another checkout", op))
	}

	// An existing claim with no observed attempt uses a zero-ID fence, not
	// permission to select an attempt that appeared later in this request.
	expectedPredecessor := observation.CurrentAttemptID
	if observation.FinancialClaim && expectedPredecessor == nil {
		expectedPredecessor = new(model.PaymentAttemptID)
	}

	return uc.ConfirmPublishedPointCheckout(ctx, sources, PointConfirmationInput{
		Commitment:         PointCommitmentInput{Checkout: stored.Source, Subject: in.Subject, Kind: selected},
		ActivationRevision: stored.ActivationRevision, CommandID: command,
		expectedPredecessor: expectedPredecessor,
		initialOnly:         !observation.FinancialClaim,
	})
}

func (uc *UseCase) ownedPublishedPointBuyerSession(
	ctx context.Context,
	in PublishedPointCheckoutSessionInput,
) (repo.PublishedPointBuyerSession, error) {
	if err := validateCheckoutSessionToken(in.Token); err != nil {
		return repo.PublishedPointBuyerSession{}, err
	}

	return uc.readPublishedPointBuyerSession(ctx, repo.PublishedPointBuyerSessionQuery{
		SessionToken: in.Token, Subject: in.Subject, LinkToken: in.LinkToken,
	})
}

func (uc *UseCase) readPublishedPointBuyerSession(
	ctx context.Context,
	in repo.PublishedPointBuyerSessionQuery,
) (repo.PublishedPointBuyerSession, error) {
	const op = "checkoutsessionuc.UseCase.readPublishedPointBuyerSession"

	if in.Subject.IsZero() {
		return repo.PublishedPointBuyerSession{}, checkoutSessionNotFoundError(fmt.Errorf("%s: buyer is missing", op))
	}

	if in.LinkToken != "" {
		if err := merchantpaymentlink.ValidatePublicTokenFormat(in.LinkToken); err != nil {
			return repo.PublishedPointBuyerSession{}, checkoutSessionNotFoundError(fmt.Errorf("%s: link token is invalid", op))
		}
	}

	reader, ok := uc.checkoutSession.(publishedPointBuyerSessionReader)
	if !ok {
		return repo.PublishedPointBuyerSession{}, cerr.ServiceUnavailable(fmt.Errorf("%s: point checkout storage not configured", op))
	}

	var out repo.PublishedPointBuyerSession
	in.At = uc.clock.Now().UTC()
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		var err error
		out, err = reader.ReadPublishedPointBuyerSession(ctx, conn, in)
		return err
	})
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return repo.PublishedPointBuyerSession{}, checkoutSessionNotFoundError(err)
	}

	if err != nil {
		return repo.PublishedPointBuyerSession{}, fmt.Errorf("%s: %w", op, err)
	}

	out.Session.Status = publicPointBuyerStatus(out, uc.clock.Now().UTC())

	return out, nil
}

func (uc *UseCase) publicPointBuyerOffer(ctx context.Context, session model.CheckoutSession) (Offer, error) {
	offer, err := uc.projectPersistedOffer(ctx, session)
	if err != nil {
		return Offer{}, err
	}

	offer.AvailableCreditMinor = 0
	offer.ExposeAvailableCredit = false
	if offer.CreditKind == "" {
		offer.CreditKind = session.SelectedCreditKind
	}

	return offer, nil
}

func publicPointBuyerStatus(row repo.PublishedPointBuyerSession, at time.Time) model.CheckoutSessionStatus {
	// Financial and terminal states are persisted, never inferred from Contract
	// status. A temporarily unavailable source must not erase a purchase result.
	if row.FinancialClaim || row.Session.Status.IsTerminal() {
		return row.Session.Status
	}

	if row.Session.Status == model.OpenCheckoutSessionStatus && row.Session.ContractID == nil {
		if row.Session.IsExpiredAt(at) {
			return model.ExpiredCheckoutSessionStatus
		}

		if !row.SourceUsable {
			return model.UnavailableCheckoutSessionStatus
		}
	}

	return row.Session.Status
}

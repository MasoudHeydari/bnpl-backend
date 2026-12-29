package checkoutsessionuc

import (
	"context"
	"fmt"
	"time"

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

// InspectPublishedPointCheckoutSession classifies an owned session without
// re-evaluating offered plans. Confirm and recovery must not depend on current
// options for unrelated plans or repeat the option evaluation before selection.
func (uc *UseCase) InspectPublishedPointCheckoutSession(ctx context.Context, in PublishedPointCheckoutSessionInput) (GetPaymentLinkSessionOutput, error) {
	stored, err := uc.ownedPublishedPointBuyerSession(ctx, in)
	if err != nil {
		return GetPaymentLinkSessionOutput{}, err
	}
	return GetPaymentLinkSessionOutput{Session: stored.Session, PointPlan: stored.SelectedPlan, PaymentActionAttemptID: stored.PaymentActionAttemptID, PointConfirmationObservation: &PointConfirmationObservation{SessionID: stored.Session.ID, FinancialClaim: stored.FinancialClaim, CurrentAttemptID: stored.CurrentPaymentAttemptID}}, nil
}

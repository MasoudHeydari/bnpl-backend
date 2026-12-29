package checkoutsessionuc

import "context"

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

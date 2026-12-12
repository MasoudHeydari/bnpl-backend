package contractfixture

import (
	"context"
	"errors"
	"time"

	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
)

// Admission lets a fixture declare each expected admission stage.
// Unconfigured actions fail instead of approving unexpected origination.
type Admission struct {
	Outlet func(context.Context, repo.Conn, model.CheckoutDecisionAllocation) (model.MerchantOutlet, error)
	Fresh  func(context.Context, model.MerchantOutlet, model.PurchaseChannel) (extmerchant.AdmissionEvidence, error)
	Check  func(context.Context, repo.Tx, model.CheckoutDecisionAllocation, extmerchant.AdmissionEvidence) (model.MerchantProfile, error)
}

// Validate accepts the explicitly selected test port, not its runtime actions.
func (Admission) Validate() error { return nil }

// OutletForPreflight invokes the expected lookup.
func (a Admission) OutletForPreflight(ctx context.Context, conn repo.Conn, allocation model.CheckoutDecisionAllocation) (model.MerchantOutlet, error) {
	if a.Outlet == nil {
		return model.MerchantOutlet{}, errors.New("unexpected merchant admission outlet lookup")
	}

	return a.Outlet(ctx, conn, allocation)
}

// Preflight invokes the expected preflight stand-in.
func (a Admission) Preflight(ctx context.Context, outlet model.MerchantOutlet, channel model.PurchaseChannel) (extmerchant.AdmissionEvidence, error) {
	if a.Fresh == nil {
		return extmerchant.AdmissionEvidence{}, errors.New("unexpected merchant admission preflight")
	}

	return a.Fresh(ctx, outlet, channel)
}

// RequireCurrent invokes the expected final admission stand-in.
func (a Admission) RequireCurrent(ctx context.Context, tx repo.Tx, allocation model.CheckoutDecisionAllocation, evidence extmerchant.AdmissionEvidence) (model.MerchantProfile, error) {
	if a.Check == nil {
		return model.MerchantProfile{}, errors.New("unexpected final merchant admission")
	}

	return a.Check(ctx, tx, allocation, evidence)
}

// PersonalCreditUsage models isolated personal credit, never organizational
// credit eligibility.
type PersonalCreditUsage struct{}

// LockCreditOwnerForCheckout is a no-op for the isolated fixture.
func (PersonalCreditUsage) LockCreditOwnerForCheckout(context.Context, repo.Tx, model.ExternalSubjectID) error {
	return nil
}

// AssertNewCreditAllowed admits only the isolated personal credit fixture.
func (PersonalCreditUsage) AssertNewCreditAllowed(context.Context, repo.Tx, model.CustomerID, model.Currency, time.Time) error {
	return nil
}

// ResolveGuaranteeForCheckout returns the expected personal credit evidence.
func (PersonalCreditUsage) ResolveGuaranteeForCheckout(context.Context, repo.Tx, model.CustomerID, model.Currency, time.Time) (*model.AgreementID, error) {
	return nil, nil
}

// NoHostedCheckout is used only when the fixture has no hosted session.
type NoHostedCheckout struct{}

// ApplyPaymentPendingContractExpired has nothing to update in this fixture.
func (NoHostedCheckout) ApplyPaymentPendingContractExpired(context.Context, repo.Tx, model.ContractID, time.Time) error {
	return nil
}

// Settlement models an isolated fixture with no merchant settlement records.
type Settlement struct{}

// FreezeOriginationTx substitutes the settlement collaborator in tests
// that isolate contract mechanics.
func (Settlement) FreezeOriginationTx(context.Context, repo.Tx, model.Contract) error {
	return nil
}

// QuoteActivation returns an unassessed quote for the isolated activation.
func (Settlement) QuoteActivation(context.Context, model.Contract) (merchantsettlementuc.ActivationQuote, error) {
	return merchantsettlementuc.ActivationQuote{}, nil
}

// RecordActivationTx records no settlement in the isolated fixture.
func (Settlement) RecordActivationTx(context.Context, repo.Tx, merchantsettlementuc.ActivationQuote, time.Time) error {
	return nil
}

// EnsureCancelableTx accepts cancellation for the isolated fixture.
func (Settlement) EnsureCancelableTx(context.Context, repo.Tx, model.ContractID) error {
	return nil
}

// CancelForContractTx has no settlement record to cancel in the fixture.
func (Settlement) CancelForContractTx(context.Context, repo.Tx, model.ContractID) (merchantsettlementuc.CancelOutcome, error) {
	return merchantsettlementuc.CancelOutcome{}, nil
}

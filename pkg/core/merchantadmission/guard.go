package merchantadmission

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	extmerchant "github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// ErrDenied identifies a current admission denial, not a dependency failure.
var ErrDenied = errors.New("merchant is not eligible to originate this checkout")

// TermsVerifier is the transactional dynamic-policy resolver used to bound
// new commitments by the merchant's legally accepted commercial schedule.
type TermsVerifier interface {
	RequireMerchantAgreementTerms(context.Context, repo.Tx, model.Agreement, model.PurchaseChannel, model.Currency, model.FinancingPlanVersion) error
}

// Guard binds authoritative preflight and local final admission. No network
// dependency is called by RequireCurrent.
type Guard struct {
	merchants  repo.MerchantProfile
	outlets    repo.MerchantOutlet
	plans      repo.FinancingPlan
	financing  repo.MerchantFinancingEligibility
	channels   repo.MerchantPurchaseChannelEligibility
	agreements repo.Agreement
	versions   repo.MerchantReferenceVersions
	reference  extmerchant.ReferenceClient
	clock      clock.Clock
	terms      TermsVerifier
}

// New configures required final-origination dependencies.
func New(
	merchants repo.MerchantProfile,
	outlets repo.MerchantOutlet,
	plans repo.FinancingPlan,
	financing repo.MerchantFinancingEligibility,
	channels repo.MerchantPurchaseChannelEligibility,
	agreements repo.Agreement,
	versions repo.MerchantReferenceVersions,
	reference extmerchant.ReferenceClient,
	clk clock.Clock,
	terms TermsVerifier,
) (*Guard, error) {
	guard := &Guard{
		merchants:  merchants,
		outlets:    outlets,
		plans:      plans,
		financing:  financing,
		channels:   channels,
		agreements: agreements,
		versions:   versions,
		reference:  reference,
		clock:      clk,
		terms:      terms,
	}

	if err := guard.Validate(); err != nil {
		return nil, err
	}

	return guard, nil
}

// Validate rejects an unconfigured guard during consumer construction.
func (g *Guard) Validate() error {
	const op = "merchantadmission.Guard.Validate"

	switch {
	case g == nil:
		return fmt.Errorf("%s: guard is required", op)

	case g.merchants == nil:
		return fmt.Errorf("%s: merchant profile repository is required", op)

	case g.outlets == nil:
		return fmt.Errorf("%s: merchant outlet repository is required", op)

	case g.plans == nil:
		return fmt.Errorf("%s: financing plan repository is required", op)

	case g.financing == nil:
		return fmt.Errorf("%s: merchant financing eligibility repository is required", op)

	case g.channels == nil:
		return fmt.Errorf("%s: merchant purchase channel repository is required", op)

	case g.agreements == nil:
		return fmt.Errorf("%s: agreement repository is required", op)

	case g.versions == nil:
		return fmt.Errorf("%s: reference versions repository is required", op)

	case g.reference == nil:
		return fmt.Errorf("%s: reference client is required", op)

	case g.clock == nil:
		return fmt.Errorf("%s: clock is required", op)

	case g.terms == nil:
		return fmt.Errorf("%s: commercial terms verifier is required", op)

	default:
		return nil
	}
}

// OutletForPreflight reads the allocation's exact merchant outlet on a
// non-transactional connection. The caller releases the connection before RPC.
func (g *Guard) OutletForPreflight(ctx context.Context, conn repo.Conn, allocation model.CheckoutDecisionAllocation) (model.MerchantOutlet, error) {
	if allocation.MerchantOutletID == nil || allocation.MerchantOutletID.IsZero() {
		return model.MerchantOutlet{}, denied("offer has no merchant outlet")
	}

	outletQ := g.outlets.Conn(conn)
	outlet, err := outletQ.GetByID(ctx, *allocation.MerchantOutletID)
	if err != nil {
		return model.MerchantOutlet{}, checkError("load merchant outlet", err)
	}

	if outlet.MerchantProfileID != allocation.MerchantProfileID {
		return model.MerchantOutlet{}, denied("outlet does not belong to the offer merchant")
	}

	return outlet, nil
}

// Preflight fetches current external commercial facts without holding a
// database connection or transaction.
func (g *Guard) Preflight(ctx context.Context, outlet model.MerchantOutlet, channel model.PurchaseChannel) (extmerchant.AdmissionEvidence, error) {
	return PreflightCommercial(ctx, g.reference, outlet.ExternalMerchantID, outlet.ExternalOutletID, channel)
}

// PreflightCommercial reads the current merchant and outlet facts without holding a local transaction.
func PreflightCommercial(
	ctx context.Context,
	reference extmerchant.ReferenceClient,
	merchantID model.ExternalMerchantID,
	outletID model.ExternalOutletID,
	channel model.PurchaseChannel,
) (extmerchant.AdmissionEvidence, error) {
	const op = "merchantadmission.PreflightCommercial"

	if merchantID.IsZero() || outletID.IsZero() {
		return extmerchant.AdmissionEvidence{}, denied("merchant and outlet identity are required")
	}

	commercial, err := reference.GetMerchant(ctx, merchantID)
	if errors.Is(err, extmerchant.ErrReferenceNotFound) {
		return extmerchant.AdmissionEvidence{}, denied("merchant reference was not found")
	}

	if err != nil {
		return extmerchant.AdmissionEvidence{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: refresh merchant commercial facts: %w", op, err))
	}

	if commercial.MerchantID != merchantID ||
		commercial.AggregateVersion <= 0 || !commercial.CommercialStatus.IsValid() {
		return extmerchant.AdmissionEvidence{}, cerr.ExternalServiceUnavailable(errors.New("merchant reference returned invalid commercial identity or version"))
	}

	if commercial.CommercialStatus != extmerchant.OperationalStatusActive {
		return extmerchant.AdmissionEvidence{}, denied("merchant commercial status is not active")
	}

	evidence, err := extmerchant.AdmitNewCheckout(
		ctx,
		reference,
		merchantID,
		outletID,
		channel,
	)
	if errors.Is(err, extmerchant.ErrNewCheckoutNotAllowed) || errors.Is(err, extmerchant.ErrReferenceNotFound) {
		return extmerchant.AdmissionEvidence{}, denied("merchant reference denied the checkout")
	}

	if err != nil {
		return extmerchant.AdmissionEvidence{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: refresh merchant admission: %w", op, err))
	}

	if evidence.Versions.MerchantAggregateVersion != 0 &&
		evidence.Versions.MerchantAggregateVersion != commercial.AggregateVersion {
		return extmerchant.AdmissionEvidence{}, cerr.ExternalServiceUnavailable(repo.ErrStaleMerchantReference)
	}

	evidence.Versions.MerchantAggregateVersion = commercial.AggregateVersion

	return evidence, nil
}

// RequireCurrent serializes first Contract creation with Merchant Admission
// mutations on the same MerchantProfile row. Caller holds the credit owner and
// (if applicable) partner fence first; no caller can hold an outlet then acquire
// the merchant. The plan parent lock serializes lifecycle/version mutations.
func (g *Guard) RequireCurrent(
	ctx context.Context,
	tx repo.Tx,
	allocation model.CheckoutDecisionAllocation,
	evidence extmerchant.AdmissionEvidence,
) (model.MerchantProfile, error) {
	merchantQ := g.merchants.Tx(tx)
	merchant, err := merchantQ.LockByID(ctx, allocation.MerchantProfileID)
	if err != nil {
		return model.MerchantProfile{}, checkError("lock merchant admission", err)
	}

	if allocation.MerchantOutletID == nil || allocation.MerchantOutletID.IsZero() {
		return model.MerchantProfile{}, denied("offer has no merchant outlet")
	}

	outletQ := g.outlets.Tx(tx)
	outlet, err := outletQ.LockByID(ctx, *allocation.MerchantOutletID)
	if err != nil {
		return model.MerchantProfile{}, checkError("lock merchant outlet", err)
	}

	if err := CheckLocalOutlet(merchant, outlet); err != nil {
		return model.MerchantProfile{}, err
	}

	if !evidence.Covers(merchant.ExternalMerchantID, outlet.ExternalOutletID) {
		return model.MerchantProfile{}, denied("commercial admission belongs to another outlet")
	}

	versionQ := g.versions.Tx(tx)
	if allocation.PurchaseChannel == model.PaymentLinkPurchaseChannel {
		if err := RequirePaymentLinkReference(ctx, versionQ, merchant, outlet, evidence); err != nil {
			return model.MerchantProfile{}, err
		}
	} else if err := evidence.RequireCurrent(ctx, versionQ); err != nil {
		return model.MerchantProfile{}, cerr.ExternalServiceUnavailable(fmt.Errorf("verify merchant reference version: %w", err))
	}

	planQ := g.plans.Tx(tx)
	plan, err := lockPlan(ctx, planQ, allocation.FinancingPlanID)
	if err != nil {
		return model.MerchantProfile{}, checkError("lock financing plan", err)
	}

	version, err := CheckPlanVersion(ctx, planQ, plan, allocation)
	if err != nil {
		return model.MerchantProfile{}, err
	}

	financingQ := g.financing.Tx(tx)
	channelQ := g.channels.Tx(tx)
	agreementQ := g.agreements.Tx(tx)
	agreement, err := checkGates(
		ctx,
		financingQ,
		channelQ,
		agreementQ,
		allocation,
		g.clock.Now().UTC(),
	)
	if err != nil {
		return model.MerchantProfile{}, err
	}

	if err := g.terms.RequireMerchantAgreementTerms(
		ctx,
		tx,
		agreement,
		allocation.PurchaseChannel,
		allocation.Currency,
		version,
	); err != nil {
		if cerr.IsCode(err, cerr.CodeConflict) {
			return model.MerchantProfile{}, denied("current commercial policies are outside the signed agreement")
		}

		return model.MerchantProfile{}, err
	}

	return merchant, nil
}

// planAdmissionLocker is an optimization, not a safety dependency:
// alternate repositories may take an exclusive plan fence instead.
type planAdmissionLocker interface {
	LockByIDForAdmission(context.Context, model.FinancingPlanID) (model.FinancingPlan, error)
}

func lockPlan(ctx context.Context, q repo.FinancingPlanTxQueryer, id model.FinancingPlanID) (model.FinancingPlan, error) {
	if shared, ok := q.(planAdmissionLocker); ok {
		return shared.LockByIDForAdmission(ctx, id)
	}

	return q.LockByID(ctx, id)
}

// CheckLocalOutlet checks the status and original merchant/outlet ownership;
// external channel presence is checked by preflight, not recomputed from a
// potentially older projection. Known local commercial restrictions fail closed.
func CheckLocalOutlet(merchant model.MerchantProfile, outlet model.MerchantOutlet) error {
	merchantCommercialAllowed := merchant.CommercialStatus == model.UnspecifiedMerchantCommercialStatus ||
		merchant.CommercialStatus == model.ActiveMerchantCommercialStatus
	outletCommercialAllowed := outlet.CommercialStatus == model.UnspecifiedOutletCommercialStatus ||
		outlet.CommercialStatus == model.ActiveOutletCommercialStatus
	if !merchant.Status.IsActive() || !outlet.Status.IsActive() || !merchantCommercialAllowed ||
		!outletCommercialAllowed || outlet.OrderPreparationOnly ||
		outlet.MerchantProfileID != merchant.ID || outlet.ExternalMerchantID != merchant.ExternalMerchantID {
		return denied("merchant or outlet no longer eligible")
	}

	return nil
}

// CheckPlanVersion verifies that the immutable offer still uses the effective
// plan ID/version, credit kind and code. The caller locks the plan before use
// when this gate protects a write; read-only revalidation is provisional.
func CheckPlanVersion(
	ctx context.Context,
	q repo.FinancingPlanQueryer,
	plan model.FinancingPlan,
	allocation model.CheckoutDecisionAllocation,
) (model.FinancingPlanVersion, error) {
	if plan.ID != allocation.FinancingPlanID || plan.Status != model.ActiveFinancingPlanStatus ||
		plan.CurrentVersion <= 0 || plan.CreditKind != allocation.CreditKind ||
		plan.Code != allocation.FinancingPlanCode {
		return model.FinancingPlanVersion{}, denied("offer financing plan is no longer effective")
	}

	version, err := q.GetVersionByNumber(ctx, plan.ID, plan.CurrentVersion)
	if err != nil {
		return model.FinancingPlanVersion{}, checkError("load current financing plan version", err)
	}

	if !version.IsPublished() || version.ID != allocation.FinancingPlanVersionID ||
		version.InstallmentCount != allocation.InstallmentCount ||
		version.InitialPaymentRequired != allocation.InitialPaymentRequired {
		return model.FinancingPlanVersion{}, denied("offer uses superseded financing terms")
	}

	if err := version.ValidateExecutableCheckoutSchedule(plan.CreditKind); err != nil {
		if errors.Is(err, model.ErrFinancingPlanScheduleUnsupported) {
			return model.FinancingPlanVersion{}, denied("financing plan schedule is not executable")
		}

		return model.FinancingPlanVersion{}, fmt.Errorf("invalid published financing schedule: %w", err)
	}

	return version, nil
}

// checkGates uses live local eligibility and exact frozen agreement identity.
// A transaction that writes an obligation must hold the MerchantProfile fence.
func checkGates(
	ctx context.Context,
	financingQ repo.MerchantFinancingEligibilityQueryer,
	channelQ repo.MerchantPurchaseChannelEligibilityQueryer,
	agreementQ repo.AgreementQueryer,
	allocation model.CheckoutDecisionAllocation,
	at time.Time,
) (model.Agreement, error) {
	financing, err := financingQ.GetByMerchantAndPlanVersion(ctx, allocation.MerchantProfileID, allocation.FinancingPlanID, allocation.FinancingPlanVersionID)
	if err != nil {
		return model.Agreement{}, checkError("load merchant financing eligibility", err)
	}

	if !financing.AllowsVersion(allocation.MerchantProfileID, allocation.FinancingPlanID, allocation.FinancingPlanVersionID) {
		return model.Agreement{}, denied("merchant financing eligibility is not approved")
	}

	channel, err := channelQ.GetByMerchantAndChannel(ctx, allocation.MerchantProfileID, allocation.PurchaseChannel)
	if err != nil {
		return model.Agreement{}, checkError("load merchant channel eligibility", err)
	}

	if !channel.IsApproved() {
		return model.Agreement{}, denied("merchant channel eligibility is not approved")
	}

	agreement, err := agreementQ.FindEffectiveForMerchant(
		ctx,
		allocation.MerchantProfileID,
		model.MerchantCooperationAgreementType,
		at,
	)
	if err != nil {
		return model.Agreement{}, checkError("load governing merchant agreement", err)
	}

	if !agreement.IsEffectiveAt(at) || !allocation.AgreementFreeze().SameIdentityAs(model.CheckoutAgreementFreeze{
		AgreementID: agreement.ID, AgreementTemplateID: agreement.TemplateID, AgreementTemplateVersion: agreement.TemplateVersion,
	}) {
		return model.Agreement{}, denied("offer merchant agreement is not the governing agreement")
	}

	return agreement, nil
}

func checkError(op string, err error) error {
	if cerr.IsCode(err, cerr.CodeResourceNotFound) {
		return denied(op)
	}

	return fmt.Errorf("%s: %w", op, err)
}

func denied(why string) error {
	return cerr.Conflict(fmt.Errorf("%s: %w", why, ErrDenied))
}

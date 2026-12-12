package bootstrap

import (
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/agreementrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/businesspartnermembershiprp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/businesspartnerobligationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/businesspartnerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutdecisionallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/checkoutsessionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/collectionscaserp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/contractrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditaccountrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditallocationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/creditownerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/customerrestrictionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/decisionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/defaultepisoderp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/healthrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/inboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentchargerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/installmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/managedpolicyrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantcommissionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantfinancingeligibilityrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantoutletrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantparticipationrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpaymentlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpresencerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantprofilerp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantpurchasechanneleligibilityrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantreferenceversionrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementadjustmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementinstallmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantsettlementplanrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/merchantterminalrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/otprp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/outboxrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptpayerrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/paymentattemptrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/policyassignmentimportrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/policyassignmentrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/repaymentbatchrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/repaymentreminderrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/sagarp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/shortlinkrp"
	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/signingauthorityrp"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Repos holds repository adapters assembled for App.
//
// Each field implements a core repo port. Adapters are stateless factories;
// transactional scope comes from the shared Pool passed into use cases.
type Repos struct {

	// Outbox stores durable outbound integration messages.
	Outbox repo.Outbox

	// Health probes database readiness for dependency checks.
	Health repo.Health

	// Decision persists checkout decisions.
	Decision repo.Decision

	// CheckoutDecisionAllocation tracks decision-to-contract allocation.
	CheckoutDecisionAllocation repo.CheckoutDecisionAllocation

	// CheckoutSession persists merchant checkout handoff state and bindings.
	CheckoutSession repo.CheckoutSession

	// OTP persists reusable OTP challenges and cross-subject rate limits.
	OTP repo.OTP

	// Contract persists BNPL contracts and cancellation state.
	Contract repo.Contract

	// CustomerProfile maps Identity subjects to internal customer rows.
	CustomerProfile repo.CustomerProfile

	// CreditAccount stores current BNPL credit capacity and exposure.
	CreditAccount repo.CreditAccount

	// CreditAllocation persists eligibility, requests, and rollout configuration.
	CreditAllocation repo.CreditAllocation

	// CreditOwner persists the credit scope state of legal persons.
	CreditOwner repo.CreditOwner

	// MerchantParticipationRequest persists BNPL-owned merchant participation requests.
	MerchantParticipationRequest repo.MerchantParticipationRequest

	// MerchantFinancingEligibility stores BNPL-owned per-plan merchant
	// financing eligibility.
	MerchantFinancingEligibility repo.MerchantFinancingEligibility

	// MerchantPurchaseChannelEligibility stores BNPL-owned per-channel merchant
	// purchase channel eligibility.
	MerchantPurchaseChannelEligibility repo.MerchantPurchaseChannelEligibility

	// Agreement stores agreement templates, agreements, and acceptances.
	Agreement repo.Agreement

	// MerchantCommission stores assessed merchant commission snapshots.
	MerchantCommission repo.MerchantCommission

	// MerchantSettlementPlan stores net settlement plan headers.
	MerchantSettlementPlan repo.MerchantSettlementPlan

	// MerchantSettlementInstallment stores settlement payout shares and claims.
	MerchantSettlementInstallment repo.MerchantSettlementInstallment

	// MerchantSettlementAdjustment stores authoritative refunds and their recovery commands.
	MerchantSettlementAdjustment repo.MerchantSettlementAdjustment

	// SigningAuthority stores who may sign agreements for a party.
	SigningAuthority repo.SigningAuthority

	// GuaranteeCreditAccount reads the organizational credit account view used
	// to compute guarantee capacity.
	GuaranteeCreditAccount repo.GuaranteeCreditAccount

	// MerchantProfile stores merchant identities.
	MerchantProfile repo.MerchantProfile

	// BusinessPartner stores legal-entity organizations that sponsor
	// organizational credit.
	BusinessPartner repo.BusinessPartner

	// BusinessPartnerMembership stores credit-owner memberships in business
	// partners.
	BusinessPartnerMembership repo.BusinessPartnerMembership

	// BusinessPartnerObligation reads the contracts a business partner
	// historically stood behind.
	BusinessPartnerObligation repo.BusinessPartnerObligation

	// PaymentAttemptPayer stores payer and operator attribution of payment
	// attempts funded by a business partner.
	PaymentAttemptPayer repo.PaymentAttemptPayer

	// MerchantReferenceVersions stores durable aggregate version floors.
	MerchantReferenceVersions repo.MerchantReferenceVersions

	// MerchantOutlet stores merchant outlet identities.
	MerchantOutlet repo.MerchantOutlet

	// MerchantTerminal stores external partner terminals, credentials, and
	// held issuance deliveries.
	MerchantTerminal repo.MerchantTerminal

	// MerchantPresence stores Merchant-owned presence projections.
	MerchantPresence repo.MerchantPresence

	// MerchantPaymentLink stores versioned merchant payment links.
	MerchantPaymentLink repo.MerchantPaymentLink

	// Installment persists installment schedules and lifecycle state.
	Installment repo.Installment

	// InstallmentCharge persists installment charge rows.
	InstallmentCharge repo.InstallmentCharge

	// PaymentAttempt persists checkout and repayment payment attempts.
	PaymentAttempt repo.PaymentAttempt

	// RepaymentBatch persists immutable aggregate collections and claims.
	RepaymentBatch repo.RepaymentBatch

	// PolicyAssignment stores runtime subject-to-policy assignment history.
	PolicyAssignment repo.PolicyAssignment
	ManagedPolicy    repo.ManagedPolicy

	// PolicyAssignmentImport stores durable bulk-import execution evidence.
	PolicyAssignmentImport repo.PolicyAssignmentImport

	// FinancingPlan stores Financing Plans and their immutable versions.
	FinancingPlan repo.FinancingPlan

	// Saga persists durable Saga instances and step completions.
	Saga repo.Saga

	// Inbox stores inbound Financial Core message deduplication state.
	Inbox repo.Inbox

	// ShortLink stores modular opaque URL short links.
	ShortLink repo.ShortLink

	// RepaymentReminder stores customer-day repayment reminder requests.
	RepaymentReminder repo.RepaymentReminder

	// DefaultEpisode stores continuous customer default periods.
	DefaultEpisode repo.DefaultEpisode

	// CustomerRestriction stores durable customer capability restrictions.
	CustomerRestriction repo.CustomerRestriction

	// CollectionsCase stores human/legal collections workflow records.
	CollectionsCase repo.CollectionsCase
}

// NewRepos constructs the Postgres repository adapter set used by App.
func NewRepos() Repos {
	return Repos{
		Outbox:                             outboxrp.New(),
		Health:                             healthrp.New(),
		Decision:                           decisionrp.New(),
		CheckoutDecisionAllocation:         checkoutdecisionallocationrp.New(),
		CheckoutSession:                    checkoutsessionrp.New(),
		OTP:                                otprp.New(),
		Contract:                           contractrp.New(),
		CustomerProfile:                    customerprofilerp.New(),
		CreditAccount:                      creditaccountrp.New(),
		CreditAllocation:                   creditallocationrp.New(),
		CreditOwner:                        creditownerrp.New(),
		MerchantProfile:                    merchantprofilerp.New(),
		MerchantFinancingEligibility:       merchantfinancingeligibilityrp.New(),
		Agreement:                          agreementrp.New(),
		MerchantCommission:                 merchantcommissionrp.New(),
		MerchantSettlementPlan:             merchantsettlementplanrp.New(),
		MerchantSettlementInstallment:      merchantsettlementinstallmentrp.New(),
		MerchantSettlementAdjustment:       merchantsettlementadjustmentrp.New(),
		SigningAuthority:                   signingauthorityrp.New(),
		GuaranteeCreditAccount:             creditaccountrp.NewGuaranteeRepo(),
		MerchantPurchaseChannelEligibility: merchantpurchasechanneleligibilityrp.New(),
		BusinessPartner:                    businesspartnerrp.New(),
		BusinessPartnerMembership:          businesspartnermembershiprp.New(),
		BusinessPartnerObligation:          businesspartnerobligationrp.New(),
		PaymentAttemptPayer:                paymentattemptpayerrp.New(),
		MerchantReferenceVersions:          merchantreferenceversionrp.New(),
		MerchantParticipationRequest:       merchantparticipationrp.NewRequestRepo(),
		MerchantOutlet:                     merchantoutletrp.New(),
		MerchantTerminal:                   merchantterminalrp.New(),
		MerchantPresence:                   merchantpresencerp.New(),
		MerchantPaymentLink:                merchantpaymentlinkrp.New(),
		Installment:                        installmentrp.New(),
		InstallmentCharge:                  installmentchargerp.New(),
		PaymentAttempt:                     paymentattemptrp.New(),
		RepaymentBatch:                     repaymentbatchrp.New(),
		PolicyAssignment:                   policyassignmentrp.New(),
		ManagedPolicy:                      managedpolicyrp.New(),
		PolicyAssignmentImport:             policyassignmentimportrp.New(),
		FinancingPlan:                      financingplanrp.New(),
		Saga:                               sagarp.New(),
		Inbox:                              inboxrp.New(),
		ShortLink:                          shortlinkrp.New(),
		RepaymentReminder:                  repaymentreminderrp.New(),
		DefaultEpisode:                     defaultepisoderp.New(),
		CustomerRestriction:                customerrestrictionrp.New(),
		CollectionsCase:                    collectionscaserp.New(),
	}
}

package managedpolicyfixture

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/parstis/bnpl-backend/pkg/adapter/db/postgres/financingplanrp"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout"
	configuredcheckout "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	collectionsv3 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/collections/v3"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/customerfinancingfee"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/initialcreditlimit"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	merchantprovisioningv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantprovisioning/v1"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	reminderv1 "github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/repaymentreminder/v1"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// seededFrom is early enough that every fixed test clock selects the seed.
var seededFrom = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// Candidate is one explicit seed: a published version plus its assignment.
type Candidate struct {
	Family string
	// PolicyID and Version identify the seeded version. Tests may reuse a
	// compiled identity so persisted-row expectations stay stable; such an ID
	// is not a UUID and therefore has no managed historical record.
	PolicyID      string
	Version       string
	Scope         string
	SubjectID     string
	Priority      int
	Configuration json.RawMessage

	SchemaVersion    int
	EvaluatorVersion string
	ValidFrom        time.Time
}

func (c Candidate) normalize() (Candidate, error) {
	registry, err := Registry()
	if err != nil {
		return c, err
	}

	family, ok := registry.Family(c.Family)
	if !ok {
		return c, fmt.Errorf("unknown policy family %q", c.Family)
	}

	if c.PolicyID == "" || c.Version == "" {
		return c, fmt.Errorf("policy id and version are required")
	}

	if c.Scope == "" {
		c.Scope = "global"
	}

	if c.SubjectID == "" {
		c.SubjectID = "*"
	}

	if c.SchemaVersion == 0 {
		c.SchemaVersion = family.SchemaVersion
	}

	if c.EvaluatorVersion == "" {
		c.EvaluatorVersion = family.EvaluatorVersion
	}

	if c.ValidFrom.IsZero() {
		c.ValidFrom = seededFrom
	}

	err = family.Validate(c.Configuration)
	if err != nil {
		return c, fmt.Errorf("invalid %s configuration: %w", c.Family, err)
	}

	return c, nil
}

// Registry returns the same family registry bootstrap builds for the managed
// runtime.
func Registry() (*dynamicpolicy.Registry, error) {
	return dynamicpolicy.NewRegistry(
		merchantprovisioningv1.Family(),
		initialcreditlimit.Family(),
		reminderv1.Family(),
		configuredcheckout.Family(),
		collectionsv3.Family(),
		customerfinancingfee.Family(),
		merchantcommission.Family(),
		merchantsettlement.Family(),
	)
}

// Option seeds the fixture store.
type Option func(*Store) error

// NewRuntime builds a managed Runtime over an in-memory store. With no
// options nothing is configured and policy-dependent operations fail closed.
func NewRuntime(t testing.TB, clk clock.Clock, opts ...Option) *policymanagementuc.Runtime {
	t.Helper()

	runtime, _ := NewRuntimeWithStore(t, clk, opts...)

	return runtime
}

// NewRuntimeWithStore is NewRuntime that also exposes the store, for tests that
// assert recorded evidence or seed additional assignments.
func NewRuntimeWithStore(t testing.TB, clk clock.Clock, opts ...Option) (*policymanagementuc.Runtime, *Store) {
	t.Helper()

	store := NewStore()

	for _, opt := range opts {
		err := opt(store)
		if err != nil {
			t.Fatalf("managedpolicyfixture: seed: %v", err)
		}
	}

	registry, err := Registry()
	if err != nil {
		t.Fatalf("managedpolicyfixture: registry: %v", err)
	}

	runtime, err := policymanagementuc.NewRuntime(
		store,
		registry,
		clk,
		mock.NewCheckoutDecisionAllocation(t),
		financingplanrp.New(),
	)
	if err != nil {
		t.Fatalf("managedpolicyfixture: runtime: %v", err)
	}

	return runtime, store
}

// WithCandidate seeds an arbitrary candidate.
func WithCandidate(c Candidate) Option {
	return func(s *Store) error { return s.Add(c) }
}

// WithCheckout seeds the compiled checkout terms as managed global
// assignments: the default installment policy for pay_in_installments and the
// registered monthly policy for pay_next_month. Compiled identities are kept
// so persisted-row expectations stay stable.
func WithCheckout(registry *checkout.Registry, defaultRef policy.Ref) Option {
	return func(s *Store) error {
		installments, err := registry.Resolve(defaultRef)
		if err != nil {
			return err
		}

		err = addCheckout(s, installments)
		if err != nil {
			return err
		}

		monthly, err := registry.ForCreditKind(model.PayNextMonthCreditKind)
		if err != nil {
			return err
		}

		if err := addCheckout(s, monthly); err != nil {
			return err
		}

		if err := s.Add(Candidate{
			Family: merchantcommission.FamilyCode, PolicyID: "synthetic-commission", Version: "1",
			Configuration: json.RawMessage(`{"default_rate_bps":200,"channel_rates":{},"currency":"IRR"}`),
		}); err != nil {
			return err
		}

		return s.Add(Candidate{
			Family: merchantsettlement.FamilyCode, PolicyID: "synthetic-settlement", Version: "1",
			Configuration: json.RawMessage(`{"installments":[{"month_offset":1,"day_of_month":10,"share_bps":10000}],"business_day_adjustment":"none"}`),
		})
	}
}

// WithCheckoutPolicy seeds one compiled checkout policy as a global assignment.
func WithCheckoutPolicy(p checkout.Policy) Option {
	return func(s *Store) error { return addCheckout(s, p) }
}

func addCheckout(s *Store, p checkout.Policy) error {
	terms := p.Terms()

	raw, err := json.Marshal(configuredcheckout.Configuration{
		CreditKind:                  model.EffectiveCreditKind(terms.CreditKind),
		FinancingPlanCodes:          []string{checkoutFinancingPlanCode(terms)},
		DecisionTTLSeconds:          uint(terms.DecisionTTL / time.Second),
		InitialPaymentWindowSeconds: uint(terms.FirstInstallmentPaymentWindow / time.Second),
		MaxFinancedAmountMinor:      terms.MaxFinancedAmountMinor,
		GracePeriodDays:             terms.Repayment.GracePeriodDays,
		ReminderLeadDays:            terms.Repayment.Reminder.LeadDays,
	})
	if err != nil {
		return err
	}

	return s.Add(Candidate{
		Family:        configuredcheckout.FamilyCode,
		PolicyID:      p.Ref().ID,
		Version:       p.Ref().Version,
		Configuration: raw,
	})
}

// checkoutFinancingPlanCode maps compiled fixture terms onto the stable plan
// codes seeded in 000_dev.sql so ResolveCheckoutFinancingPlan can resolve them
// in integration environments.
func checkoutFinancingPlanCode(terms checkout.Terms) string {
	kind := model.EffectiveCreditKind(terms.CreditKind)
	if kind == model.PayNextMonthCreditKind {
		return "pay_next_month"
	}

	if terms.ActivationMode == checkout.ActivationAfterInitialPayment {
		return "pay_in_4_upfront"
	}

	switch terms.InstallmentCount {
	case 3:
		return "pay_in_3"

	case 4:
		return "pay_in_4"

	case 5:
		return "pay_in_5"

	default:
		return "pay_in_4_upfront"
	}
}

// WithCollections seeds the compiled Collections v3 terms as the global
// current rule.
func WithCollections(loc *time.Location) Option {
	return func(s *Store) error {
		rule := collectionsv3.New(loc)

		raw, err := json.Marshal(rule.Configuration())
		if err != nil {
			return err
		}

		return s.Add(Candidate{
			Family:        collectionsv3.FamilyCode,
			PolicyID:      rule.ID(),
			Version:       rule.Version(),
			Configuration: raw,
		})
	}
}

// WithCustomerFinancingFee seeds a global customer_financing_fee assignment
// with explicit first and subsequent installment rates. Zero rates are valid
// only when seeded explicitly; new purchases fail closed without this family.
func WithCustomerFinancingFee(firstBPS, subsequentBPS model.RateBPS) Option {
	return func(s *Store) error {
		raw, err := json.Marshal(customerfinancingfee.Configuration{
			FirstInstallmentRateBPS:      firstBPS,
			SubsequentInstallmentRateBPS: subsequentBPS,
			Currency:                     model.IRRCurrency,
		})
		if err != nil {
			return err
		}

		return s.Add(Candidate{
			Family:        customerfinancingfee.FamilyCode,
			PolicyID:      "customer_financing_fee_test",
			Version:       "1",
			Configuration: raw,
		})
	}
}

// WithReminder seeds the compiled ordinary reminder windows.
func WithReminder() Option {
	return func(s *Store) error {
		raw, err := json.Marshal(reminderv1.New().Configuration())
		if err != nil {
			return err
		}

		return s.Add(Candidate{
			Family:        reminderv1.FamilyCode,
			PolicyID:      "repayment_reminder",
			Version:       reminderv1.PolicyVersion,
			Configuration: raw,
		})
	}
}

// WithMerchantProvisioning seeds the compiled onboarding ceilings.
func WithMerchantProvisioning() Option {
	return func(s *Store) error {
		compiled := merchantprovisioningv1.New().Ref()

		raw, err := json.Marshal(merchantprovisioningv1.Configuration{
			MaxAmountMinor:     5_000_000_000,
			MaxTenureMonths:    12,
			EnableInstallments: true,
		})
		if err != nil {
			return err
		}

		return s.Add(Candidate{
			Family:        merchantprovisioningv1.FamilyCode,
			PolicyID:      compiled.ID,
			Version:       compiled.Version,
			Configuration: raw,
		})
	}
}

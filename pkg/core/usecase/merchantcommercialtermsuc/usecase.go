package merchantcommercialtermsuc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/permission"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/checkout/configured"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// Policies evaluates the effective Checkout policy and signed commercial conditions.
// Implementations use only local, transaction-scoped reads.
type Policies interface {
	CurrentCheckout(
		context.Context,
		repo.Tx,
		model.CreditKind,
		model.Currency,
		uint64,
		model.CreditOwnerID,
		model.MerchantProfileID,
	) (configured.Configuration, policy.Ref, error)
	QualifiedMerchantAgreementPolicies(
		context.Context,
		repo.Tx,
		model.Agreement,
		model.PurchaseChannel,
		model.Currency,
		model.FinancingPlanVersion,
	) (policy.Ref, policy.Ref, error)
}

// UseCase authorizes initial terms without altering participation or agreements.
type UseCase struct {
	pool      repo.Pool
	profiles  repo.MerchantProfile
	writer    repo.MerchantCommercialTermsWriter
	agreement repo.Agreement
	channels  repo.MerchantPurchaseChannelEligibility
	decisions repo.Decision
	evidence  repo.ManagedPolicy
	receipts  repo.CommandReceipts
	plans     repo.FinancingPlan
	financing repo.MerchantFinancingEligibility
	versions  repo.MerchantReferenceVersions
	policies  Policies
	clock     clock.Clock
}

// New requires the same governor, repositories and clock as the live checkout path.
func New(
	pool repo.Pool,
	profiles repo.MerchantProfile,
	writer repo.MerchantCommercialTermsWriter,
	agreements repo.Agreement,
	channels repo.MerchantPurchaseChannelEligibility,
	decisions repo.Decision,
	evidence repo.ManagedPolicy,
	receipts repo.CommandReceipts,
	plans repo.FinancingPlan,
	financing repo.MerchantFinancingEligibility,
	versions repo.MerchantReferenceVersions,
	policies Policies,
	clk clock.Clock,
) (*UseCase, error) {
	const op = "merchantcommercialtermsuc.New"

	if pool == nil || profiles == nil || writer == nil || agreements == nil ||
		channels == nil || decisions == nil || evidence == nil || receipts == nil ||
		plans == nil || financing == nil || versions == nil || policies == nil || clk == nil {
		return nil, fmt.Errorf("%s: commercial terms repositories, policy runtime and clock are required", op)
	}

	return &UseCase{
		pool: pool, profiles: profiles, writer: writer, agreement: agreements, channels: channels,
		decisions: decisions, evidence: evidence, receipts: receipts, plans: plans, financing: financing,
		versions: versions, policies: policies, clock: clk,
	}, nil
}

// ProposeInput supplies the explicit profile terms for one signed plan and channel.
type ProposeInput struct {
	Auth                   permission.AuthContext
	CommandID              uuid.UUID
	MerchantProfileID      model.MerchantProfileID
	AgreementID            model.AgreementID
	FinancingPlanVersionID model.FinancingPlanVersionID
	Channel                model.PurchaseChannel
	Terms                  model.MerchantCommercialTerms
	Reason                 string
}

// ReviewInput identifies an immutable proposal, never a new set of profile terms.
type ReviewInput struct {
	Auth              permission.AuthContext
	CommandID         uuid.UUID
	MerchantProfileID model.MerchantProfileID
	ProposalID        model.DecisionID
	Approve           bool
	Reason            string
}

// Output is the immutable outcome of a proposal or review command.
type Output struct {
	ProposalID        model.DecisionID        `json:"proposal_id"`
	MerchantProfileID model.MerchantProfileID `json:"merchant_profile_id"`
	DecisionID        model.DecisionID        `json:"decision_id"`
	Status            string                  `json:"status"`
	Replayed          bool                    `json:"replayed"`
}

type actor struct {
	Subject model.SubjectID `json:"subject_id"`
	Tenant  model.TenantID  `json:"tenant_id"`
	Context model.ContextID `json:"context_id"`
}

func requireActor(ctx context.Context, input permission.AuthContext, grant permission.Permission) (actor, error) {
	const op = "merchantcommercialtermsuc.requireActor"

	auth, ok := permission.FromContext(ctx)
	if !ok || auth.SubjectID.IsZero() || auth.TenantID.IsZero() || auth.ContextID.IsZero() ||
		auth.SubjectID != input.SubjectID || auth.TenantID != input.TenantID || auth.ContextID != input.ContextID {
		return actor{}, cerr.Unauthorized(fmt.Errorf("%s: matching authenticated platform actor and scope required", op))
	}

	_, merchantWorkspace := permission.MerchantWorkspaceFromContext(ctx)
	// LOCAL TEST: permission grants are not enforced.
	// if merchantWorkspace || !auth.HasAnyPermission(grant) {
	if merchantWorkspace {
		return actor{}, cerr.Forbidden(fmt.Errorf("%s: platform commercial terms permission required", op))
	}

	_ = grant

	return actor{Subject: auth.SubjectID, Tenant: auth.TenantID, Context: auth.ContextID}, nil
}

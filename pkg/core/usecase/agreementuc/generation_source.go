package agreementuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantcommission"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/policymanagementuc"
)

// GenerationSource separates external party reads from transactional term
// reads. Implementations must not perform network I/O in MerchantCommercialTerms.
type GenerationSource interface {
	ResolveParties(context.Context, GenerateInput) (model.AgreementPartySnapshot, error)
	MerchantCommercialTerms(context.Context, repo.Tx, GenerateInput, model.AgreementPartySnapshot) (model.MerchantAgreementTerms, error)
}

// AgreementPolicies are the existing managed financial evaluators. Agreement
// generation records actual accepted terms; it does not implement policy precedence.
type AgreementPolicies interface {
	CurrentMerchantCommission(context.Context, repo.Tx, policymanagementuc.MerchantCommissionQuery) (merchantcommission.Evaluator, policy.Ref, error)
	CurrentMerchantSettlement(context.Context, repo.Tx, policymanagementuc.MerchantSettlementQuery) (merchantsettlement.Evaluator, policy.Ref, error)
}

// AuthoritativeGenerationSource binds issuer configuration and authoritative
// counterparty reference and managed commercial sources for issued documents.
type AuthoritativeGenerationSource struct {
	pool     repo.Pool
	profiles repo.MerchantProfile
	partners repo.BusinessPartner
	plans    repo.FinancingPlan
	merchant merchant.ReferenceClient
	identity identityorg.OrganizationClient
	policies AgreementPolicies
	issuer   model.AgreementPartyFacts
	clock    clock.Clock
}

// NewAuthoritativeGenerationSource creates a source that refuses to generate
// legal documents if the required issuer evidence has not been configured.
func NewAuthoritativeGenerationSource(
	pool repo.Pool, profiles repo.MerchantProfile, partners repo.BusinessPartner,
	plans repo.FinancingPlan, merchantRefs merchant.ReferenceClient, identities identityorg.OrganizationClient,
	policies AgreementPolicies, issuer model.AgreementPartyFacts, clk clock.Clock,
) (*AuthoritativeGenerationSource, error) {
	if pool == nil || profiles == nil || partners == nil || plans == nil ||
		merchantRefs == nil || identities == nil || policies == nil || clk == nil {
		return nil, errors.New("authoritative agreement generation dependencies are required")
	}

	return &AuthoritativeGenerationSource{pool: pool, profiles: profiles, partners: partners,
		plans: plans, merchant: merchantRefs, identity: identities, policies: policies, issuer: issuer, clock: clk}, nil
}

// ConfigureGeneration wires exact authoritative sources and the shared
// administrative command receipts at startup, before the API is exposed.
func (uc *UseCase) ConfigureGeneration(source GenerationSource, receipts repo.CommandReceipts) error {
	if source == nil || receipts == nil {
		return errors.New("agreement generation source and command receipts are required")
	}

	uc.generationSource, uc.generationReceipts = source, receipts
	return nil
}

// ResolveParties reads the BNPL identity link, releases its connection, then
// reads the relevant Merchant or Identity authority. No remote claim is copied
// from an HTTP body, or inferred from a locally cached display name.
func (s *AuthoritativeGenerationSource) ResolveParties(ctx context.Context, in GenerateInput) (model.AgreementPartySnapshot, error) {
	if err := s.issuer.Validate(); err != nil {
		return model.AgreementPartySnapshot{}, cerr.ServiceUnavailable(errors.New("agreement issuer legal identity is not configured"))
	}

	var (
		merchantID model.ExternalMerchantID
		orgID      model.ExternalOrganizationID
	)
	err := s.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		if in.AgreementType == model.MerchantCooperationAgreementType {
			record, err := s.profiles.Conn(conn).GetByID(ctx, *in.MerchantProfileID)
			merchantID = record.ExternalMerchantID
			return err
		}

		record, err := s.partners.Conn(conn).GetByID(ctx, *in.BusinessPartnerID)
		orgID = record.ExternalOrganizationID
		return err
	})
	if err != nil {
		return model.AgreementPartySnapshot{}, err
	}

	var facts model.AgreementPartyFacts
	if in.AgreementType == model.MerchantCooperationAgreementType {
		ref, err := s.merchant.GetMerchant(ctx, merchantID)
		if err != nil {
			return model.AgreementPartySnapshot{}, cerr.ServiceUnavailable(fmt.Errorf("read merchant legal reference: %w", err))
		}

		if ref.MerchantID != merchantID || !ref.CommercialStatus.IsValid() {
			return model.AgreementPartySnapshot{}, cerr.Conflict(errors.New("merchant legal reference does not match agreement party"))
		}

		facts = model.AgreementPartyFacts{LegalName: ref.LegalName, RegistrationID: ref.RegistrationID,
			ExternalID: ref.MerchantID.String(), Source: "merchant_reference", SourceRevision: ref.AggregateVersion}
	} else {
		ref, err := s.identity.GetOrganization(ctx, orgID)
		if err != nil {
			return model.AgreementPartySnapshot{}, cerr.ServiceUnavailable(fmt.Errorf("read organization legal reference: %w", err))
		}

		if ref.ExternalID != orgID || ref.Status != identityorg.StatusActive {
			return model.AgreementPartySnapshot{}, cerr.Conflict(errors.New("organization legal reference does not match an active guarantor"))
		}

		facts = model.AgreementPartyFacts{LegalName: ref.LegalName, RegistrationID: ref.RegistrationID,
			ExternalID: ref.ExternalID.String(), Source: "identity_organization", SourceRevision: ref.AggregateVersion}
	}

	if err := facts.Validate(); err != nil {
		return model.AgreementPartySnapshot{}, cerr.ServiceUnavailable(errors.New("authoritative legal identity is incomplete"))
	}

	return model.AgreementPartySnapshot{
		Schema: model.AgreementSnapshotVersion, Name: facts.LegalName, Counterparty: facts, Issuer: s.issuer,
	}, nil
}

// MerchantCommercialTerms resolves exact versions of the selected plan(s) and
// current managed policy for each plan/channel combination. There are no live
// Merchant or Identity calls within the generation transaction.
func (s *AuthoritativeGenerationSource) MerchantCommercialTerms(ctx context.Context, tx repo.Tx, in GenerateInput, party model.AgreementPartySnapshot) (model.MerchantAgreementTerms, error) {
	profileQ := s.profiles.Tx(tx)
	profile, err := profileQ.GetByID(ctx, *in.MerchantProfileID)
	if err != nil {
		return model.MerchantAgreementTerms{}, err
	}

	if profile.ExternalMerchantID.String() != party.Counterparty.ExternalID ||
		profile.AggregateVersion > party.Counterparty.SourceRevision {
		return model.MerchantAgreementTerms{}, cerr.Conflict(errors.New("merchant reference is stale or no longer attributable"))
	}

	terms := model.MerchantAgreementTerms{Schema: model.AgreementSnapshotVersion, Currency: in.GuaranteedLimitCurrency}
	planQ := s.plans.Tx(tx)
	for _, id := range in.MerchantTerms.PlanIDs {
		plan, err := planQ.GetByID(ctx, id)
		if err != nil {
			return model.MerchantAgreementTerms{}, err
		}

		if plan.Status != model.ActiveFinancingPlanStatus || plan.CurrentVersion <= 0 {
			return model.MerchantAgreementTerms{}, cerr.Conflict(errors.New("selected financing plan is not active"))
		}

		version, err := planQ.GetVersionByNumber(ctx, id, plan.CurrentVersion)
		if err != nil {
			return model.MerchantAgreementTerms{}, err
		}

		if !version.IsPublished() || version.PlanID != id {
			return model.MerchantAgreementTerms{}, cerr.Conflict(errors.New("selected financing plan has no published version"))
		}

		schedule, err := version.Schedule()
		if err != nil {
			return model.MerchantAgreementTerms{}, err
		}

		// Use the same policy-family lock order as checkout and settlement:
		// merchant commission first, then merchant settlement.
		rowStart := len(terms.Rows)
		for _, channel := range in.MerchantTerms.Channels {
			commission, commissionRef, err := s.policies.CurrentMerchantCommission(ctx, tx, policymanagementuc.MerchantCommissionQuery{
				MerchantProfileID: profile.ID, PurchaseChannel: channel, FinancingPlanCode: plan.Code,
			})
			if err != nil {
				return model.MerchantAgreementTerms{}, cerr.ServiceUnavailable(fmt.Errorf("resolve merchant agreement commission: %w", err))
			}

			current, err := commission.Evaluate(channel)
			if err != nil {
				return model.MerchantAgreementTerms{}, err
			}

			if current.Currency != terms.Currency || current.Channel != channel {
				return model.MerchantAgreementTerms{}, cerr.Conflict(errors.New("current commission is for a different currency or channel"))
			}

			min, max := current.RateBPS, current.RateBPS
			if in.MerchantTerms.CommissionMinBPS != nil {
				min, max = *in.MerchantTerms.CommissionMinBPS, *in.MerchantTerms.CommissionMaxBPS
			}

			terms.Rows = append(terms.Rows, model.MerchantAgreementCommercialRow{
				PlanID: id, PlanVersionID: version.ID, PlanVersion: version.Version, PlanCode: plan.Code,
				InstallmentCount: version.InstallmentCount, InitialPaymentRequired: version.InitialPaymentRequired,
				Schedule: schedule, Channel: channel, CommissionAtIssueBPS: current.RateBPS, CommissionMinBPS: min,
				CommissionMaxBPS: max, CommissionPolicy: model.AgreementPolicyRef(commissionRef),
			})
		}

		settle, settleRef, err := s.policies.CurrentMerchantSettlement(ctx, tx, policymanagementuc.MerchantSettlementQuery{
			MerchantProfileID: profile.ID, FinancingPlanCode: plan.Code,
		})
		if err != nil {
			return model.MerchantAgreementTerms{}, cerr.ServiceUnavailable(fmt.Errorf("resolve merchant agreement settlement: %w", err))
		}

		// The relative schedule components, not these sample computed dates,
		// are the terms that are comparable at every activation instant.
		result, err := settle.Evaluate(s.clock.Now().UTC())
		if err != nil {
			return model.MerchantAgreementTerms{}, err
		}

		settlement := policymanagementuc.SettlementAgreementTerms(result)

		for i := rowStart; i < len(terms.Rows); i++ {
			terms.Rows[i].SettlementPolicy = model.AgreementPolicyRef(settleRef)
			terms.Rows[i].SettlementSchedule = settlement
		}

	}

	return terms, terms.Validate()
}

func snapshotJSON(ctx context.Context, tx repo.Tx, source GenerationSource, in GenerateInput, parties model.AgreementPartySnapshot) (json.RawMessage, json.RawMessage, error) {
	if err := parties.Validate(); err != nil {
		return nil, nil, cerr.ServiceUnavailable(err)
	}

	var terms any
	if in.AgreementType == model.MerchantCooperationAgreementType {
		typed, err := source.MerchantCommercialTerms(ctx, tx, in, parties)
		if err != nil {
			return nil, nil, err
		}

		if err := typed.Validate(); err != nil {
			return nil, nil, cerr.Conflict(err)
		}

		if typed.Currency != in.GuaranteedLimitCurrency {
			return nil, nil, cerr.Conflict(errors.New("authoritative commercial terms currency mismatch"))
		}

		terms = typed
	} else {
		typed := model.GuaranteeAgreementTerms{Schema: model.AgreementSnapshotVersion,
			Currency: in.GuaranteedLimitCurrency, LimitMinor: in.GuaranteedLimitMinor, Coverage: model.OrganizationalCreditCoverage}
		if err := typed.Validate(); err != nil {
			return nil, nil, cerr.InvalidArgument(err)
		}

		terms = typed
	}

	partyJSON, err := json.Marshal(parties)
	if err != nil {
		return nil, nil, err
	}

	termJSON, err := json.Marshal(terms)
	return partyJSON, termJSON, err
}

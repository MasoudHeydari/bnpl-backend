package agreementuc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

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
	RevalidateMerchantLegalEvidence(context.Context, GenerateInput, model.AgreementPartySnapshot) (int64, error)
	RequireCurrentMerchantIssuance(context.Context, repo.Tx, model.MerchantProfileID, model.AgreementPartySnapshot, int64) error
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
	versions repo.MerchantReferenceVersions
	partners repo.BusinessPartner
	plans    repo.FinancingPlan
	merchant merchant.ReferenceClient
	legal    merchant.LegalReferenceClient
	identity identityorg.OrganizationClient
	policies AgreementPolicies
	issuer   model.AgreementPartyFacts
	clock    clock.Clock
}

// NewAuthoritativeGenerationSource creates a source that refuses to generate
// legal documents if the required issuer evidence has not been configured.
func NewAuthoritativeGenerationSource(
	pool repo.Pool,
	profiles repo.MerchantProfile,
	versions repo.MerchantReferenceVersions,
	partners repo.BusinessPartner,
	plans repo.FinancingPlan,
	merchantRefs merchant.ReferenceClient,
	merchantLegal merchant.LegalReferenceClient,
	identities identityorg.OrganizationClient,
	policies AgreementPolicies,
	issuer model.AgreementPartyFacts,
	clk clock.Clock,
) (*AuthoritativeGenerationSource, error) {
	const op = "agreementuc.NewAuthoritativeGenerationSource"

	if pool == nil {
		return nil, fmt.Errorf("%s: pool is required", op)
	}

	if profiles == nil {
		return nil, fmt.Errorf("%s: merchant profile repository is required", op)
	}

	if versions == nil {
		return nil, fmt.Errorf("%s: merchant reference versions repository is required", op)
	}

	if partners == nil {
		return nil, fmt.Errorf("%s: business partner repository is required", op)
	}

	if plans == nil {
		return nil, fmt.Errorf("%s: financing plan repository is required", op)
	}

	if merchantRefs == nil {
		return nil, fmt.Errorf("%s: merchant reference client is required", op)
	}

	if merchantLegal == nil {
		return nil, fmt.Errorf("%s: merchant legal reference client is required", op)
	}

	if identities == nil {
		return nil, fmt.Errorf("%s: organization reference client is required", op)
	}

	if policies == nil {
		return nil, fmt.Errorf("%s: managed agreement policies is required", op)
	}

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	return &AuthoritativeGenerationSource{
		pool:     pool,
		profiles: profiles,
		versions: versions,
		partners: partners,
		plans:    plans,
		merchant: merchantRefs,
		legal:    merchantLegal,
		identity: identities,
		policies: policies,
		issuer:   issuer,
		clock:    clk,
	}, nil
}

// ResolveParties reads the BNPL identity link, releases its connection, then
// reads the relevant Merchant or Identity authority. No remote claim is copied
// from an HTTP body, or inferred from a locally cached display name.
func (s *AuthoritativeGenerationSource) ResolveParties(ctx context.Context, in GenerateInput) (model.AgreementPartySnapshot, error) {
	const op = "agreementuc.AuthoritativeGenerationSource.ResolveParties"

	if err := s.issuer.Validate(); err != nil {
		return model.AgreementPartySnapshot{}, cerr.ServiceUnavailable(errors.New("agreement issuer legal identity is not configured"))
	}

	var (
		merchantID model.ExternalMerchantID
		orgID      model.ExternalOrganizationID
	)
	err := s.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		if in.AgreementType.PartyType() == model.MerchantAgreementPartyType {
			profilesQ := s.profiles.Conn(conn)
			record, err := profilesQ.GetByID(ctx, *in.MerchantProfileID)
			merchantID = record.ExternalMerchantID
			return err
		}

		partnersQ := s.partners.Conn(conn)
		record, err := partnersQ.GetByID(ctx, *in.BusinessPartnerID)
		orgID = record.ExternalOrganizationID
		return err
	})
	if err != nil {
		return model.AgreementPartySnapshot{}, err
	}

	var facts model.AgreementPartyFacts
	if in.AgreementType.PartyType() == model.MerchantAgreementPartyType {
		facts, err = s.resolveMerchantLegalParty(ctx, merchantID, in.AgreementType.IsMerchantOnboardingV1())
		if err != nil {
			return model.AgreementPartySnapshot{}, err
		}
	} else {
		ref, err := s.identity.GetOrganization(ctx, orgID)
		if err != nil {
			return model.AgreementPartySnapshot{}, cerr.ServiceUnavailable(fmt.Errorf("%s: read organization legal reference: %w", op, err))
		}

		if ref.ExternalID != orgID || ref.Status != identityorg.StatusActive {
			return model.AgreementPartySnapshot{}, cerr.Conflict(errors.New("organization legal reference does not match an active guarantor"))
		}

		facts = model.AgreementPartyFacts{
			LegalName:      ref.LegalName,
			RegistrationID: ref.RegistrationID,
			ExternalID:     ref.ExternalID.String(),
			Source:         "identity_organization",
			SourceRevision: ref.AggregateVersion,
		}
	}

	if err := facts.Validate(); err != nil {
		return model.AgreementPartySnapshot{}, cerr.ServiceUnavailable(errors.New("authoritative legal identity is incomplete"))
	}

	return model.AgreementPartySnapshot{
		Schema:       model.AgreementSnapshotVersion,
		Name:         facts.LegalName,
		Counterparty: facts,
		Issuer:       s.issuer,
	}, nil
}

func (s *AuthoritativeGenerationSource) resolveMerchantLegalParty(
	ctx context.Context,
	merchantID model.ExternalMerchantID,
	onboarding bool,
) (model.AgreementPartyFacts, error) {
	const op = "agreementuc.AuthoritativeGenerationSource.resolveMerchantLegalParty"

	commercial, err := s.merchant.GetMerchant(ctx, merchantID)
	if err != nil {
		return model.AgreementPartyFacts{}, cerr.ServiceUnavailable(fmt.Errorf("%s: commercial reference unavailable: %w", op, err))
	}

	if commercial.MerchantID != merchantID || commercial.ContractingSubjectID.IsZero() || commercial.AggregateVersion <= 0 {
		return model.AgreementPartyFacts{}, cerr.Conflict(errors.New("merchant contracting party is unconfirmed"))
	}

	if onboarding && (commercial.CommercialStatus != merchant.OperationalStatusActive ||
		model.ValidateOnboardingRegistration(commercial.MerchantType, commercial.BaseRegistration) != nil) {
		return model.AgreementPartyFacts{}, cerr.Conflict(model.ErrOnboardingRegistrationIneligible)
	}

	legal, err := s.legal.GetMerchantLegalReference(ctx, merchantID, commercial.ContractingSubjectID)
	if err != nil {
		if errors.Is(err, merchant.ErrContractingSubjectMismatch) || errors.Is(err, merchant.ErrLegalDataNotVerified) {
			return model.AgreementPartyFacts{}, cerr.Conflict(errors.New("merchant legal evidence requires review"))
		}

		return model.AgreementPartyFacts{}, cerr.ServiceUnavailable(fmt.Errorf("%s: legal reference unavailable: %w", op, err))
	}

	if legal.MerchantID != merchantID || legal.ContractingSubjectID != commercial.ContractingSubjectID ||
		(legal.ValidUntil != nil && !s.clock.Now().Before(*legal.ValidUntil)) {
		return model.AgreementPartyFacts{}, cerr.Conflict(errors.New("merchant legal evidence is mismatched or expired"))
	}

	evidence := &model.MerchantAgreementLegalFacts{
		MerchantID:        merchantID,
		SubjectID:         legal.ContractingSubjectID,
		LegalAddress:      legal.LegalAddress,
		PostalCode:        legal.PostalCode,
		LegalDataVersion:  legal.LegalDataVersion,
		EvidenceReference: legal.EvidenceReference,
		VerifiedAt:        legal.VerifiedAt,
		ValidUntil:        legal.ValidUntil,
	}
	facts := model.AgreementPartyFacts{
		Source:          "merchant_legal_reference_v1",
		MerchantVersion: commercial.AggregateVersion,
		MerchantLegal:   evidence,
	}

	switch {
	case legal.Individual != nil && legal.Company == nil:
		evidence.Kind = "individual"
		evidence.NationalCode = legal.Individual.NationalCode
		facts.LegalName = legal.Individual.GivenName + " " + legal.Individual.FamilyName

	case legal.Company != nil && legal.Individual == nil:
		evidence.Kind = "company"
		evidence.NationalIdentifier = legal.Company.NationalIdentifier
		evidence.CompanyRegistrationNumber = legal.Company.RegistrationNumber
		facts.LegalName = legal.Company.RegisteredName

	default:
		return model.AgreementPartyFacts{}, cerr.ServiceUnavailable(errors.New("merchant legal counterparty is incomplete"))
	}

	if onboarding && !evidence.MatchesMerchantType(*commercial.MerchantType) {
		return model.AgreementPartyFacts{}, cerr.Conflict(errors.New("merchant type does not match verified legal party"))
	}

	return facts, nil
}

// RevalidateMerchantLegalEvidence checks a pending reservation against a live
// fixed party and equality-only legal revision. It never rewrites the draft.
func (s *AuthoritativeGenerationSource) RevalidateMerchantLegalEvidence(
	ctx context.Context,
	in GenerateInput,
	frozen model.AgreementPartySnapshot,
) (int64, error) {
	if frozen.Counterparty.MerchantLegal == nil {
		return 0, cerr.Conflict(errors.New("pending merchant agreement requires current legal evidence"))
	}

	current, err := s.ResolveParties(ctx, in)
	if err != nil {
		return 0, err
	}

	if current.Counterparty.MerchantVersion < frozen.Counterparty.MerchantVersion ||
		current.Counterparty.LegalName != frozen.Counterparty.LegalName ||
		!reflect.DeepEqual(current.Counterparty.MerchantLegal, frozen.Counterparty.MerchantLegal) {
		return 0, cerr.Conflict(errors.New("merchant contracting party or legal evidence changed"))
	}

	return current.Counterparty.MerchantVersion, nil
}

// RequireCurrentMerchantIssuance runs after the last remote read and before
// locking the agreement. It uses only transaction-local repositories.
func (s *AuthoritativeGenerationSource) RequireCurrentMerchantIssuance(
	ctx context.Context,
	tx repo.Tx,
	profileID model.MerchantProfileID,
	frozen model.AgreementPartySnapshot,
	merchantVersion int64,
) error {
	const op = "agreementuc.AuthoritativeGenerationSource.RequireCurrentMerchantIssuance"
	legal := frozen.Counterparty.MerchantLegal
	if legal == nil || merchantVersion < frozen.Counterparty.MerchantVersion ||
		(legal.ValidUntil != nil && !s.clock.Now().Before(*legal.ValidUntil)) {
		return cerr.Conflict(errors.New("reserved legal evidence is unavailable, expired or stale"))
	}

	profilesQ := s.profiles.Tx(tx)
	profile, err := profilesQ.LockByID(ctx, profileID)
	if err != nil {
		return fmt.Errorf("%s: lock merchant: %w", op, err)
	}

	if profile.ExternalMerchantID != legal.MerchantID || profile.AggregateVersion > merchantVersion ||
		(profile.ExternalSubjectID != nil && *profile.ExternalSubjectID != legal.SubjectID) {
		return cerr.Conflict(errors.New("merchant contracting party is no longer current"))
	}

	versionsQ := s.versions.Tx(tx)
	floor, err := versionsQ.Observe(ctx, repo.MerchantReferenceVersion{MerchantID: legal.MerchantID, Version: merchantVersion})
	if err != nil {
		return fmt.Errorf("%s: lock merchant reference version: %w", op, err)
	}

	if floor > merchantVersion {
		return cerr.Conflict(errors.New("merchant reference advanced during document generation"))
	}

	return nil
}

// MerchantCommercialTerms resolves exact versions of the selected plan(s) and
// current managed policy for each plan/channel combination. There are no live
// Merchant or Identity calls within the generation transaction.
func (s *AuthoritativeGenerationSource) MerchantCommercialTerms(ctx context.Context, tx repo.Tx, in GenerateInput, party model.AgreementPartySnapshot) (model.MerchantAgreementTerms, error) {
	const op = "agreementuc.AuthoritativeGenerationSource.MerchantCommercialTerms"

	profileQ := s.profiles.Tx(tx)
	profile, err := profileQ.GetByID(ctx, *in.MerchantProfileID)
	if err != nil {
		return model.MerchantAgreementTerms{}, err
	}

	if party.Counterparty.MerchantLegal == nil ||
		profile.ExternalMerchantID != party.Counterparty.MerchantLegal.MerchantID ||
		profile.AggregateVersion > party.Counterparty.MerchantVersion ||
		(profile.ExternalSubjectID != nil && *profile.ExternalSubjectID != party.Counterparty.MerchantLegal.SubjectID) {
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
				return model.MerchantAgreementTerms{}, cerr.ServiceUnavailable(fmt.Errorf("%s: resolve merchant agreement commission: %w", op, err))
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
				PlanID:                 id,
				PlanVersionID:          version.ID,
				PlanVersion:            version.Version,
				PlanCode:               plan.Code,
				InstallmentCount:       version.InstallmentCount,
				InitialPaymentRequired: version.InitialPaymentRequired,
				Schedule:               schedule,
				Channel:                channel,
				CommissionAtIssueBPS:   current.RateBPS,
				CommissionMinBPS:       min,
				CommissionMaxBPS:       max,
				CommissionPolicy:       model.AgreementPolicyRef(commissionRef),
			})
		}

		settle, settleRef, err := s.policies.CurrentMerchantSettlement(ctx, tx, policymanagementuc.MerchantSettlementQuery{
			MerchantProfileID: profile.ID, FinancingPlanCode: plan.Code,
		})
		if err != nil {
			return model.MerchantAgreementTerms{}, cerr.ServiceUnavailable(fmt.Errorf("%s: resolve merchant agreement settlement: %w", op, err))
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

func snapshotJSON(
	ctx context.Context,
	tx repo.Tx,
	source GenerationSource,
	in GenerateInput,
	parties model.AgreementPartySnapshot,
) (json.RawMessage, json.RawMessage, error) {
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

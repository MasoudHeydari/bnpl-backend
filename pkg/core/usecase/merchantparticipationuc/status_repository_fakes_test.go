package merchantparticipationuc

import (
	"context"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/pagination"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

type statusRequestRepo struct {
	repo.MerchantParticipationRequest
	query statusRequestQuery
}

func (r statusRequestRepo) Tx(repo.Tx) repo.MerchantParticipationRequestTxQueryer { return r.query }

type statusRequestQuery struct {
	repo.MerchantParticipationRequestTxQueryer
	open     func(model.ExternalMerchantID) (model.MerchantParticipationRequest, error)
	history  func(model.ExternalMerchantID, pagination.KeysetRequest) []model.MerchantParticipationRequest
	approved func(repo.MerchantParticipationRequestListFilter, pagination.KeysetRequest) []model.MerchantParticipationRequest
}

func (q statusRequestQuery) FindOpenByExternalMerchantID(_ context.Context, id model.ExternalMerchantID) (model.MerchantParticipationRequest, error) {
	return q.open(id)
}
func (q statusRequestQuery) ListByExternalMerchantID(_ context.Context, id model.ExternalMerchantID, page pagination.KeysetRequest) ([]model.MerchantParticipationRequest, error) {
	return q.history(id, page), nil
}
func (q statusRequestQuery) List(_ context.Context, filter repo.MerchantParticipationRequestListFilter, page pagination.KeysetRequest) ([]model.MerchantParticipationRequest, error) {
	return q.approved(filter, page), nil
}

type statusAgreementRepo struct {
	repo.Agreement
	query statusAgreementQuery
}

func (r statusAgreementRepo) Tx(repo.Tx) repo.AgreementTxQueryer { return r.query }

type statusAgreementQuery struct {
	repo.AgreementTxQueryer
	head        func(model.MerchantProfileID, model.AgreementType, time.Time) model.Agreement
	acceptances func(model.AgreementID) []model.AgreementAcceptance
	pending     func(repo.AgreementListFilter) []model.Agreement
}

func (q statusAgreementQuery) FindEffectiveForMerchant(_ context.Context, id model.MerchantProfileID, kind model.AgreementType, at time.Time) (model.Agreement, error) {
	return q.head(id, kind, at), nil
}
func (q statusAgreementQuery) ListAcceptances(_ context.Context, id model.AgreementID) ([]model.AgreementAcceptance, error) {
	return q.acceptances(id), nil
}
func (q statusAgreementQuery) List(_ context.Context, filter repo.AgreementListFilter) ([]model.Agreement, error) {
	return q.pending(filter), nil
}

type statusFinancingRepo struct {
	repo.MerchantFinancingEligibility
	query statusFinancingQuery
}

func (r statusFinancingRepo) Tx(repo.Tx) repo.MerchantFinancingEligibilityTxQueryer { return r.query }

type statusFinancingQuery struct {
	repo.MerchantFinancingEligibilityTxQueryer
	rows func(model.MerchantProfileID, model.EligibilityStatus) []model.MerchantFinancingEligibility
}

func (q statusFinancingQuery) ListByMerchantProfileID(_ context.Context, id model.MerchantProfileID, filter model.EligibilityStatus) ([]model.MerchantFinancingEligibility, error) {
	return q.rows(id, filter), nil
}

type statusPlanRepo struct {
	repo.FinancingPlan
	query statusPlanQuery
}

func (r statusPlanRepo) Tx(repo.Tx) repo.FinancingPlanTxQueryer { return r.query }

type statusPlanQuery struct {
	repo.FinancingPlanTxQueryer
	plan    func(model.FinancingPlanID) model.FinancingPlan
	version func(model.FinancingPlanID, model.FinancingPlanVersionID) model.FinancingPlanVersion
}

func (q statusPlanQuery) GetByID(_ context.Context, id model.FinancingPlanID) (model.FinancingPlan, error) {
	return q.plan(id), nil
}
func (q statusPlanQuery) GetVersion(_ context.Context, id model.FinancingPlanID, version model.FinancingPlanVersionID) (model.FinancingPlanVersion, error) {
	return q.version(id, version), nil
}

type statusChannelRepo struct {
	repo.MerchantPurchaseChannelEligibility
	query statusChannelQuery
}

func (r statusChannelRepo) Tx(repo.Tx) repo.MerchantPurchaseChannelEligibilityTxQueryer {
	return r.query
}

type statusChannelQuery struct {
	repo.MerchantPurchaseChannelEligibilityTxQueryer
	rows func(model.MerchantProfileID, model.EligibilityStatus) []model.MerchantPurchaseChannelEligibility
}

func (q statusChannelQuery) ListByMerchantProfileID(
	_ context.Context,
	id model.MerchantProfileID,
	filter model.EligibilityStatus,
) ([]model.MerchantPurchaseChannelEligibility, error) {
	return q.rows(id, filter), nil
}

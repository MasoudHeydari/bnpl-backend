package policymanagementuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy"
	"github.com/parstis/bnpl-backend/pkg/core/policy/dynamicpolicy/condition"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PointCommercialPolicies provides the same exact, revision-fenced policy
// evaluator to single-plan commands and a transaction-local multi-plan read.
type PointCommercialPolicies interface {
	CurrentPointFinancialTerms(context.Context, repo.Tx, model.MerchantAcceptancePoint, string) (model.PointFinancialTerms, []EvidenceInput, error)
	ForPointRead(repo.Tx) PointCommercialPolicies
}

// ForPointRead shares compiled candidate partitions only within the given
// transaction. The caller must discard the result before the callback returns.
// Every plan is independently evaluated against the current clock and facts.
func (r *Runtime) ForPointRead(tx repo.Tx) PointCommercialPolicies {
	return &pointCommercialRead{runtime: r, tx: tx, snapshots: make(map[string]policySelectionSnapshot)}
}

type pointCommercialRead struct {
	runtime    *Runtime
	tx         repo.Tx
	pointID    model.MerchantAcceptancePointID
	merchantID model.MerchantProfileID
	channel    model.SalesChannelKind
	snapshots  map[string]policySelectionSnapshot
}

func (r *pointCommercialRead) ForPointRead(tx repo.Tx) PointCommercialPolicies {
	if tx == r.tx {
		return r
	}

	return r.runtime.ForPointRead(tx)
}

func (r *pointCommercialRead) CurrentPointFinancialTerms(
	ctx context.Context,
	tx repo.Tx,
	point model.MerchantAcceptancePoint,
	planCode string,
) (model.PointFinancialTerms, []EvidenceInput, error) {
	if tx == nil || tx != r.tx {
		return model.PointFinancialTerms{}, nil, cerr.InternalError(fmt.Errorf("point policy read requires its original transaction"))
	}

	if r.pointID.IsZero() {
		r.pointID, r.merchantID, r.channel = point.ID, point.MerchantProfileID, point.SalesChannel.Kind
	} else if r.pointID != point.ID || r.merchantID != point.MerchantProfileID || r.channel != point.SalesChannel.Kind {
		return model.PointFinancialTerms{}, nil, cerr.InvalidArgument(fmt.Errorf("point policy read cannot change scope"))
	}

	return r.runtime.currentPointFinancialTerms(ctx, tx, point, planCode, r.selectEvidence)
}

func (r *pointCommercialRead) selectEvidence(
	ctx context.Context,
	tx repo.Tx,
	family string,
	facts map[string]condition.Value,
	scopes ...dynamicpolicy.Scope,
) (dynamicpolicy.Candidate, EvidenceInput, error) {
	snapshot, ok := r.snapshots[family]
	at := r.runtime.clock.Now()
	if !ok || at.Before(snapshot.loadedAt) {
		var err error
		snapshot, err = r.runtime.loadSelectionSnapshot(ctx, tx, family, scopes...)
		if err != nil {
			return dynamicpolicy.Candidate{}, EvidenceInput{}, err
		}

		r.snapshots[family] = snapshot
		at = snapshot.loadedAt
	}

	selection, err := snapshot.selectAt(facts, at)
	return evidenceFromSelection(family, selection, err)
}

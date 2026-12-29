package agreementuc

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PointActivationLegalPlanObservation never combines different consent
// receipts: Proof remains bound to the exact input plan and documents.
type PointActivationLegalPlanObservation struct {
	Proof PointActivationLegalObservation
	Err   error
}

// RefreshActivePointLegalPlans reads each exact agreement within one snapshot.
// Only completely identical frozen party evidence shares the same external
// legal-reference observation. Each plan keeps its own fence and revision.
func (uc *UseCase) RefreshActivePointLegalPlans(
	ctx context.Context,
	scope model.MerchantPointPaymentLinkScope,
	plans []PointLinkPublicationEvidence,
) ([]PointActivationLegalPlanObservation, error) {
	const op = "agreementuc.UseCase.RefreshActivePointLegalPlans"
	results := make([]PointActivationLegalPlanObservation, len(plans))
	fences := make([]pointActivationLegalFence, len(plans))
	parties := make([]model.AgreementPartySnapshot, len(plans))
	if len(plans) == 0 {
		return results, nil
	}

	for i, plan := range plans {
		fences[i], results[i].Err = makePointActivationLegalFence(scope, plan.Local, model.ActiveAcceptancePointStatus)
	}

	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.ReadSnapshot(ctx, func(ctx context.Context, tx repo.Tx) error {
			q := uc.agreements.Tx(tx)
			documents := make(map[model.AgreementID]model.Agreement, len(plans)+1)
			read := func(ctx context.Context, id model.AgreementID) (model.Agreement, error) {
				if document, ok := documents[id]; ok {
					return document, nil
				}

				document, err := q.GetByID(ctx, id)
				if err == nil {
					documents[id] = document
				}

				return document, err
			}
			for i, fence := range fences {
				if results[i].Err != nil {
					continue
				}

				parties[i], results[i].Err = loadPointActivationPartyWithReader(ctx, read, fence, uc.clock.Now().UTC())
				if results[i].Err != nil && !pointPublicationPlanRejected(results[i].Err) {
					return results[i].Err
				}
			}
			return nil
		})
	})
	if err != nil {
		return nil, fmt.Errorf("%s: read exact agreement parties: %w", op, err)
	}

	type partyObservation struct {
		party   model.AgreementPartySnapshot
		version int64
		at      time.Time
		err     error
	}
	observed := make([]partyObservation, 0, len(plans))
	for i, party := range parties {
		if results[i].Err != nil {
			continue
		}

		var existing *partyObservation
		for j := range observed {
			if reflect.DeepEqual(observed[j].party, party) {
				existing = &observed[j]
				break
			}
		}
		if existing == nil {
			version, err := uc.generationSource.RevalidateMerchantLegalEvidence(ctx, GenerateInput{
				AgreementType:     model.AcceptancePointCommercialAnnexAgreementType,
				MerchantProfileID: &scope.MerchantProfileID,
			}, party)
			observed = append(observed, partyObservation{party: party, version: version, at: uc.clock.Now().UTC(), err: err})
			existing = &observed[len(observed)-1]
		}
		if existing.err != nil {
			results[i].Err = fmt.Errorf("%s: refresh authoritative legal evidence: %w", op, existing.err)
			continue
		}

		if existing.version <= 0 || existing.version < party.Counterparty.MerchantVersion ||
			plans[i].Activation.MerchantReferenceVersion <= 0 || existing.version < plans[i].Activation.MerchantReferenceVersion ||
			!currentPointActivationParty(party, scope.ExternalMerchantID, uc.clock.Now().UTC()) {
			results[i].Err = cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
			continue
		}

		results[i].Proof = PointActivationLegalObservation{
			fence: fences[i], party: party, merchantVersion: existing.version, observedAt: existing.at,
		}
	}

	return results, nil
}

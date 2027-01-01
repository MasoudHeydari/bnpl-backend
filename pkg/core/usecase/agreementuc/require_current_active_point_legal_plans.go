package agreementuc

import (
	"context"
	"fmt"
	"reflect"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// PointActiveLegalPlanCheck retains an exact plan and its own opaque proof.
type PointActiveLegalPlanCheck struct {
	Evidence PointLinkPublicationEvidence
	Proof    PointActivationLegalObservation
}

// RequireCurrentActivePointLegalPlans rechecks every exact plan proof while
// the original Merchant and document fences are held. The reference floor is
// observed once for each identical party and official version.
func (uc *UseCase) RequireCurrentActivePointLegalPlans(
	ctx context.Context,
	tx repo.Tx,
	scope model.MerchantPointPaymentLinkScope,
	checks []PointActiveLegalPlanCheck,
) ([]error, error) {
	const op = "agreementuc.UseCase.RequireCurrentActivePointLegalPlans"
	results := make([]error, len(checks))
	if len(checks) == 0 {
		return results, nil
	}
	if tx == nil {
		return nil, cerr.InternalError(fmt.Errorf("%s: exact transaction required", op))
	}

	ids := make(map[model.AgreementID]bool, len(checks)+1)
	for i, check := range checks {
		if check.Evidence.Activation.MerchantReferenceVersion <= 0 ||
			check.Proof.MerchantVersion() < check.Evidence.Activation.MerchantReferenceVersion {
			results[i] = cerr.Conflict(ErrPointCheckoutLegalEvidenceRequired)
			continue
		}
		ids[check.Evidence.Local.Master.ID], ids[check.Evidence.Local.Annex.ID] = true, true
	}
	q := uc.agreements.Tx(tx)
	read, err := readExactPointLegalDocuments(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	type verifiedParty struct {
		party   model.AgreementPartySnapshot
		version int64
		err     error
	}
	verified := make([]verifiedParty, 0, len(checks))
	for i, check := range checks {
		if results[i] != nil {
			continue
		}

		err := uc.verifyPointLegalProof(ctx, scope, check.Evidence.Local, check.Proof, model.ActiveAcceptancePointStatus, read)
		if err != nil {
			if !pointPublicationPlanRejected(err) {
				return nil, err
			}
			results[i] = err
			continue
		}

		var known bool
		for _, prior := range verified {
			if prior.version == check.Proof.merchantVersion && reflect.DeepEqual(prior.party, check.Proof.party) {
				results[i] = prior.err
				known = true
				break
			}
		}
		if known {
			continue
		}

		err = uc.generationSource.RequireCurrentMerchantIssuance(ctx, tx, scope.MerchantProfileID, check.Proof.party, check.Proof.merchantVersion)
		if err != nil && !pointPublicationPlanRejected(err) {
			return nil, fmt.Errorf("%s: fence authoritative legal evidence: %w", op, err)
		}
		verified = append(verified, verifiedParty{party: check.Proof.party, version: check.Proof.merchantVersion, err: err})
		results[i] = err
	}
	return results, nil
}

func readExactPointLegalDocuments(
	ctx context.Context,
	q repo.AgreementTxQueryer,
	selected map[model.AgreementID]bool,
) (func(context.Context, model.AgreementID) (model.Agreement, error), error) {
	ids := make([]model.AgreementID, 0, len(selected))
	for id := range selected {
		ids = append(ids, id)
	}
	documents, err := q.GetByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[model.AgreementID]model.Agreement, len(documents))
	for _, document := range documents {
		byID[document.ID] = document
	}
	return func(_ context.Context, id model.AgreementID) (model.Agreement, error) {
		document, ok := byID[id]
		if !ok {
			return model.Agreement{}, cerr.ResourceNotFound(ErrPointCheckoutLegalEvidenceRequired)
		}
		return document, nil
	}, nil
}

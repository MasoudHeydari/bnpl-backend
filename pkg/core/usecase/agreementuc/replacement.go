package agreementuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func (uc *UseCase) fenceAgreementParty(ctx context.Context, tx repo.Tx, agreement model.Agreement) error {
	const op = "agreementuc.UseCase.fenceAgreementParty"

	switch {
	case agreement.AgreementType == model.OrganizationalCreditGuaranteeAgreementType && agreement.BusinessPartnerID != nil:
		guaranteeAccountsQ := uc.guaranteeAccounts.Tx(tx)
		_, err := guaranteeAccountsQ.LockBusinessPartner(ctx, *agreement.BusinessPartnerID)
		return err

	case agreement.AgreementType.PartyType() == model.MerchantAgreementPartyType && agreement.MerchantProfileID != nil:
		merchantProfilesQ := uc.merchantProfiles.Tx(tx)
		_, err := merchantProfilesQ.LockByID(ctx, *agreement.MerchantProfileID)
		return err

	default:
		return cerr.InternalError(fmt.Errorf("%s: agreement has no configured party fence", op))
	}
}

// validateAgreementLineage locks the party then validates the intended
// predecessor. Issuing/editing a draft does not change current governance.
func (uc *UseCase) validateAgreementLineage(ctx context.Context, tx repo.Tx, successor model.Agreement) error {
	if err := uc.fenceAgreementParty(ctx, tx, successor); err != nil {
		return err
	}

	agreementsQ := uc.agreements.Tx(tx)
	_, err := governingPredecessor(ctx, agreementsQ, successor)
	return err
}

func governingPredecessor(ctx context.Context, q repo.AgreementTxQueryer, successor model.Agreement) (*model.Agreement, error) {
	if err := model.ValidateAgreementChange(successor.ChangeKind, successor.PredecessorID); err != nil {
		return nil, cerr.InvalidArgument(err)
	}

	current, err := q.FindGoverningHead(ctx, successor)
	if err != nil {
		if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
			return nil, err
		}

		if successor.PredecessorID != nil {
			return nil, cerr.Conflict(fmt.Errorf("agreement predecessor is not the governing head"))
		}

		return nil, nil
	}

	if successor.PredecessorID == nil || *successor.PredecessorID != current.ID || successor.ID == current.ID {
		return nil, cerr.Conflict(fmt.Errorf("agreement change must name the current governing predecessor"))
	}

	if successor.ChangeKind == model.RenewalAgreementChange &&
		(current.ValidTo == nil || successor.ValidFrom == nil || successor.ValidFrom.Before(*current.ValidTo)) {
		return nil, cerr.Conflict(fmt.Errorf("renewal must start when the predecessor validity ends or later"))
	}

	return &current, nil
}

// activateAcceptedAgreement does not accept a rewrite or perform a transfer of
// old obligations. It moves only the current head inside the existing lock.
func (uc *UseCase) activateAcceptedAgreement(
	ctx context.Context,
	tx repo.Tx,
	successor model.Agreement,
	decisionID model.DecisionID,
	now time.Time,
) (model.Agreement, error) {
	const op = "agreementuc.UseCase.activateAcceptedAgreement"

	if successor.Status != model.PendingAcceptanceAgreementStatus ||
		(successor.ValidFrom != nil && now.Before(*successor.ValidFrom)) ||
		(successor.ValidTo != nil && !now.Before(*successor.ValidTo)) {
		return model.Agreement{}, cerr.Conflict(fmt.Errorf("agreement cannot activate outside its pending validity window"))
	}

	q := uc.agreements.Tx(tx)
	current, err := governingPredecessor(ctx, q, successor)
	if err != nil {
		return model.Agreement{}, err
	}

	if successor.BusinessPartnerID != nil {
		guaranteeAccountsQ2 := uc.guaranteeAccounts.Tx(tx)
		accounts, err := guaranteeAccountsQ2.ListOrganizationalByBusinessPartner(
			ctx, *successor.BusinessPartnerID, successor.GuaranteedLimitCurrency,
		)
		if err != nil {
			return model.Agreement{}, fmt.Errorf("%s: read legal guarantee commitments at cutover: %w", op, err)
		}

		// Lower capacity is lawful for new purchases only. Prior contracts
		// retain their signed guarantee; an overcommitted successor fails
		// closed in credit grant and checkout until obligations run down.
		if _, err := model.ComputeProjectedGuaranteeCapacity(
			successor.GuaranteedLimitMinor,
			successor.GuaranteedLimitCurrency,
			accounts,
			now,
			nil,
		); err != nil {
			return model.Agreement{}, fmt.Errorf("%s: validate legal guarantee commitments at cutover: %w", op, err)
		}
	}

	if current != nil {
		if err := q.Supersede(ctx, current.ID, now); err != nil {
			return model.Agreement{}, fmt.Errorf("%s: retire predecessor governance: %w", op, err)
		}
	}

	return q.UpdateStatus(
		ctx,
		successor.ID,
		model.ActiveAgreementStatus,
		&decisionID,
		now,
	)
}

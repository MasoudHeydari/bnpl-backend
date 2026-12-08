package agreementuc

import (
	"context"
	"fmt"
	"time"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

// WithLifecycleRepositories supplies the shared agreement command receipt
// store and the merchant admission fence. Wire before registering routes.
func (uc *UseCase) WithLifecycleRepositories(profiles repo.MerchantProfile, receipts repo.CommandReceipts) error {
	if profiles == nil || receipts == nil {
		return fmt.Errorf("agreement lifecycle requires merchant profiles and command receipts")
	}

	uc.merchantProfiles = profiles
	uc.commandReceipts = receipts
	return nil
}

// fenceAgreementParty shares the same mutation lock with the relevant
// existing capacity or merchant-admission gate. No external service is used.
func (uc *UseCase) fenceAgreementParty(ctx context.Context, tx repo.Tx, agreement model.Agreement) error {
	switch {
	case agreement.AgreementType == model.OrganizationalCreditGuaranteeAgreementType && agreement.BusinessPartnerID != nil:
		_, err := uc.guaranteeAccounts.Tx(tx).LockBusinessPartner(ctx, *agreement.BusinessPartnerID)
		return err

	case agreement.AgreementType == model.MerchantCooperationAgreementType && agreement.MerchantProfileID != nil && uc.merchantProfiles != nil:
		_, err := uc.merchantProfiles.Tx(tx).LockByID(ctx, *agreement.MerchantProfileID)
		return err

	default:
		return cerr.InternalError(fmt.Errorf("agreement has no configured party fence"))
	}
}

// validateAgreementLineage locks the party then validates the intended
// predecessor. Issuing/editing a draft does not change current governance.
func (uc *UseCase) validateAgreementLineage(ctx context.Context, tx repo.Tx, successor model.Agreement) error {
	if err := uc.fenceAgreementParty(ctx, tx, successor); err != nil {
		return err
	}

	_, err := governingPredecessor(ctx, uc.agreements.Tx(tx), successor)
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
		accounts, err := uc.guaranteeAccounts.Tx(tx).ListOrganizationalByBusinessPartner(
			ctx, *successor.BusinessPartnerID, successor.GuaranteedLimitCurrency,
		)
		if err != nil {
			return model.Agreement{}, fmt.Errorf("read legal guarantee commitments at cutover: %w", err)
		}

		// Lower capacity is lawful for new purchases only. Prior contracts
		// retain their signed guarantee; an overcommitted successor fails
		// closed in credit grant and checkout until obligations run down.
		if _, err := model.ComputeProjectedGuaranteeCapacity(
			successor.GuaranteedLimitMinor, successor.GuaranteedLimitCurrency, accounts, now, nil,
		); err != nil {
			return model.Agreement{}, fmt.Errorf("validate legal guarantee commitments at cutover: %w", err)
		}
	}

	if current != nil {
		if err := q.Supersede(ctx, current.ID, now); err != nil {
			return model.Agreement{}, fmt.Errorf("retire predecessor governance: %w", err)
		}
	}

	return q.UpdateStatus(ctx, successor.ID, model.ActiveAgreementStatus, &decisionID, now)
}

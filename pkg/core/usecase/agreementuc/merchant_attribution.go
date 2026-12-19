package agreementuc

import (
	"context"
	"errors"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/commandreceipt"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchant"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
)

func (uc *UseCase) prepareLifecycleActivation(ctx context.Context, input LifecycleInput, t lifecycleTransition) (merchant.MerchantRef, error) {
	_, found, err := commandreceipt.Read[Output](
		ctx,
		uc.pool,
		uc.commandReceipts,
		input.CommandID,
		"agreement."+t.action,
		input,
	)
	if err != nil || found {
		return merchant.MerchantRef{}, err
	}

	var agreement model.Agreement
	err = uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		q := uc.agreements.Conn(conn)
		var readErr error
		agreement, readErr = q.GetByID(ctx, input.AgreementID)
		return readErr
	})
	if err != nil || agreement.AgreementType != model.MerchantCooperationAgreementType ||
		agreement.Status != model.PendingAcceptanceAgreementStatus {
		return merchant.MerchantRef{}, err
	}

	return uc.prepareMerchantAttribution(ctx, agreement)
}

// prepareMerchantAttribution performs the remote call outside any transaction,
// then independently commits the authoritative observation even on a denial.
func (uc *UseCase) prepareMerchantAttribution(ctx context.Context, agreement model.Agreement) (merchant.MerchantRef, error) {
	const op = "agreementuc.UseCase.prepareMerchantAttribution"
	if agreement.MerchantProfileID == nil {
		return merchant.MerchantRef{}, cerr.Conflict(model.ErrMerchantAgreementAttributionUnconfirmed)
	}

	var profile model.MerchantProfile
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		q := uc.merchantProfiles.Conn(conn)
		var readErr error
		profile, readErr = q.GetByID(ctx, *agreement.MerchantProfileID)
		return readErr
	})
	if err != nil {
		return merchant.MerchantRef{}, err
	}

	if profile.ExternalMerchantID.IsZero() {
		return merchant.MerchantRef{}, cerr.Conflict(model.ErrMerchantAgreementAttributionUnconfirmed)
	}

	current, err := uc.merchantReference.GetMerchant(ctx, profile.ExternalMerchantID)
	if err != nil {
		if errors.Is(err, merchant.ErrReferenceNotFound) {
			return merchant.MerchantRef{}, cerr.Conflict(model.ErrMerchantAgreementAttributionUnconfirmed)
		}

		return merchant.MerchantRef{}, cerr.ExternalServiceUnavailable(fmt.Errorf("%s: read merchant reference: %w", op, err))
	}

	if current.MerchantID != profile.ExternalMerchantID || current.ContractingSubjectID.IsZero() ||
		current.AggregateVersion <= 0 || current.ObservedAt.IsZero() || !current.CommercialStatus.IsValid() {
		return merchant.MerchantRef{}, cerr.ExternalServiceUnavailable(merchant.ErrProtocolFailure)
	}

	err = uc.inTx(ctx, func(ctx context.Context, tx repo.Tx) error {
		return uc.requireCurrentMerchantVersion(ctx, tx, current)
	})
	if err != nil {
		return merchant.MerchantRef{}, err
	}

	if current.CommercialStatus != merchant.OperationalStatusActive {
		return merchant.MerchantRef{}, cerr.Conflict(errors.New("merchant is not commercially active"))
	}

	if err := model.RequireMerchantAgreementAttribution(agreement.PartySnapshot, current.MerchantID, current.ContractingSubjectID); err != nil {
		return merchant.MerchantRef{}, cerr.Conflict(err)
	}

	return current, nil
}

// requireMerchantAttribution is called with the party and Agreement already
// locked, in that order. The version fence is held until the command commits.
func (uc *UseCase) requireMerchantAttribution(ctx context.Context, tx repo.Tx, agreement model.Agreement, current merchant.MerchantRef) error {
	if agreement.MerchantProfileID == nil || current.MerchantID.IsZero() ||
		current.ContractingSubjectID.IsZero() || current.AggregateVersion <= 0 ||
		current.CommercialStatus != merchant.OperationalStatusActive {
		return cerr.Conflict(model.ErrMerchantAgreementAttributionUnconfirmed)
	}

	q := uc.merchantProfiles.Tx(tx)
	profile, err := q.GetByID(ctx, *agreement.MerchantProfileID)
	if err != nil {
		return err
	}

	if profile.ExternalMerchantID != current.MerchantID ||
		(profile.AggregateVersion == current.AggregateVersion && profile.ExternalSubjectID != nil &&
			*profile.ExternalSubjectID != current.ContractingSubjectID) {
		return cerr.Conflict(model.ErrMerchantAgreementAttributionMismatch)
	}

	if profile.AggregateVersion > current.AggregateVersion {
		return cerr.ExternalServiceUnavailable(repo.ErrStaleMerchantReference)
	}

	if err := uc.requireCurrentMerchantVersion(ctx, tx, current); err != nil {
		return err
	}

	if err := model.RequireMerchantAgreementAttribution(agreement.PartySnapshot, current.MerchantID, current.ContractingSubjectID); err != nil {
		return cerr.Conflict(err)
	}

	return nil
}

func (uc *UseCase) requireCurrentMerchantVersion(ctx context.Context, tx repo.Tx, current merchant.MerchantRef) error {
	const op = "agreementuc.UseCase.requireCurrentMerchantVersion"
	q := uc.merchantVersions.Tx(tx)
	floor, err := q.Observe(ctx, current.VersionObservation())
	if err != nil {
		return cerr.ExternalServiceUnavailable(fmt.Errorf("%s: lock reference version: %w", op, err))
	}

	if floor > current.AggregateVersion {
		return cerr.ExternalServiceUnavailable(repo.ErrStaleMerchantReference)
	}

	return nil
}

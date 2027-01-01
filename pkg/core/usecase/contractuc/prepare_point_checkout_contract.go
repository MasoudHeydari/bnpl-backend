package contractuc

import (
	"context"
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/model"
	paymentlimitsv1 "github.com/parstis/bnpl-backend/pkg/core/policy/staticpolicy/paymentlimits/v1"
	"github.com/parstis/bnpl-backend/pkg/core/repo"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/agreementuc"
	"github.com/parstis/bnpl-backend/pkg/core/usecase/merchantsettlementuc"
)

// PointContractPreparationSources are supplied by the trusted internal caller,
// not by a request DTO. ReadSettlementDestination needs authoritative pre-sale
// evidence for the verified merchant; channel admission is checked separately.
type PointContractPreparationSources struct {
	Review                    PointContractReviewSources
	Settlement                *merchantsettlementuc.UseCase
	ReadSettlementDestination func(context.Context, model.ExternalMerchantID) (model.SettlementDestinationReference, error)
}

// PreparePointCheckoutContract creates the first point-bound contract, freezes
// commercial terms, and attaches installments and the checkout link atomically.
// If initial cash is required, it persists the existing payment-attempt snapshot
// without submitting it. Neither this command nor replay opens public checkout
// or authorizes a Financial Core call.
func (uc *UseCase) PreparePointCheckoutContract(
	ctx context.Context,
	sources PointContractPreparationSources,
	input PointContractReviewInput,
) (CreateContractOutput, error) {
	return uc.preparePointCheckoutContract(
		ctx,
		sources,
		input,
		0,
		nil,
	)
}

func (uc *UseCase) preparePointCheckoutContract(
	ctx context.Context,
	sources PointContractPreparationSources,
	input PointContractReviewInput,
	activationRevision int64,
	confirm func(context.Context, repo.Tx, CreateContractOutput) error,
) (CreateContractOutput, error) {
	const op = "contractuc.UseCase.PreparePointCheckoutContract"

	if sources.Settlement == nil || sources.ReadSettlementDestination == nil {
		return CreateContractOutput{}, cerr.ServiceUnavailable(fmt.Errorf("%s: authoritative point settlement readiness is not configured", op))
	}

	var result CreateContractOutput
	var destination model.SettlementDestinationReference
	var legal agreementuc.PointActivationLegalObservation
	var scope model.MerchantPointPaymentLinkScope
	err := uc.withPointContractAssessment(
		ctx,
		sources.Review,
		input,
		func(ctx context.Context, channel model.SalesChannelSnapshot) error {
			if activationRevision > 0 {
				scope = model.MerchantPointPaymentLinkScope{
					MerchantProfileID: input.Checkout.MerchantProfileID, ExternalMerchantID: channel.ExternalMerchantID,
					AcceptancePointID: input.Checkout.AcceptancePointID,
				}
				var err error
				legal, err = uc.refreshFirstPointConfirmationLegal(ctx, sources.Review, scope, activationRevision, input.Checkout)
				if err != nil {
					return err
				}
			}

			observed, err := sources.ReadSettlementDestination(ctx, channel.ExternalMerchantID)
			if err != nil {
				return err
			}

			if !observed.IsValid() || observed.ObservedAt.After(uc.clock.Now().UTC()) {
				return cerr.ServiceUnavailable(fmt.Errorf("%s: invalid settlement destination observation", op))
			}

			destination = observed

			return nil
		},
		func(ctx context.Context, tx repo.Tx, assessment pointContractAssessment) error {
			if activationRevision > 0 {
				active := assessment.activatedEvidence
				if active == nil || active.Local.Point.LifecycleRevision != activationRevision {
					return pointCheckoutFinancialAdmissionUnavailable()
				}

				err := sources.Review.Agreements.RequireCurrentActivePointLegal(
					ctx,
					tx,
					scope,
					*active,
					legal,
				)
				if err != nil {
					return err
				}
			}

			if !pointActivationDestinationMatches(assessment.activatedDestination, destination) {
				return cerr.Conflict(fmt.Errorf("%s: settlement destination changed since point activation", op))
			}

			prepared, err := uc.persistPreparedPointContract(
				ctx,
				tx,
				sources,
				input,
				assessment,
				destination,
			)
			if err != nil {
				return err
			}

			if confirm != nil {
				if err := confirm(ctx, tx, prepared); err != nil {
					return err
				}
			}

			result = prepared

			return nil
		},
	)
	if err != nil {
		return CreateContractOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	uc.observePreparedContract(ctx, result.Contract, result.Result)

	return result, nil
}

// refreshFirstPointConfirmationLegal captures local publication evidence in a
// short transaction before reusing the authoritative legal reader outside it.
func (uc *UseCase) refreshFirstPointConfirmationLegal(
	ctx context.Context,
	sources PointContractReviewSources,
	scope model.MerchantPointPaymentLinkScope,
	revision int64,
	source model.PointCheckoutSource,
) (agreementuc.PointActivationLegalObservation, error) {
	var local agreementuc.PointLinkPublicationEvidence
	err := uc.pool.Conn(ctx, func(ctx context.Context, conn repo.Conn) error {
		return conn.Tx(ctx, func(ctx context.Context, tx repo.Tx) error {
			sessionsQ := uc.checkoutSession.Tx(tx)
			planReader, ok := sessionsQ.(repo.PointCheckoutPlanTxQueryer)
			if !ok {
				return pointCheckoutFinancialAdmissionUnavailable()
			}

			selected, err := planReader.ReadPointCheckoutPlan(ctx, source)
			if err != nil {
				return err
			}

			local, err = sources.Agreements.LockPointLinkPublicationEvidence(
				ctx,
				tx,
				sources.Annex,
				scope,
				sources.ReadActivation,
				selected,
			)
			// Classify a business rejection inside the transaction, before the
			// connection adapter maps unknown errors to INTERNAL_ERROR.
			return pointLegalAdmissionError(err)
		})
	})
	if err != nil {
		return agreementuc.PointActivationLegalObservation{}, err
	}

	if local.Local.Point.LifecycleRevision != revision {
		return agreementuc.PointActivationLegalObservation{}, pointCheckoutFinancialAdmissionUnavailable()
	}

	return sources.Agreements.RefreshActivePointLegal(ctx, scope, local)
}

func (uc *UseCase) persistPreparedPointContract(
	ctx context.Context,
	tx repo.Tx,
	sources PointContractPreparationSources,
	input PointContractReviewInput,
	assessment pointContractAssessment,
	destination model.SettlementDestinationReference,
) (CreateContractOutput, error) {
	const op = "contractuc.UseCase.persistPreparedPointContract"

	sessionsQ := uc.checkoutSession.Tx(tx)
	pointQ, ok := sessionsQ.(repo.CheckoutSessionPointTxQueryer)
	if !ok {
		return CreateContractOutput{}, cerr.InternalError(fmt.Errorf("%s: point checkout storage unavailable", op))
	}

	stored, err := pointQ.ReadLockedPointCheckoutTerms(ctx, input.Checkout)
	if err != nil {
		return CreateContractOutput{}, err
	}

	contractsQ := uc.contract.Tx(tx)
	if stored.ContractID != nil {
		return uc.replayPreparedPointContract(ctx, tx, *stored.ContractID, assessment)
	}

	a := assessment.allocation
	now := uc.clock.Now().UTC()
	if err := validateAllocationForContract(input.Checkout.CustomerID, a, now); err != nil {
		return CreateContractOutput{}, err
	}

	if assessment.plan.InitialPaymentRequired {
		if err := paymentlimitsv1.ValidateAmount(a.Currency, assessment.PayableNow); err != nil {
			return CreateContractOutput{}, err
		}
	}

	principal := assessment.plan.ReceivableAmountMinor
	if assessment.plan.InitialPaymentRequired {
		principal = a.ApprovedFinancedAmountMinor
	}

	contract, created, err := contractsQ.Create(
		ctx,
		a.DecisionID,
		a.CheckoutKey,
		a.CustomerID,
		assessment.CreditAccount,
		a.MerchantProfileID,
		nil,
		model.PaymentLinkPurchaseChannel,
		a.CreditKind,
		a.FinancingPlanVersionID,
		a.FinancingPlanCode,
		a.AgreementFreeze(),
		a.Currency,
		a.RequestedAmountMinor,
		a.ApprovedFinancedAmountMinor,
		a.UpfrontAmountMinor,
		a.InstallmentCount,
		assessment.PayableNow,
		principal,
		model.PaymentPendingContractStatus,
		a.ExpiresAt,
		now,
		now,
	)
	if err != nil {
		return CreateContractOutput{}, err
	}

	if !created {
		if !assessment.owner.IsZero() {
			pending, err := contractsQ.GetPaymentPendingByCreditOwnerID(ctx, assessment.owner)
			if err == nil {
				return CreateContractOutput{}, personCreditPurchaseInProgressError(pending.ID)
			}

			if !cerr.IsCode(err, cerr.CodeResourceNotFound) {
				return CreateContractOutput{}, err
			}
		}

		return CreateContractOutput{}, cerr.Conflict(fmt.Errorf("%s: another contract occupies the checkout or credit account", op))
	}

	err = sources.Settlement.FreezePointOriginationTx(
		ctx,
		tx,
		contract,
		merchantsettlementuc.PointOriginationSources{
			Checkout: pointQ, Agreements: sources.Review.Agreements, Annex: sources.Review.Annex,
		},
	)
	if err != nil {
		return CreateContractOutput{}, err
	}

	installmentsQ := uc.installment.Tx(tx)
	attached, err := installmentsQ.AttachContractToOfferedByDecisionID(ctx, a.DecisionID, contract.ID, now)
	if err != nil {
		return CreateContractOutput{}, err
	}

	if attached != int64(a.InstallmentCount) {
		return CreateContractOutput{}, cerr.InternalError(fmt.Errorf("%s: not all offered installments were attached", op))
	}

	prepared := CreateContractOutput{
		Contract: contract, Result: CreateContractResultCreated, PaymentRequired: assessment.plan.InitialPaymentRequired,
	}
	if prepared.PaymentRequired {
		attemptsQ := uc.paymentAttempt.Tx(tx)
		chargesQ := uc.installmentCharge.Tx(tx)
		firstCharges, err := chargesQ.ListByInstallmentIDs(ctx, []model.InstallmentID{assessment.first.ID})
		if err != nil {
			return CreateContractOutput{}, err
		}

		attempt, err := uc.ensureCheckoutPaymentAttemptInTx(
			ctx,
			attemptsQ,
			CreateContractInput{
				DecisionID:        a.DecisionID,
				ExternalSubjectID: input.Subject,
				linkSession:       model.CheckoutSession{PublicToken: stored.PublicToken, ReturnURL: stored.ReturnURL},
			},
			contract,
			assessment.first,
			firstCharges,
			now,
		)
		if err != nil {
			return CreateContractOutput{}, err
		}

		prepared.PaymentAttempt = attempt

		auditQ := uc.outbox.Tx(tx)
		err = uc.insertCreatePaymentPendingAuditOutbox(ctx, auditQ, createPaymentPendingAuditFacts{
			ExternalSubjectID: input.Subject, Contract: contract, PaymentAttempt: attempt,
			Installments: assessment.installments, InstallmentCharges: firstCharges,
		}, now)
		if err != nil {
			return CreateContractOutput{}, err
		}
	}

	err = pointQ.AttachPointCheckoutContract(
		ctx,
		input.Checkout,
		a.DecisionID,
		contract.ID,
		destination,
	)
	if err != nil {
		return CreateContractOutput{}, err
	}

	return prepared, nil
}

// A retry never regenerates a payment attempt, changes the contract or calls
// Financial Core. Recovery of already dispatched work belongs to its saga.
func (uc *UseCase) replayPreparedPointContract(
	ctx context.Context,
	tx repo.Tx,
	id model.ContractID,
	assessment pointContractAssessment,
) (CreateContractOutput, error) {
	const op = "contractuc.UseCase.replayPreparedPointContract"

	contractsQ := uc.contract.Tx(tx)
	contract, err := contractsQ.GetByID(ctx, id)
	if err != nil {
		return CreateContractOutput{}, err
	}

	if contract.PointCheckoutSessionID == nil || *contract.PointCheckoutSessionID != assessment.DecisionSource.Checkout.SessionID ||
		contract.DecisionID != assessment.DecisionSource.DecisionID ||
		contract.CustomerID != assessment.DecisionSource.Checkout.CustomerID ||
		contract.Status != model.PaymentPendingContractStatus {
		return CreateContractOutput{}, cerr.Conflict(fmt.Errorf("%s: contract is not the exact pending checkout commitment", op))
	}

	result := CreateContractOutput{
		Result: CreateContractResultAlreadyExists, Contract: contract, PaymentRequired: assessment.plan.InitialPaymentRequired,
	}
	if result.PaymentRequired {
		attemptsQ := uc.paymentAttempt.Tx(tx)
		attempt, err := attemptsQ.GetByContractIDAndPurposeWithItems(
			ctx, contract.ID, model.CheckoutFirstInstallmentFinancialCorePaymentPurpose,
		)
		if err != nil {
			return CreateContractOutput{}, err
		}

		result.PaymentAttempt = attempt
	}

	return result, nil
}

// A local pending row or frozen quote is not admission to Financial Core.
// Point financial work requires a separately committed confirmation claim.
func pointCheckoutFinancialAdmissionUnavailable() error {
	const op = "contractuc.pointCheckoutFinancialAdmissionUnavailable"

	return cerr.ServiceUnavailable(fmt.Errorf("%s: point checkout financial admission is unavailable", op))
}

// pointActivationDestinationMatches keeps legacy internal preparations on the
// existing read path, while a live publication can never retarget the Point.
func pointActivationDestinationMatches(pinned *model.SettlementDestinationReference, observed model.SettlementDestinationReference) bool {
	return pinned == nil || pinned.IsValid() && observed.IsValid() &&
		pinned.ID == observed.ID && pinned.Version == observed.Version && !observed.ObservedAt.Before(pinned.ObservedAt)
}

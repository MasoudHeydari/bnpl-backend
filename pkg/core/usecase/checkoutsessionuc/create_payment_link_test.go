package checkoutsessionuc

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	extcustomer "github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/mock"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

func TestPaymentLinkCheckoutIdentityBoundsAndScopes(t *testing.T) {
	t.Parallel()

	customerID := model.CustomerID(uuid.New())
	rootID := model.MerchantPaymentLinkID(uuid.New())
	longPrefix := strings.Repeat("x", maxPaymentLinkIdempotencyKeyLength-1)
	first := paymentLinkCheckoutIdentity(customerID, rootID, longPrefix+"1")
	require.Len(t, first, len(paymentLinkIdempotencyPrefix)+64)
	require.LessOrEqual(t, len(first), model.MaxCheckoutSessionMerchantOrderIDLength)
	require.Equal(t, first, paymentLinkCheckoutIdentity(customerID, rootID, longPrefix+"1"))
	require.NotEqual(t, first, paymentLinkCheckoutIdentity(customerID, rootID, longPrefix+"2"))
	require.NotEqual(t, first, paymentLinkCheckoutIdentity(model.CustomerID(uuid.New()), rootID, longPrefix+"1"))
	require.NotEqual(t, first, paymentLinkCheckoutIdentity(customerID, model.MerchantPaymentLinkID(uuid.New()), longPrefix+"1"))
}

func TestPaymentLinkCheckoutClientKeyValidation(t *testing.T) {
	t.Parallel()

	id := model.MerchantPaymentLinkID(uuid.New())
	input := CreateFromPaymentLinkInput{
		Link: model.MerchantPaymentLink{
			ID: id, RootLinkID: id, PurchaseChannel: model.PaymentLinkPurchaseChannel,
		},
		RequestedAmountMinor: 100,
		Currency:             model.IRRCurrency,
		ExternalSubjectID:    model.ExternalSubjectID(uuid.New()),
	}

	for _, tc := range []struct {
		name  string
		value string
		valid bool
	}{
		{name: "missing", value: " \t "},
		{name: "excess", value: strings.Repeat("x", maxPaymentLinkIdempotencyKeyLength+1)},
		{name: "boundary", value: strings.Repeat("x", maxPaymentLinkIdempotencyKeyLength), valid: true},
		{name: "normalization", value: " \t key-1  ", valid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input.IdempotencyKey = tc.value
			err := input.validate()
			if tc.valid {
				require.NoError(t, err)
				return
			}

			requireCerr(t, err, cerr.CodeInvalidArgument, "error.idempotency_key_required_supported_length")
		})
	}
}

func TestPaymentLinkCheckoutRequiresCurrentSubjectEvidence(t *testing.T) {
	t.Parallel()

	h, input, customer, _ := paymentLinkReplayFixture(t)
	resolver := mock.NewCustomerSubjectResolver(t)
	h.uc.customerSubjectResolver = resolver
	resolver.EXPECT().ResolveBySubject(
		h.ctx,
		extcustomer.ResolveBySubjectInput{SubjectID: customer.ExternalSubjectID},
	).Return(extcustomer.ResolveBySubjectOutput{
		ExternalCustomerID: customer.ExternalCustomerID,
		Status:             extcustomer.ActiveStatus,
	}, nil).Once()

	_, err := h.uc.CreateFromPaymentLink(h.ctx, input)
	require.ErrorIs(t, err, extcustomer.ErrVerifiedEvidenceRequired)
}

func TestPaymentLinkCheckoutExactReplayAndConflict(t *testing.T) {
	t.Parallel()

	h, input, customer, session := paymentLinkReplayFixture(t)
	h.expectPool(0, 3)
	const person = "1234509876"
	resolver := mock.NewCustomerSubjectResolver(t)
	resolver.EXPECT().ResolveBySubject(h.ctx, extcustomer.ResolveBySubjectInput{SubjectID: customer.ExternalSubjectID}).
		Return(extcustomer.ResolveBySubjectOutput{
			ExternalCustomerID: customer.ExternalCustomerID,
			Status:             extcustomer.ActiveStatus,
			NationalCode:       new(person),
		}, nil).Times(3)
	h.uc.customerSubjectResolver = resolver
	h.merchantTx.EXPECT().GetByID(h.ctx, h.merchantPID).
		Return(model.MerchantProfile{ID: h.merchantPID, Jurisdiction: customer.Jurisdiction}, nil).Times(3)
	h.customerTx.EXPECT().EnsureExists(
		h.ctx,
		customer.ExternalSubjectID,
		customer.ExternalCustomerID,
		customer.Jurisdiction,
		model.ActiveCustomerStatus,
		h.now,
		h.now,
		person,
	).Return(customer, false, nil).Times(3)
	h.sessionTx.EXPECT().GetByMerchantIdempotencyKey(h.ctx, h.merchantPID, session.IdempotencyKey).
		Return(session, nil).Times(3)

	input.IdempotencyKey = "  " + input.IdempotencyKey + "\t "
	got, err := h.uc.CreateFromPaymentLink(h.ctx, input)
	require.NoError(t, err)
	require.Equal(t, CreateResultAlreadyExists, got.Result)
	require.Equal(t, session.ID, got.Session.ID)

	input.RequestedAmountMinor++
	_, err = h.uc.CreateFromPaymentLink(h.ctx, input)
	requireCerr(t, err, cerr.CodeIdempotencyConflict, "error.idempotency_key_conflicts_with_an_existing_request")

	input.RequestedAmountMinor--
	input.Currency = model.USDCurrency
	_, err = h.uc.CreateFromPaymentLink(h.ctx, input)
	requireCerr(t, err, cerr.CodeIdempotencyConflict, "error.idempotency_key_conflicts_with_an_existing_request")
}

func TestPaymentLinkCheckoutConflictRecoveryReadsCommittedIdentity(t *testing.T) {
	t.Parallel()

	h, input, customer, session := paymentLinkReplayFixture(t)
	h.expectPool(3, 0)
	h.peekSessionByKey = &session
	h.customerCQ.EXPECT().GetByExternalCustomerID(h.ctx, customer.ExternalCustomerID).Return(customer, nil).Times(3)
	resolved := paymentLinkResolvedCustomer{ExternalCustomerID: customer.ExternalCustomerID}

	got, err := h.uc.replayPaymentLinkAfterConflict(h.ctx, input, resolved, customer)
	require.NoError(t, err)
	require.Equal(t, CreateResultAlreadyExists, got.Result)
	require.Equal(t, session.ID, got.Session.ID)

	rotated := input
	rotated.Link.ID = model.MerchantPaymentLinkID(uuid.New())
	_, err = h.uc.replayPaymentLinkAfterConflict(h.ctx, rotated, resolved, customer)
	requireCerr(t, err, cerr.CodeIdempotencyConflict, "error.idempotency_key_conflicts_with_an_existing_request")

	claimed := customer
	claimed.CreditOwnerID = model.CreditOwnerID(uuid.New())
	_, err = h.uc.replayPaymentLinkAfterConflict(h.ctx, input, resolved, claimed)
	requireCerr(t, err, cerr.CodeForbidden, "error.checkout_customer_identity_conflict")
}

func TestPaymentLinkCheckoutDoesNotReplayAnUnrelatedConflict(t *testing.T) {
	t.Parallel()

	h, input, customer, _ := paymentLinkReplayFixture(t)
	h.expectPool(0, 1)
	h.merchantTx.EXPECT().GetByID(h.ctx, h.merchantPID).
		Return(model.MerchantProfile{ID: h.merchantPID, Jurisdiction: customer.Jurisdiction}, nil).Once()
	identityConflict := cerr.Conflict(errors.New("synthetic immutable customer identity conflict"))
	h.customerTx.EXPECT().EnsureExists(
		h.ctx,
		customer.ExternalSubjectID,
		customer.ExternalCustomerID,
		customer.Jurisdiction,
		model.ActiveCustomerStatus,
		h.now,
		h.now,
		"1234509876",
	).Return(model.CustomerProfile{}, false, identityConflict).Once()

	_, err := h.uc.createOrReplayPaymentLink(h.ctx, input, paymentLinkResolvedCustomer{
		ExternalCustomerID: customer.ExternalCustomerID,
		NationalCode:       "1234509876",
	}, nil)
	require.ErrorIs(t, err, identityConflict)
}

func paymentLinkReplayFixture(t *testing.T) (*harness, CreateFromPaymentLinkInput, model.CustomerProfile, model.CheckoutSession) {
	t.Helper()

	h := newHarness(t)
	linkID := model.MerchantPaymentLinkID(uuid.New())
	customer := model.CustomerProfile{
		ID: h.customerID, CreditOwnerID: model.CreditOwnerID(uuid.New()),
		Jurisdiction: model.IRJurisdiction, ExternalCustomerID: h.profileID,
		ExternalSubjectID: model.ExternalSubjectID(uuid.New()),
	}
	input := CreateFromPaymentLinkInput{
		Link: model.MerchantPaymentLink{
			ID: linkID, RootLinkID: linkID, PurchaseChannel: model.PaymentLinkPurchaseChannel,
			MerchantProfileID: h.merchantPID, MerchantOutletID: h.branchID,
			Status: model.ActiveMerchantPaymentLinkStatus,
		},
		RequestedAmountMinor: 100,
		Currency:             model.IRRCurrency,
		IdempotencyKey:       "checkout-1",
		ExternalSubjectID:    customer.ExternalSubjectID,
	}
	session := h.session(func(s *model.CheckoutSession) {
		s.PurchaseChannel = model.PaymentLinkPurchaseChannel
		s.Origin = model.InternalCheckoutSessionOrigin
		s.MerchantPaymentLinkID = &linkID
		s.RequestedAmountMinor = input.RequestedAmountMinor
		s.Currency = input.Currency
		s.IdempotencyKey = paymentLinkCheckoutIdentity(h.customerID, linkID, input.IdempotencyKey)
		s.MerchantOrderID = s.IdempotencyKey
	})

	return h, input, customer, session
}

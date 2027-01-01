//go:build production

package config

import (
	"errors"
	"io"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/creditassessment"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/external/notification"

	"github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
)

var errFakeProviderNotCompiled = errors.New("fake provider is not compiled into the production binary")

func newCustomerFake(_ string) (customer.ReferenceResolver, error) {
	return nil, errFakeProviderNotCompiled
}

func newIdentityOrganizationFake(_ string) (identityorg.OrganizationClient, error) {
	return nil, errFakeProviderNotCompiled
}

func newMerchantFake(_ string) (MerchantClients, error) {
	return MerchantClients{}, errFakeProviderNotCompiled
}

func newCreditAssessmentFake(_ string, _ clock.Clock) (creditassessment.Client, error) {
	return nil, errFakeProviderNotCompiled
}

func newNotificationFake(_ string, _ clock.Clock) (notification.Submitter, io.Closer, error) {
	return nil, nil, errFakeProviderNotCompiled
}

func newFinancialCoreFake(_ ExternalFinancialCoreFake, _ clock.Clock, _, _ string) (FinancialCoreFakeClient, error) {
	return nil, errFakeProviderNotCompiled
}

func newMerchantSettlementFake(_ clock.Clock, _ FakeSettlementEntitlements, _ string) (merchantsettlement.Client, error) {
	return nil, errFakeProviderNotCompiled
}

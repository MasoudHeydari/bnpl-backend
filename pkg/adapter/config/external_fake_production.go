//go:build production

package config

import (
	"errors"
	"io"

	botmessageadapter "github.com/parstis/bnpl-backend/pkg/adapter/external/botmessage"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/creditassessment"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/external/notification"

	"github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
)

var errFakeProviderNotCompiled = errors.New("fake provider is not compiled into the production binary")

func newCustomerFake(_ string) (customer.Resolver, error) {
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

func newBotMessagingFake() (*botmessageadapter.Manager, error) {
	return nil, errFakeProviderNotCompiled
}

func newNotificationFake(_ clock.Clock, _ string) (notification.Submitter, io.Closer, error) {
	return nil, nil, errFakeProviderNotCompiled
}

func newFinancialCoreFake(_ ExternalFinancialCoreFake, _ clock.Clock) (FinancialCoreFakeClient, error) {
	return nil, errFakeProviderNotCompiled
}

func newMerchantSettlementFake(clk clock.Clock, outcome string, entitlements FakeSettlementEntitlements) (merchantsettlement.Client, error) {
	return nil, errFakeProviderNotCompiled
}

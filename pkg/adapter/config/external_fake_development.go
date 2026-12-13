//go:build development

package config

import (
	"io"

	botmessageadapter "github.com/parstis/bnpl-backend/pkg/adapter/external/botmessage"
	botmessagefake "github.com/parstis/bnpl-backend/pkg/adapter/external/botmessage/fake"
	creditassessmentfake "github.com/parstis/bnpl-backend/pkg/adapter/external/creditassessment/fake"
	customerfake "github.com/parstis/bnpl-backend/pkg/adapter/external/customer/fake"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/financialcorefake"
	identityorgfake "github.com/parstis/bnpl-backend/pkg/adapter/external/identityorg/fake"
	merchantfake "github.com/parstis/bnpl-backend/pkg/adapter/external/merchant/fake"
	merchantsettlementfake "github.com/parstis/bnpl-backend/pkg/adapter/external/merchantsettlement/fake"
	notificationfake "github.com/parstis/bnpl-backend/pkg/adapter/external/notification/fake"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/creditassessment"
	"github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/external/notification"
)

func newCustomerFake(path string) (customer.Resolver, error) {
	client, err := customerfake.New(path)
	if err != nil {
		return nil, err
	}

	return client, nil
}

func newIdentityOrganizationFake(path string) (identityorg.OrganizationClient, error) {
	client, err := identityorgfake.New(path)
	if err != nil {
		return nil, err
	}

	return client, nil
}

func newMerchantFake(path string) (MerchantClients, error) {
	client, err := merchantfake.New(path)
	if err != nil {
		return MerchantClients{}, err
	}

	return MerchantClients{Reference: client, LegalReference: client}, nil
}

func newCreditAssessmentFake(path string, clk clock.Clock) (creditassessment.Client, error) {
	client, err := creditassessmentfake.New(path, clk)
	if err != nil {
		return nil, err
	}

	return client, nil
}

func newBotMessagingFake() (*botmessageadapter.Manager, error) {
	return botmessageadapter.NewManager(botmessagefake.New())
}

func newNotificationFake(clk clock.Clock, outcome string) (notification.Submitter, io.Closer, error) {
	client, err := notificationfake.New(clk, notificationfake.Outcome(outcome))
	if err != nil {
		return nil, nil, err
	}

	return client, client, nil
}

func newFinancialCoreFake(cfg ExternalFinancialCoreFake, clk clock.Clock) (FinancialCoreFakeClient, error) {
	client, err := financialcorefake.New(financialcorefake.Config(cfg), clk)
	if err != nil {
		return nil, err
	}

	return client, nil
}

func newMerchantSettlementFake(clk clock.Clock, outcome string, entitlements FakeSettlementEntitlements) (merchantsettlement.Client, error) {
	client, err := merchantsettlementfake.NewConfigured(clk, outcome, entitlements)
	if err != nil {
		return nil, err
	}

	return client, nil
}

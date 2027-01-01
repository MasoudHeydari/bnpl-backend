//go:build development

package config

import (
	"io"

	creditassessmentfake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/creditassessment/fake"
	customerfake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/customer/fake"
	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	merchantsettlementfake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/merchantsettlement/fake"
	identityorgfake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/identityorg/fake"
	merchantfake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/merchant/fake"
	notificationfake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/notification/fake"

	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/creditassessment"
	"github.com/parstis/bnpl-backend/pkg/core/external/customer"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/external/notification"
)

func newCustomerFake(path string) (customer.ReferenceResolver, error) {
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

	return MerchantClients{Reference: client, SalesChannels: client, LegalReference: client}, nil
}

func newCreditAssessmentFake(path string, clk clock.Clock) (creditassessment.Client, error) {
	client, err := creditassessmentfake.New(path, clk)
	if err != nil {
		return nil, err
	}

	return client, nil
}

func newNotificationFake(path string, clk clock.Clock) (notification.Submitter, io.Closer, error) {
	client, err := notificationfake.NewFromFile(path, clk)
	if err != nil {
		return nil, nil, err
	}

	return client, client, nil
}

func newFinancialCoreFake(cfg ExternalFinancialCoreFake, clk clock.Clock, path, defaultProvider string) (FinancialCoreFakeClient, error) {
	client, err := financialcorefake.NewWithFixtures(
		financialcorefake.Config{
			PaymentBaseURL:      cfg.PaymentBaseURL,
			CancellationOutcome: cfg.CancellationOutcome,
			InstallmentTTL:      cfg.InstallmentTTL,
		},
		clk,
		path,
		defaultProvider,
	)
	if err != nil {
		return nil, err
	}

	return client, nil
}

func newMerchantSettlementFake(clk clock.Clock, entitlements FakeSettlementEntitlements, path string) (merchantsettlement.Client, error) {
	client, err := merchantsettlementfake.NewWithFixtures(clk, "", entitlements, path)
	if err != nil {
		return nil, err
	}

	return client, nil
}

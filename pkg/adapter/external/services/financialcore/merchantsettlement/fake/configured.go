//go:build development

package fake

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fakerules"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
)

// EntitlementValidator verifies the Financial Core recognition shared with
// checkout. It must not access BNPL persistence or any external transport.
type EntitlementValidator interface {
	ValidateSettlementEntitlement(merchantID, entitlementID, currency string, amount int64) error
}

// NewConfigured constructs the local provider. A blank outcome acknowledges
// instructions without producing a terminal monetary result.
func NewConfigured(clk clock.Clock, outcome string, validator EntitlementValidator) (*Client, error) {
	const op = "fake.NewConfigured"

	if clk == nil || validator == nil {
		return nil, fmt.Errorf("%s: clock and entitlement validator are required", op)
	}

	status := merchantsettlement.Status(outcome)
	switch status {
	case "":
		status = merchantsettlement.StatusAccepted

	case merchantsettlement.StatusAccepted, merchantsettlement.StatusSucceeded, merchantsettlement.StatusFailed, merchantsettlement.StatusCanceled:

	default:
		return nil, fmt.Errorf("%s: unsupported settlement outcome", op)
	}

	return &Client{
		validator:       validator,
		executedSources: make(map[settlementSource]string),
		payouts:         make(map[string]int64),
		clock:           clk,
		outcome:         status,
		byKey:           make(map[string]record),
		byID:            make(map[string]string),
		recoveries:      make(map[string]recovery),
		recoveriesByID:  make(map[string]string),
	}, nil
}

// NewWithFixtures enables RPC-aware outcomes while retaining settlement authority
// and exact replay through the local state store.
func NewWithFixtures(clk clock.Clock, outcome string, validator EntitlementValidator, fixturesFile string) (*Client, error) {
	client, err := NewConfigured(clk, outcome, validator)
	if err != nil {
		return nil, err
	}

	if fixturesFile != "" {
		client.rules, err = fakerules.Load(fixturesFile)
		if err != nil {
			return nil, fmt.Errorf("fake.NewWithFixtures: %w", err)
		}
	}

	return client, nil
}

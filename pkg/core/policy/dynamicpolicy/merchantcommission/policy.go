package merchantcommission

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// Evaluation is the commission rate selected for a purchase.
type Evaluation struct {
	RateBPS       model.RateBPS         `json:"rate_bps"`
	Currency      model.Currency        `json:"currency"`
	Channel       model.PurchaseChannel `json:"purchase_channel"`
	UsedDefault   bool                  `json:"used_default"`
	PolicyVersion string                `json:"policy_version"`
}

// Evaluator computes merchant commission for a purchase channel.
type Evaluator interface {
	Evaluate(model.PurchaseChannel) (Evaluation, error)
}

// Policy is an immutable merchant commission evaluator.
type Policy struct {
	configuration Configuration
	version       string
}

// Configuration returns the bound commercial terms.
func (p Policy) Configuration() Configuration { return p.configuration }

// Evaluate selects the rate for the given purchase channel.
//
// When channel_rates contains the channel, that explicit rate is used
// (including zero). Otherwise default_rate_bps applies.
func (p Policy) Evaluate(channel model.PurchaseChannel) (Evaluation, error) {
	const op = "merchantcommission.Policy.Evaluate"

	if !channel.IsValid() {
		return Evaluation{}, fmt.Errorf("%s: unknown purchase channel %q", op, channel)
	}

	rate, usedDefault := p.configuration.DefaultRateBPS, true
	if explicit, ok := p.configuration.ChannelRates[string(channel)]; ok {
		rate = explicit
		usedDefault = false
	}

	return Evaluation{
		RateBPS:       rate,
		Currency:      p.configuration.Currency,
		Channel:       channel,
		UsedDefault:   usedDefault,
		PolicyVersion: p.version,
	}, nil
}

//go:build development

package bootstrap

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"time"

	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	notificationfake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/notification/fake"
	"github.com/parstis/bnpl-backend/pkg/adapter/restful/devcontrol"
)

// A listener is prepared before workers start. Run owns its lifetime and closes
// it before releasing the fake clients and their configured Kafka publisher.
func (a *App) newDevelopmentSimulatorHTTPServer() (httpServer, net.Listener, error) {
	const op = "bootstrap.App.newDevelopmentSimulatorHTTPServer"

	settings, err := a.Config.DevelopmentControlSettings()
	if err != nil {
		return nil, nil, fmt.Errorf("%s: validate simulator settings: %w", op, err)
	}

	if !settings.Enabled {
		return nil, nil, nil
	}

	notifications, ok := a.External.NotificationSubmitter.(*notificationfake.Client)
	if !ok {
		return nil, nil, fmt.Errorf("%s: active notification client must be the configured fake", op)
	}

	payments, ok := a.External.CheckoutPaymentClient.(*financialcorefake.Client)
	if !ok {
		return nil, nil, fmt.Errorf("%s: active checkout payment client must be the configured fake", op)
	}

	handler, err := devcontrol.New(
		devcontrol.Config{
			Address:       settings.ListenAddress,
			Token:         settings.Token,
			OTPTemplateID: a.Config.Usecases.CheckoutSession.EffectiveOTPTemplateID(),
			PaymentTopic:  a.Config.PaymentResultsTopic(),
		},
		notifications,
		payments,
		a.Infrastructure.Publisher,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: construct simulator handler: %w", op, err)
	}

	listenAddress, err := netip.ParseAddrPort(settings.ListenAddress)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: parse validated simulator address: %w", op, err)
	}

	listener, err := net.ListenTCP("tcp", net.TCPAddrFromAddrPort(listenAddress))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: bind simulator listener: %w", op, err)
	}

	return &stdHTTPServer{
		srv: &http.Server{
			Addr:              settings.ListenAddress,
			Handler:           handler,
			ReadHeaderTimeout: 2 * time.Second,
			ReadTimeout:       5 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       15 * time.Second,
			MaxHeaderBytes:    4096,
		},
	}, listener, nil
}

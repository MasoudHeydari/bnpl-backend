//go:build production

package bootstrap

import (
	"fmt"
	"net"
)

func (a *App) newDevelopmentSimulatorHTTPServer() (httpServer, net.Listener, error) {
	const op = "bootstrap.App.newDevelopmentSimulatorHTTPServer"

	if a.Config.Runtime.DevelopmentControl.Enabled {
		return nil, nil, fmt.Errorf("%s: development control is unavailable in production builds", op)
	}

	return nil, nil, nil
}

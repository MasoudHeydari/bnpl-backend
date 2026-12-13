//go:build integration || e2e

package gotenbergfixture

import (
	"context"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	defaultImage = "docker.arvancloud.ir/gotenberg/gotenberg:8.20.1"
	rendererPort = "3000/tcp"
)

// Start runs a disposable renderer and returns its ready HTTP endpoint.
func Start(t *testing.T) string {
	t.Helper()

	image := strings.TrimSpace(os.Getenv("INTEGRATION_GOTENBERG_IMAGE"))
	if image == "" {
		image = defaultImage
	}

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()

	renderer, err := testcontainers.Run(
		ctx,
		image,
		testcontainers.WithExposedPorts(rendererPort),
		testcontainers.WithHostConfigModifier(bindLoopback),
		testcontainers.WithEnv(map[string]string{
			"CHROMIUM_ALLOW_LIST":         "^file:///tmp/|^data:|^about:blank$",
			"API_DISABLE_DOWNLOAD_FROM":   "true",
			"WEBHOOK_DISABLE":             "true",
			"CHROMIUM_DISABLE_JAVASCRIPT": "true",
			"LIBREOFFICE_DISABLE_ROUTES":  "true",
			"API_BODY_LIMIT":              "15MB",
		}),
		testcontainers.WithWaitStrategy(
			wait.ForHTTP("/health").WithPort(rendererPort).WithStartupTimeout(2*time.Minute),
		),
	)
	testcontainers.CleanupContainer(t, renderer)
	require.NoError(t, err, "start isolated Gotenberg fixture")

	port, err := renderer.MappedPort(ctx, rendererPort)
	require.NoError(t, err)

	endpoint := "http://" + net.JoinHostPort("127.0.0.1", port.Port())
	t.Logf("Isolated Gotenberg ready: %s (%s)", endpoint, renderer.GetContainerID()[:12])

	return endpoint
}

func bindLoopback(hostConfig *container.HostConfig) {
	hostConfig.PortBindings = network.PortMap{
		network.MustParsePort(rendererPort): {{
			HostIP:   netip.MustParseAddr("127.0.0.1"),
			HostPort: "0",
		}},
	}
}

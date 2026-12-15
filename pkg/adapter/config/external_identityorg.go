package config

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"google.golang.org/grpc"

	identityorgext "github.com/parstis/bnpl-backend/pkg/adapter/external/services/identityorg"
	identityorggrpc "github.com/parstis/bnpl-backend/pkg/adapter/external/services/identityorg/grpc"
	identityorgnoop "github.com/parstis/bnpl-backend/pkg/adapter/external/services/identityorg/noop"
	"github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/grpcclient"
	"github.com/parstis/bnpl-backend/pkg/core/circuitbreaker"
	"github.com/parstis/bnpl-backend/pkg/core/external/identityorg"
	"github.com/parstis/bnpl-backend/pkg/core/log"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

// ExternalIdentityOrganization configures the Identity Service organization
// reference integration used to validate business partners.
//
// An empty provider selects the fail-closed noop client, which reports every
// organization as not found.
type ExternalIdentityOrganization struct {
	// Fake configures the development-only fixture-backed provider.
	Fake ExternalFake `yaml:"fake"`

	// Provider selects the Identity organization client: noop, grpc, or fake.
	Provider string `yaml:"provider"`

	// Noop contains configuration for the noop provider.
	Noop ExternalIdentityOrganizationNoop `yaml:"noop"`

	// GRPC configures the Identity Organization gRPC client.
	GRPC ExternalIdentityOrganizationGRPC `yaml:"grpc"`
}

// ExternalIdentityOrganizationNoop holds noop provider settings.
type ExternalIdentityOrganizationNoop struct{}

// ExternalIdentityOrganizationGRPC configures the Identity Organization gRPC client.
type ExternalIdentityOrganizationGRPC struct {
	// Address is the Identity Organization gRPC server address.
	Address string `yaml:"address"`

	// Timeout configures the per-RPC timeout.
	Timeout time.Duration `yaml:"timeout"`

	// ConnectionTimeout bounds the optional startup readiness probe after dial.
	// A failed probe is logged and does not block process start.
	ConnectionTimeout time.Duration `yaml:"connection_timeout"`

	// TLS configures mandatory mTLS.
	TLS ExternalIdentityOrganizationGRPCTLS `yaml:"tls"`
}

// ExternalIdentityOrganizationGRPCTLS configures mTLS materials.
type ExternalIdentityOrganizationGRPCTLS struct {
	// CAFile is a PEM bundle used to verify the server certificate.
	CAFile string `yaml:"ca_file"`

	// CertFile is the client certificate PEM.
	CertFile string `yaml:"cert_file"`

	// KeyFile is the client private key PEM.
	KeyFile string `yaml:"key_file"`

	// ServerName overrides TLS hostname verification.
	ServerName string `yaml:"server_name"`
}

// NewExternalIdentityOrganizationClient constructs the configured Identity
// organization client. The optional closer owns the gRPC connection.
func (c *Config) NewExternalIdentityOrganizationClient(
	breaker circuitbreaker.CircuitBreaker,
	logger log.Logger,
	options ...grpc.DialOption,
) (identityorg.OrganizationClient, io.Closer, error) {
	if c.External.IdentityOrganization.Provider == string(identityorgext.FakeProvider) {
		path, err := c.externalFakePath(c.External.IdentityOrganization.Fake)
		if err != nil {
			return nil, nil, err
		}

		client, err := newIdentityOrganizationFake(path)

		return client, nil, err
	}

	return c.External.IdentityOrganization.newClient(breaker, logger, options...)
}

func (e ExternalIdentityOrganization) newClient(
	breaker circuitbreaker.CircuitBreaker,
	logger log.Logger,
	options ...grpc.DialOption,
) (identityorg.OrganizationClient, io.Closer, error) {
	const op = "config.ExternalIdentityOrganization.newClient"

	switch identityorgext.Provider(e.Provider) {
	case "", identityorgext.NoopProvider:
		return identityorgnoop.New(), nil, nil

	case identityorgext.GRPCProvider:
		return e.newGRPCClient(breaker, logger, options...)

	default:
		return nil, nil, fmt.Errorf("%s: unsupported external identity organization provider: %q", op, e.Provider)
	}
}

func (e ExternalIdentityOrganization) newGRPCClient(
	breaker circuitbreaker.CircuitBreaker,
	logger log.Logger,
	options ...grpc.DialOption,
) (identityorg.OrganizationClient, io.Closer, error) {
	const op = "config.ExternalIdentityOrganization.newGRPCClient"

	conn, err := identityorggrpc.Dial(e.GRPC.Address, identityorggrpc.TLSConfig{
		CAFile:     e.GRPC.TLS.CAFile,
		CertFile:   e.GRPC.TLS.CertFile,
		KeyFile:    e.GRPC.TLS.KeyFile,
		ServerName: e.GRPC.TLS.ServerName,
	}, options...)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: initialize identity organization grpc client: %w", op, err)
	}

	pingCtx, cancel := context.WithTimeout(context.Background(), e.GRPC.ConnectionTimeout)
	defer cancel()

	err = grpcclient.Ping(pingCtx, conn)
	if err != nil {
		// Do not block BNPL boot on Identity availability; RPCs surface
		// upstream failures when the dependency is actually invoked.
		logger.With(
			"address", e.GRPC.Address,
			"error", err.Error(),
		).Warn(log.Msg("identity organization grpc service not ready at startup; continuing"))
	}

	client, err := identityorggrpc.New(conn, e.GRPC.Timeout, breaker, logger)
	if err != nil {
		return nil, nil, errors.Join(
			fmt.Errorf("%s: construct identity organization grpc client: %w", op, err),
			conn.Close(),
		)
	}

	return client, conn, nil
}

func (e ExternalIdentityOrganization) validate(env model.RuntimeEnvironment) error {
	const op = "config.ExternalIdentityOrganization.validate"

	switch identityorgext.Provider(e.Provider) {
	case identityorgext.FakeProvider:
		return e.Fake.validate(env)

	case "", identityorgext.NoopProvider:
		return nil

	case identityorgext.GRPCProvider:
		if strings.TrimSpace(e.GRPC.Address) == "" {
			return fmt.Errorf("%s: invalid external.identity_organization.grpc.address: value is required", op)
		}

		if e.GRPC.Timeout <= 0 {
			return fmt.Errorf("%s: invalid external.identity_organization.grpc.timeout: must be positive", op)
		}

		if e.GRPC.ConnectionTimeout <= 0 {
			return fmt.Errorf("%s: invalid external.identity_organization.grpc.connection_timeout: must be positive", op)
		}

		if strings.TrimSpace(e.GRPC.TLS.CAFile) == "" ||
			strings.TrimSpace(e.GRPC.TLS.CertFile) == "" ||
			strings.TrimSpace(e.GRPC.TLS.KeyFile) == "" ||
			strings.TrimSpace(e.GRPC.TLS.ServerName) == "" {
			return fmt.Errorf(
				"%s: invalid external.identity_organization.grpc.tls: ca_file, cert_file, key_file and server_name are required",
				op,
			)
		}

		return nil

	default:
		return fmt.Errorf("%s: invalid external.identity_organization.provider: unsupported value %q", op, e.Provider)
	}
}

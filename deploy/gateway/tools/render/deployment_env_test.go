package main

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEnvironmentExamplesPreserveGatewayDefaults(t *testing.T) {
	for _, name := range []string{"local", "hamravesh"} {
		t.Run(name, func(t *testing.T) {
			defaults, err := render("../../config", name)
			require.NoError(t, err)

			envFile := filepath.Join("../..", name, ".env.example")
			got, err := renderWithEnv("../../config", name, envFile)
			require.NoError(t, err)
			require.Equal(t, defaults, got)
		})
	}
}

func TestLocalEnvironmentMovesDHCPAddressAndServiceEndpoints(t *testing.T) {
	file := filepath.Join(t.TempDir(), ".env")
	writeFixture(t, file, "COMPOSE_PUBLISH_HOST=192.168.118.52\nGATEWAY_PUBLIC_PORT=8444\n"+
		"GATEWAY_MERCHANT_HOST=192.168.118.10\nGATEWAY_MERCHANT_PORT=8185\n"+
		"GATEWAY_FINANCIAL_CORE_HOST=192.168.118.11\nGATEWAY_FINANCIAL_CORE_PORT=8182\n")
	got, err := renderWithEnv("../../config", "local", file)
	require.NoError(t, err)

	for _, value := range []string{"192.168.118.52", "port_value: 8444", "dpay.ir:8444", "192.168.118.10",
		"port_value: 8185", "192.168.118.11", "port_value: 8182", "address: 127.0.0.1",
		"port_value: 8081", "http://localhost:3000"} {
		require.Contains(t, string(got), value)
	}

	require.NotContains(t, string(got), "192.168.1.106")
}

func TestHamraveshEnvironmentUpdatesUpstreamsAndJWKSURI(t *testing.T) {
	file := filepath.Join(t.TempDir(), ".env")
	writeFixture(t, file, "GATEWAY_IDENTITY_HOST=id-new.internal.svc\nGATEWAY_IDENTITY_PORT=8181\n"+
		"GATEWAY_JWKS_PORT=8282\nGATEWAY_MERCHANT_HOST=merchant-new.internal.svc\nGATEWAY_MERCHANT_PORT=8285\n")
	got, err := renderWithEnv("../../config", "hamravesh", file)
	require.NoError(t, err)

	for _, value := range []string{"address: id-new.internal.svc", "port_value: 8181",
		"http://id-new.internal.svc:8282/.well-known/jwks.json", "merchant-new.internal.svc",
		"port_value: 8285", "port_value: 443"} {
		require.Contains(t, string(got), value)
	}
}

func TestDeploymentEnvRejectsUnsupportedSettings(t *testing.T) {
	for _, tc := range []struct{ env, config, want string }{
		{"local", "GATEWAY_LOCATION_PORT=9999\n", "invalid or duplicate"},
		{"local", "COMPOSE_PUBLISH_HOST=192.168.1.2\nCOMPOSE_PUBLISH_HOST=192.168.1.3\n", "duplicate"},
		{"local", "GATEWAY_MERCHANT_PORT=65536\n", "between 1 and 65535"},
		{"local", "GATEWAY_MERCHANT_HOST=203.0.113.8\n", "private IPv4"},
		{"hamravesh", "GATEWAY_IDENTITY_HOST=outside.invalid\n", "internal DNS"},
		{"hamravesh", "GATEWAY_MERCHANT_HOST=$(id)\n", "invalid or duplicate"},
		{"hamravesh", "GATEWAY_TRUST_PROOF=do-not-read-as-address\n", "invalid or duplicate"},
	} {
		file := filepath.Join(t.TempDir(), ".env")
		writeFixture(t, file, tc.config)
		_, err := renderWithEnv("../../config", tc.env, file)
		require.ErrorContains(t, err, tc.want)
	}
}

func TestLocalEnvironmentAllowsLoopbackWithoutDuplicateListener(t *testing.T) {
	file := filepath.Join(t.TempDir(), ".env")
	writeFixture(t, file, "COMPOSE_PUBLISH_HOST=127.0.0.1\n")
	got, err := renderWithEnv("../../config", "local", file)
	require.NoError(t, err)
	require.NotContains(t, string(got), "additional_addresses:")
	require.NotContains(t, string(got), "192.168.1.106")
}

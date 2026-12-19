package grpc

import (
	"fmt"
	"strings"

	grpcclient "google.golang.org/grpc"

	adaptergrpc "github.com/parstis/bnpl-backend/pkg/adapter/infrastructure/grpcclient"
)

// TLSConfig carries the mTLS materials for the Identity Organization dial.
type TLSConfig = adaptergrpc.TLSConfig

// Dial requires mTLS; plaintext or server-only TLS is not a valid transport.
func Dial(address string, tlsCfg TLSConfig, options ...grpcclient.DialOption) (*grpcclient.ClientConn, error) {
	const op = "grpc.Dial"

	if strings.TrimSpace(address) == "" {
		return nil, fmt.Errorf("%s: identity organization grpc address is required", op)
	}

	if strings.TrimSpace(tlsCfg.CAFile) == "" ||
		strings.TrimSpace(tlsCfg.CertFile) == "" ||
		strings.TrimSpace(tlsCfg.KeyFile) == "" ||
		strings.TrimSpace(tlsCfg.ServerName) == "" {
		return nil, fmt.Errorf("%s: identity organization mTLS requires CA, certificate, key and server name", op)
	}

	conn, err := adaptergrpc.Dial(address, false, tlsCfg, options...)
	if err != nil {
		return nil, fmt.Errorf("%s: dial identity organization grpc service: %w", op, err)
	}

	return conn, nil
}

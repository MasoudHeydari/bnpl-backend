//go:build development

package fake

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/fakereply"
	"github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fakerules"
	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	"github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/external/collectionpayment"
	"github.com/parstis/bnpl-backend/pkg/core/external/contractcancellation"
	"github.com/parstis/bnpl-backend/pkg/core/external/installmentpayment"
	"github.com/parstis/bnpl-backend/pkg/core/external/merchantsettlement"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const (
	unavailable  = "unavailable"
	timeout      = "timeout"
	lostResponse = "lost_response"
)

var (
	_ checkoutpayment.Client      = (*Client)(nil)
	_ collectionpayment.Client    = (*Client)(nil)
	_ installmentpayment.Client   = (*Client)(nil)
	_ contractcancellation.Client = (*Client)(nil)

	errUnavailable = errors.New("simulated financial dependency unavailable")
)

// Config defines explicit defaults for development simulations.
type Config struct {
	PaymentBaseURL      string
	CheckoutOutcome     string
	CollectionOutcome   string
	CancellationOutcome string
	InstallmentTTL      time.Duration
}

// Client owns in-memory external IDs, commands, and snapshots. No state
// survives process restart, and unknown references fail closed.
type Client struct {
	clock           clock.Clock
	config          Config
	rules           *fakereply.Conn
	defaultProvider string
	// Checkout session lifetime can be shortened only by an explicit external-test fixture.
	fixtureCheckoutSessionTTL time.Duration

	mu                       sync.Mutex
	obligations              map[source]obligation
	obligationsByID          map[string]source
	entitlements             map[source]*entitlement
	entitlementsByID         map[string]*entitlement
	checkouts                map[string]*checkout
	checkoutsByIntent        map[string]*checkout
	checkoutsBySession       map[string]*checkout
	sepAdmissionsByOperation map[string]*checkoutSepAdmission
	sepAdmissionsByID        map[string]*checkoutSepAdmission

	collections                map[uuid.UUID]*collection
	collectionsByID            map[string]*collection
	collectionPrepareKeys      map[string]*collection
	collectionStartKeys        map[string]*collection
	collectionClaims           map[model.InstallmentID]*collection
	collectionAdmissions       map[string]*collectionSepAdmission
	collectionReplacementKeys  map[string]bool
	installments               map[string]receipt[installmentpayment.CreateInstallmentPaymentResult]
	cancellations              map[source]receipt[contractcancellation.FinancingCancellationReceipt]
	settlementPositions        map[fixtureSettlementScope]merchantsettlement.SettlementPosition
	settlementPositionRequests map[uuid.UUID]receipt[merchantsettlement.SettlementPosition]
	settlementRequests         map[uuid.UUID]receipt[merchantsettlement.SettlementAcceptance]
	settlementPayouts          map[uuid.UUID]merchantsettlement.PayoutStatusObservation
}

type receipt[T any] struct {
	digest [sha256.Size]byte
	result T
}

type source struct {
	typ        string
	id         string
	version    int64
	versionSet bool
}

func sourceRef(typ, id string, version *int64) source {
	ref := source{typ: typ, id: id}
	if version != nil {
		ref.version = *version
		ref.versionSet = true
	}

	return ref
}

// New constructs a self-contained fake with a validated local payment origin.
func New(config Config, clk clock.Clock) (*Client, error) {
	const op = "financialcorefake.New"

	if clk == nil {
		return nil, fmt.Errorf("%s: clock is required", op)
	}

	if config.PaymentBaseURL == "" {
		config.PaymentBaseURL = "http://127.0.0.1:8080/fake-payment"
	}

	if !validLocalURL(config.PaymentBaseURL) {
		return nil, fmt.Errorf("%s: payment base URL must be a loopback HTTP(S) URL without credentials, query, or fragment", op)
	}

	config.PaymentBaseURL = strings.TrimRight(config.PaymentBaseURL, "/")
	switch config.CheckoutOutcome {
	case "", "pending", "processing", "succeeded", "failed", "expired", "canceled", unavailable, timeout, lostResponse:

	default:
		return nil, fmt.Errorf("%s: unsupported checkout outcome", op)
	}

	switch config.CollectionOutcome {
	case "", "requires_customer_action", "accounting_pending", "succeeded", "failed", "expired", unavailable, timeout, lostResponse:

	default:
		return nil, fmt.Errorf("%s: unsupported collection outcome", op)
	}

	switch config.CancellationOutcome {
	case "", "rejected", "accepted", unavailable, timeout, lostResponse:

	default:
		return nil, fmt.Errorf("%s: unsupported cancellation outcome", op)
	}

	if config.InstallmentTTL < 0 {
		return nil, fmt.Errorf("%s: installment TTL must be positive", op)
	}

	if config.InstallmentTTL == 0 {
		config.InstallmentTTL = 15 * time.Minute
	}

	return &Client{
		clock:                    clk,
		config:                   config,
		obligations:              make(map[source]obligation),
		obligationsByID:          make(map[string]source),
		entitlements:             make(map[source]*entitlement),
		entitlementsByID:         make(map[string]*entitlement),
		checkouts:                make(map[string]*checkout),
		checkoutsByIntent:        make(map[string]*checkout),
		checkoutsBySession:       make(map[string]*checkout),
		sepAdmissionsByOperation: make(map[string]*checkoutSepAdmission),
		sepAdmissionsByID:        make(map[string]*checkoutSepAdmission),

		collections:                make(map[uuid.UUID]*collection),
		collectionsByID:            make(map[string]*collection),
		collectionPrepareKeys:      make(map[string]*collection),
		collectionStartKeys:        make(map[string]*collection),
		collectionClaims:           make(map[model.InstallmentID]*collection),
		collectionAdmissions:       make(map[string]*collectionSepAdmission),
		collectionReplacementKeys:  make(map[string]bool),
		installments:               make(map[string]receipt[installmentpayment.CreateInstallmentPaymentResult]),
		cancellations:              make(map[source]receipt[contractcancellation.FinancingCancellationReceipt]),
		settlementPositions:        make(map[fixtureSettlementScope]merchantsettlement.SettlementPosition),
		settlementPositionRequests: make(map[uuid.UUID]receipt[merchantsettlement.SettlementPosition]),
		settlementRequests:         make(map[uuid.UUID]receipt[merchantsettlement.SettlementAcceptance]),
		settlementPayouts:          make(map[uuid.UUID]merchantsettlement.PayoutStatusObservation),
	}, nil
}

// NewWithFixtures enables RPC-aware outcomes without replacing local financial state.
func NewWithFixtures(config Config, clk clock.Clock, fixturesFile string, defaultProvider string) (*Client, error) {
	client, err := New(config, clk)
	if err != nil {
		return nil, err
	}

	if fixturesFile != "" {
		client.rules, err = fakerules.Load(fixturesFile)
		if err != nil {
			return nil, fmt.Errorf("financialcorefake.NewWithFixtures: %w", err)
		}
	}

	client.defaultProvider = defaultProvider

	return client, nil
}

// ValidateFixture checks the exact fixture used by the local Financial Core simulation.
func ValidateFixture(path string) error {
	_, err := fakerules.Load(path)

	return err
}

// rpcDependencyFailure keeps the programmatic test defaults when no RPC fixture is active.
func (c *Client) rpcDependencyFailure(ctx context.Context, fallback string) error {
	if c.rules != nil {
		fallback = ""
	}

	return dependencyFailure(ctx, fallback)
}

func validLocalURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") {
		return false
	}

	host := parsed.Hostname()
	if host == "localhost" {
		return true
	}

	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}

func fingerprint(input any) ([sha256.Size]byte, error) {
	const op = "financialcorefake.fingerprint"

	data, err := json.Marshal(input)
	if err != nil {
		return [sha256.Size]byte{}, fmt.Errorf("%s: serialize typed command: %w", op, err)
	}

	return sha256.Sum256(data), nil
}

func externalID() string {
	return uuid.NewString()
}

func (c *Client) paymentURL(sessionID string) string {
	return c.config.PaymentBaseURL + "/" + sessionID
}

func dependencyFailure(ctx context.Context, behavior string) error {
	if err := ctx.Err(); err != nil {
		return checkoutpayment.NewFailure(checkoutpayment.FailureClassAmbiguous, err)
	}

	switch behavior {
	case unavailable:
		return checkoutpayment.NewFailure(checkoutpayment.FailureClassTransient, errUnavailable)

	case timeout:
		return checkoutpayment.NewFailure(checkoutpayment.FailureClassAmbiguous, context.DeadlineExceeded)

	default:
		return nil
	}
}

func lostResponseFailure() error {
	return checkoutpayment.NewFailure(checkoutpayment.FailureClassAmbiguous, context.DeadlineExceeded)
}

func conflict(op string) error {
	return checkoutpayment.NewFailure(
		checkoutpayment.FailureClassPermanentConflict,
		cerr.Conflict(fmt.Errorf("%s: existing command does not match the idempotent request", op)),
	)
}

func precondition(op, reason string) error {
	return checkoutpayment.NewFailure(
		checkoutpayment.FailureClassPermanentFailedPrecondition,
		fmt.Errorf("%s: %s", op, reason),
	)
}

func notFound(op string) error {
	return checkoutpayment.NewFailure(
		checkoutpayment.FailureClassNotFound,
		cerr.ResourceNotFound(fmt.Errorf("%s: reference not found", op)),
	)
}

func invalid(op, reason string) error {
	return checkoutpayment.NewFailure(
		checkoutpayment.FailureClassPermanentInvalidInput,
		cerr.InvalidArgument(fmt.Errorf("%s: %s", op, reason)),
	)
}

//go:build development

package fake

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
	coreclock "github.com/parstis/bnpl-backend/pkg/core/clock"
	"github.com/parstis/bnpl-backend/pkg/core/external/notification"
)

const (
	maxReceipts      = 1024
	receiptRetention = 24 * time.Hour
)

var _ notification.Submitter = (*Client)(nil)

// Outcome configures how new notification submissions are handled.
type Outcome string

const (
	// Accepted stores a request for process-local observation.
	Accepted Outcome = "accepted"
	// Rejected simulates a definite refusal to accept a request.
	Rejected Outcome = "rejected"
	// Unavailable simulates a dependency failure with no acceptance evidence.
	Unavailable Outcome = "unavailable"
)

type receipt struct {
	requestID   string
	fingerprint [sha256.Size]byte
	expiresAt   time.Time
}

// Client stores short-lived messages only in memory. It never delivers, logs,
// or persists request payloads. Its receipts survive consumption, not restart.
type Client struct {
	clock  coreclock.Clock
	accept func(context.Context, notification.SubmitInput) error
	key    [sha256.Size]byte

	mu       sync.Mutex
	closed   bool
	receipts map[string]receipt
	inbox    map[string]notification.SubmitInput
}

// New constructs an in-process test fixture. Runtime wiring uses NewFromFile.
// An empty outcome fails closed.
func New(clk coreclock.Clock, outcome Outcome) (*Client, error) {
	const op = "fake.New"

	switch outcome {
	case "":
		outcome = Rejected

	case Accepted, Rejected, Unavailable:
		// Explicit configuration.

	default:
		return nil, fmt.Errorf("%s: invalid notification outcome", op)
	}

	return newClient(clk, func(context.Context, notification.SubmitInput) error {
		switch outcome {
		case Rejected:
			return reject(op)

		case Unavailable:
			return cerr.ExternalServiceUnavailable(fmt.Errorf("%s: notification dependency unavailable", op))

		default:
			return nil
		}
	})
}

func newClient(clk coreclock.Clock, accept func(context.Context, notification.SubmitInput) error) (*Client, error) {
	const op = "fake.newClient"

	if clk == nil || accept == nil {
		return nil, fmt.Errorf("%s: clock and acceptance evaluator are required", op)
	}

	client := &Client{
		clock:    clk,
		accept:   accept,
		receipts: make(map[string]receipt),
		inbox:    make(map[string]notification.SubmitInput),
	}

	_, err := rand.Read(client.key[:])
	if err != nil {
		return nil, fmt.Errorf("%s: initialize receipt fingerprint key: %w", op, err)
	}

	return client, nil
}

// Submit simulates submission acceptance, not delivery. A replay returns the
// same receipt and never restores a consumed message or reveals a secret.
func (c *Client) Submit(
	ctx context.Context,
	input notification.SubmitInput,
) (notification.SubmitOutput, error) {
	const op = "fake.Client.Submit"

	if err := ctx.Err(); err != nil {
		return notification.SubmitOutput{}, cerr.ExternalServiceUnavailable(err)
	}

	if !valid(input) {
		return notification.SubmitOutput{}, notification.Rejected(
			cerr.InternalError(fmt.Errorf("%s: invalid notification request", op)),
		)
	}

	payload := input
	payload.CorrelationID = ""
	payload.IdempotencyKey = ""
	payload.ExpiresAt = payload.ExpiresAt.UTC()
	payload.Variables = maps.Clone(input.Variables)
	if len(payload.Variables) == 0 {
		payload.Variables = nil
	}

	fingerprint, err := c.fingerprint(payload)
	if err != nil {
		return notification.SubmitOutput{}, fmt.Errorf("%s: fingerprint notification submission: %w", op, err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return notification.SubmitOutput{}, cerr.ExternalServiceUnavailable(
			fmt.Errorf("%s: fake notification client is closed", op),
		)
	}

	now := c.clock.Now()
	c.prune(now)

	if prior, exists := c.receipts[input.IdempotencyKey]; exists {
		if !hmac.Equal(fingerprint[:], prior.fingerprint[:]) {
			return notification.SubmitOutput{}, cerr.InternalError(
				fmt.Errorf("%s: notification idempotency invariant violation", op),
			)
		}

		return notification.SubmitOutput{RequestID: prior.requestID, Duplicate: true}, nil
	}

	if !now.Before(input.ExpiresAt) {
		return notification.SubmitOutput{}, reject(op)
	}

	// The evaluator is strictly process-local. Decide once for a fresh key
	// under the same lock as its receipt, without network I/O.
	err = c.accept(ctx, input)
	if err != nil {
		return notification.SubmitOutput{}, err
	}

	if len(c.receipts) >= maxReceipts {
		return notification.SubmitOutput{}, cerr.ExternalServiceUnavailable(
			fmt.Errorf("%s: notification dependency unavailable", op),
		)
	}

	id, err := uuid.NewRandom()
	if err != nil {
		return notification.SubmitOutput{}, fmt.Errorf("%s: generate notification receipt id: %w", op, err)
	}

	requestID := id.String()
	c.receipts[input.IdempotencyKey] = receipt{
		requestID:   requestID,
		fingerprint: fingerprint,
		expiresAt:   c.clock.Add(input.ExpiresAt, receiptRetention),
	}

	input.Variables = payload.Variables
	c.inbox[requestID] = input

	return notification.SubmitOutput{RequestID: requestID}, nil
}

func reject(op string) error {
	return notification.Rejected(cerr.InternalError(fmt.Errorf("%s: notification rejected or expired", op)))
}

// Take returns and removes one unexpired message for an in-process test using
// this exact client instance. It is not exposed over a protocol or in logs.
func (c *Client) Take(requestID string) (notification.SubmitInput, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.prune(c.clock.Now())

	message, exists := c.inbox[requestID]
	if !exists {
		return notification.SubmitInput{}, false
	}

	delete(c.inbox, requestID)

	return message, true
}

// TakeForRecipient returns one unexpired message for an exact recipient and
// template. Multiple matches are deliberately ambiguous and are not consumed.
func (c *Client) TakeForRecipient(recipient, templateID string) (notification.SubmitInput, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.prune(c.clock.Now())

	var requestID string
	for id, input := range c.inbox {
		if input.Recipient != recipient || input.TemplateID != templateID {
			continue
		}

		if requestID != "" {
			return notification.SubmitInput{}, false
		}

		requestID = id
	}

	message, exists := c.inbox[requestID]
	if !exists {
		return notification.SubmitInput{}, false
	}

	delete(c.inbox, requestID)

	return message, true
}

// TakeOTP consumes exactly one matching, unexpired OTP without returning
// any other notification payload. Ambiguity consumes nothing.
func (c *Client) TakeOTP(recipient, templateID string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.prune(c.clock.Now())

	var requestID string
	for id, input := range c.inbox {
		if input.Recipient != recipient || input.TemplateID != templateID {
			continue
		}

		if requestID != "" {
			return "", false
		}

		requestID = id
	}

	input, exists := c.inbox[requestID]
	if !exists {
		return "", false
	}

	code := input.Variables["code"]
	if len(code) != 6 {
		return "", false
	}

	for _, digit := range code {
		if digit < '0' || digit > '9' {
			return "", false
		}
	}

	delete(c.inbox, requestID)

	return code, true
}

// Close drops all retained data on local application shutdown.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.closed = true
	clear(c.receipts)
	clear(c.inbox)

	return nil
}

func (c *Client) prune(now time.Time) {
	for id, message := range c.inbox {
		if !now.Before(message.ExpiresAt) {
			delete(c.inbox, id)
		}
	}

	for key, value := range c.receipts {
		if !now.Before(value.expiresAt) {
			delete(c.receipts, key)
		}
	}
}

func (c *Client) fingerprint(input notification.SubmitInput) ([sha256.Size]byte, error) {
	const op = "fake.Client.fingerprint"

	raw, err := json.Marshal(input)
	if err != nil {
		return [sha256.Size]byte{}, fmt.Errorf("%s: encode validated notification: %w", op, err)
	}

	mac := hmac.New(sha256.New, c.key[:])
	mac.Write(raw)

	return [sha256.Size]byte(mac.Sum(nil)), nil
}

func valid(input notification.SubmitInput) bool {
	for _, value := range []string{input.TemplateID, input.Recipient, input.IdempotencyKey, input.CorrelationID} {
		if strings.TrimSpace(value) == "" || !utf8.ValidString(value) {
			return false
		}
	}

	for key, value := range input.Variables {
		if !utf8.ValidString(key) || !utf8.ValidString(value) {
			return false
		}
	}

	return !input.ExpiresAt.IsZero()
}

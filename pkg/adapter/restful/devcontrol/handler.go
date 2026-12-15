//go:build development

package devcontrol

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"regexp"
	"strings"

	"github.com/google/uuid"

	financialcorefake "github.com/parstis/bnpl-backend/pkg/adapter/external/services/financialcore/fake"
	"github.com/parstis/bnpl-backend/pkg/core/external/checkoutpayment"
	"github.com/parstis/bnpl-backend/pkg/core/messaging"
	"github.com/parstis/bnpl-backend/pkg/core/model"
)

const maxBodyBytes = 1024

var (
	//go:embed payment.html
	paymentPage string

	//go:embed payment.js
	paymentScript string

	mobile = regexp.MustCompile(`^\+[1-9][0-9]{1,14}$`)
)

// Notifications retrieves only the OTP for one exact unambiguous fake delivery.
type Notifications interface {
	TakeOTP(recipient, templateID string) (string, bool)
}

// Payments resolves and completes only an existing fake-generated payment session.
type Payments interface {
	CheckoutSimulationSession(sessionID string) (financialcorefake.CheckoutSessionView, error)
	CompleteCheckoutSimulation(
		ctx context.Context,
		publisher messaging.Publisher,
		topic string,
		sessionID string,
		outcome checkoutpayment.PaymentStatus,
	) error
}

// Config identifies the listener origin and the enabled checkout notification template.
type Config struct {
	Address       string
	Token         model.Secret
	OTPTemplateID string
	PaymentTopic  string
}

type control struct {
	address       string
	origin        string
	tokenHash     [sha256.Size]byte
	otpTemplateID string
	paymentTopic  string

	notifications Notifications
	payments      Payments
	publisher     messaging.Publisher
}

// New assembles an isolated fake control handler; it does not bind or log HTTP.
func New(
	cfg Config,
	notifications Notifications,
	payments Payments,
	publisher messaging.Publisher,
) (http.Handler, error) {
	const op = "devcontrol.New"

	if notifications == nil || payments == nil || publisher == nil {
		return nil, fmt.Errorf("%s: fake notification, fake payment and event publisher are required", op)
	}

	addr, err := netip.ParseAddrPort(cfg.Address)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" || addr.Port() == 0 {
		return nil, fmt.Errorf("%s: invalid control listening address", op)
	}

	if cfg.Token.IsEmpty() || strings.TrimSpace(cfg.OTPTemplateID) == "" || strings.TrimSpace(cfg.PaymentTopic) == "" {
		return nil, fmt.Errorf("%s: token, checkout OTP template and payment topic are required", op)
	}

	s := &control{
		address:       addr.String(),
		origin:        "http://" + addr.String(),
		tokenHash:     sha256.Sum256([]byte(cfg.Token.Reveal())),
		otpTemplateID: cfg.OTPTemplateID,
		paymentTopic:  cfg.PaymentTopic,
		notifications: notifications,
		payments:      payments,
		publisher:     publisher,
	}
	router := http.NewServeMux()
	router.HandleFunc("GET /fake-payment/{session}", s.page)
	router.HandleFunc("GET /simulator.js", script)
	router.HandleFunc("POST /control/otp", s.authorize(s.otp))
	router.HandleFunc("GET /control/payments/{session}", s.authorize(s.readPayment))
	router.HandleFunc("POST /control/payments/{session}", s.authorize(s.completePayment))

	return s.loopback(router), nil
}

func (s *control) loopback(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set(
			"Content-Security-Policy",
			"default-src 'none'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'",
		)

		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !peer.Addr().Unmap().IsLoopback() || r.Host != s.address || viaProxy(r.Header) {
			writeError(w, http.StatusForbidden, "local connection required")
			return
		}

		next.ServeHTTP(w, r)
	})
}

func viaProxy(headers http.Header) bool {
	for name := range headers {
		normalized := strings.ToLower(name)
		if normalized == "forwarded" || normalized == "x-real-ip" || strings.HasPrefix(normalized, "x-forwarded-") {
			return true
		}
	}

	return false
}

func (s *control) authorize(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		origins := r.Header.Values("Origin")
		if len(origins) > 1 || (len(origins) == 1 && origins[0] != s.origin) {
			writeError(w, http.StatusForbidden, "same-origin request required")
			return
		}

		credentials := r.Header.Values("Authorization")
		if len(credentials) != 1 {
			writeError(w, http.StatusUnauthorized, "development bearer token required")
			return
		}

		token, ok := strings.CutPrefix(credentials[0], "Bearer ")
		actual := sha256.Sum256([]byte(token))
		if !ok || subtle.ConstantTimeCompare(actual[:], s.tokenHash[:]) != 1 {
			writeError(w, http.StatusUnauthorized, "development bearer token required")
			return
		}

		next(w, r)
	}
}

func (s *control) page(w http.ResponseWriter, r *http.Request) {
	if !validSession(r.PathValue("session")) {
		writeError(w, http.StatusNotFound, "payment session not found")
		return
	}

	writeText(w, "text/html; charset=utf-8", paymentPage)
}

func script(w http.ResponseWriter, _ *http.Request) {
	writeText(w, "text/javascript; charset=utf-8", paymentScript)
}

func writeText(w http.ResponseWriter, contentType, value string) {
	w.Header().Set("Content-Type", contentType)

	_, err := io.WriteString(w, value)
	if err != nil {
		// Abort a partial or disconnected response without logging its payload.
		panic(http.ErrAbortHandler)
	}
}

func (s *control) otp(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Recipient  string `json:"recipient"`
		TemplateID string `json:"template_id"`
	}
	if !decode(w, r, &input) || !mobile.MatchString(input.Recipient) || input.TemplateID != s.otpTemplateID {
		writeError(w, http.StatusBadRequest, "expected canonical recipient and configured checkout template")
		return
	}

	code, ok := s.notifications.TakeOTP(input.Recipient, input.TemplateID)
	if !ok {
		writeError(w, http.StatusNotFound, "no single unexpired checkout OTP was found")
		return
	}

	writeJSON(w, http.StatusOK, struct {
		OTP string `json:"otp"`
	}{OTP: code})
}

func (s *control) readPayment(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	if !validSession(session) {
		writeError(w, http.StatusNotFound, "payment session not found")
		return
	}

	snapshot, err := s.payments.CheckoutSimulationSession(session)
	if err != nil {
		writePaymentError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, snapshot)
}

func (s *control) completePayment(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("session")
	if !validSession(session) {
		writeError(w, http.StatusNotFound, "payment session not found")
		return
	}

	var input struct {
		Outcome string `json:"outcome"`
	}
	if !decode(w, r, &input) {
		writeError(w, http.StatusBadRequest, "expected one supported payment outcome")
		return
	}

	outcome, ok := paymentOutcome(input.Outcome)
	if !ok {
		writeError(w, http.StatusBadRequest, "expected one supported payment outcome")
		return
	}

	err := s.payments.CompleteCheckoutSimulation(
		r.Context(),
		s.publisher,
		s.paymentTopic,
		session,
		outcome,
	)
	if err != nil {
		writePaymentError(w, err)
		return
	}

	writeJSON(w, http.StatusAccepted, struct {
		Status    checkoutpayment.PaymentStatus `json:"status"`
		Published bool                          `json:"published"`
	}{Status: outcome, Published: true})
}

func validSession(raw string) bool {
	id, err := uuid.Parse(raw)
	if err != nil {
		return false
	}

	return id.String() == raw && id != uuid.Nil
}

func paymentOutcome(raw string) (checkoutpayment.PaymentStatus, bool) {
	switch raw {
	case "success":
		return checkoutpayment.SucceededPaymentStatus, true

	case "failure":
		return checkoutpayment.FailedPaymentStatus, true

	case "cancel":
		return checkoutpayment.CanceledPaymentStatus, true

	case "expire":
		return checkoutpayment.ExpiredPaymentStatus, true

	default:
		return "", false
	}
}

func decode(w http.ResponseWriter, r *http.Request, input any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return false
	}

	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	err = decoder.Decode(input)
	if err != nil {
		return false
	}

	var extra json.RawMessage
	return errors.Is(decoder.Decode(&extra), io.EOF)
}

func writePaymentError(w http.ResponseWriter, err error) {
	var classified *checkoutpayment.ClassifiedFailure
	if errors.As(err, &classified) {
		switch classified.Class {
		case checkoutpayment.FailureClassNotFound:
			writeError(w, http.StatusNotFound, "payment session not found")
			return

		case checkoutpayment.FailureClassPermanentFailedPrecondition, checkoutpayment.FailureClassPermanentConflict:
			writeError(w, http.StatusConflict, "payment already has a different terminal outcome")
			return
		}
	}

	writeError(w, http.StatusBadGateway, "payment result could not be published; retry the same outcome")
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, struct {
		Error string `json:"error"`
	}{Error: message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)

	err := json.NewEncoder(w).Encode(value)
	if err != nil {
		// Headers are already committed. net/http aborts the request without
		// writing a second response or logging this security-sensitive value.
		panic(http.ErrAbortHandler)
	}
}

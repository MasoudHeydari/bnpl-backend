package gotenberg

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	defaultTimeout       = 30 * time.Second
	defaultMaxConcurrent = 2
	defaultMaxBodyBytes  = 8 << 20 // 8 MiB
	convertPath          = "/forms/chromium/convert/html"
)

// Config configures the Gotenberg HTML-to-PDF adapter.
type Config struct {
	// BaseURL is the Gotenberg origin, for example http://gotenberg:3000.
	// It must be an absolute http(s) URL without a trailing path.
	BaseURL string

	// Timeout bounds one convert request, including body upload and download.
	// Zero means 30 seconds.
	Timeout time.Duration

	// MaxConcurrent bounds simultaneous convert requests. Zero means 2.
	MaxConcurrent int

	// MaxBodyBytes bounds the complete upload (including assets) and PDF response.
	// Zero means 8 MiB.
	MaxBodyBytes int64
}

func (c Config) resolve() (baseURL string, timeout time.Duration, maxConcurrent int, maxBodyBytes int64, err error) {
	const op = "gotenberg.Config.resolve"

	baseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if baseURL == "" {
		return "", 0, 0, 0, fmt.Errorf("%s: base url is required", op)
	}

	parsed, err := url.Parse(baseURL)
	if err != nil {
		return "", 0, 0, 0, fmt.Errorf("%s: parse base url: %w", op, err)
	}

	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", 0, 0, 0, fmt.Errorf("%s: base url scheme must be http or https", op)
	}

	if parsed.Host == "" || parsed.Opaque != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", 0, 0, 0, fmt.Errorf("%s: base url must be an absolute origin", op)
	}

	if parsed.Path != "" && parsed.Path != "/" {
		return "", 0, 0, 0, fmt.Errorf("%s: base url must not include a path", op)
	}

	timeout = c.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}

	if timeout < 0 {
		return "", 0, 0, 0, fmt.Errorf("%s: timeout must not be negative", op)
	}

	maxConcurrent = c.MaxConcurrent
	if maxConcurrent == 0 {
		maxConcurrent = defaultMaxConcurrent
	}

	if maxConcurrent < 0 {
		return "", 0, 0, 0, fmt.Errorf("%s: max concurrent must not be negative", op)
	}

	maxBodyBytes = c.MaxBodyBytes
	if maxBodyBytes == 0 {
		maxBodyBytes = defaultMaxBodyBytes
	}

	if maxBodyBytes < 0 {
		return "", 0, 0, 0, fmt.Errorf("%s: max body bytes must not be negative", op)
	}

	return baseURL, timeout, maxConcurrent, maxBodyBytes, nil
}

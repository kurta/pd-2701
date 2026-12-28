// Package pd is a small, read-only client for the PagerDuty REST API v2.
//
// Every request goes through one transport path (transport.go) that sends
// requests one at a time, applies a timeout, retries rate limits and
// temporary errors with bounded back-off, and stops all further requests
// once one request has run out of retries (the circuit breaker).
package pd

import (
	"context"
	"io"
	"math/rand/v2"
	"net/http"
	"regexp"
	"time"
)

// Retry and timing constants. They are deliberately not configurable.
const (
	maxAttempts     = 5                      // attempts per request, including the first
	requestDeadline = 2 * time.Minute        // longest one request may take, waits included
	attemptTimeout  = 10 * time.Second       // timeout for one attempt
	backoffBase     = time.Second            // first exponential wait: 1, 2, 4, 8 s
	resetMin        = time.Second            // clamp for ratelimit-reset / Retry-After
	resetMax        = 60 * time.Second       //
	maxJitter       = 500 * time.Millisecond // random extra wait in [0, maxJitter)
	maxBody         = 10 << 20               // largest response body accepted (10 MiB)

	defaultBaseURL = "https://api.pagerduty.com"
)

// validID is the only accepted shape for a user or team ID.
var validID = regexp.MustCompile(`^[A-Za-z0-9]+$`)

// Hooks lets tests replace the client's outside dependencies. Every field is
// optional; a zero Hooks gives production behavior.
type Hooks struct {
	BaseURL string
	HTTP    *http.Client
	Sleep   func(context.Context, time.Duration) error
	Jitter  func() time.Duration
	Now     func() time.Time
}

// Client is a PagerDuty API client. It is not safe for concurrent use:
// requests are meant to be sent one at a time.
type Client struct {
	key    string
	log    io.Writer
	base   string
	http   *http.Client
	sleep  func(context.Context, time.Duration) error
	jitter func() time.Duration
	now    func() time.Time

	stats   Stats
	tripped bool  // circuit breaker: set once a request runs out of retries
	tripErr error // the error that tripped it
}

// New returns a client that authenticates with apiKey and writes wait
// messages to log.
func New(apiKey string, log io.Writer, h Hooks) *Client {
	c := &Client{
		key: apiKey, log: log,
		base: h.BaseURL, http: h.HTTP, sleep: h.Sleep, jitter: h.Jitter, now: h.Now,
	}
	if c.log == nil {
		c.log = io.Discard
	}
	if c.base == "" {
		c.base = defaultBaseURL
	}
	if c.http == nil {
		c.http = &http.Client{Timeout: attemptTimeout}
	}
	if c.sleep == nil {
		c.sleep = sleepCtx
	}
	if c.jitter == nil {
		c.jitter = func() time.Duration { return rand.N(maxJitter) }
	}
	if c.now == nil {
		c.now = time.Now
	}
	return c
}

// Stats returns a copy of the call statistics collected so far.
func (c *Client) Stats() Stats {
	s := c.stats
	s.OKLatencies = append([]time.Duration(nil), c.stats.OKLatencies...)
	return s
}

// sleepCtx waits for d, or until ctx is done.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

package pd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// validator is implemented by response envelopes that need a check after
// decoding, such as "the user object is present".
type validator interface{ validate() error }

// attempt is the outcome of one HTTP attempt.
type attempt struct {
	status int
	header http.Header
	body   []byte
	netErr error // set for a transport or body-read failure
	tooBig bool
}

// get sends GET path?q and decodes a 2xx body into out. It is the only place
// that talks to PagerDuty. It applies the retry table, the back-off
// constants and the circuit breaker described in the design.
func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	if c.tripped {
		return &APIError{Kind: KindCircuitOpen, Method: http.MethodGet, Path: path, Cause: c.tripErr}
	}
	u, err := url.Parse(c.base + path)
	if err != nil {
		return fmt.Errorf("pd: building URL for %s: %w", path, err)
	}
	u.RawQuery = q.Encode()

	c.stats.Requests++
	start := c.now()
	var waited time.Duration

	for n := 1; ; n++ {
		t0 := c.now()
		a := c.send(ctx, u.String())
		latency := c.now().Sub(t0)

		// Our own cancellation comes first: never classified, retried or
		// counted against the breaker.
		if a.netErr != nil && ctx.Err() != nil {
			return ctx.Err()
		}

		e := &APIError{Method: http.MethodGet, Path: path, Status: a.status, Attempts: n, Waited: waited}
		if a.header != nil {
			e.RequestID = a.header.Get("X-Request-Id")
		}

		if a.tooBig {
			e.Kind, e.Detail = KindDecode, "body over 10 MiB"
			return e
		}

		var cause *int
		switch {
		case a.netErr != nil:
			e.NetErr = a.netErr
			cause = &c.stats.RetriedNet
		case a.status >= 200 && a.status < 300:
			if err := decode(a.body, out); err != nil {
				e.Kind, e.Detail = KindDecode, err.Error()
				return e
			}
			c.stats.OK++
			c.stats.OKLatencies = append(c.stats.OKLatencies, latency)
			return nil
		case a.status == 429:
			cause = &c.stats.Retried429
		case a.status == 502, a.status == 503, a.status == 504:
			cause = &c.stats.Retried5xx
		}
		fillPDError(e, a.body)

		if cause == nil {
			switch a.status {
			case 401:
				e.Kind = KindAuth
			case 403:
				e.Kind = KindForbidden
			case 404:
				e.Kind = KindNotFound
			default:
				e.Kind = KindUnexpectedStatus
			}
			return e
		}

		// Retryable outcome: work out the base wait, then add jitter.
		base := backoffBase << (n - 1)
		if a.status == 429 && a.netErr == nil {
			if d, ok := parseReset(a.header); ok {
				base = d
			}
		}
		wait := base + c.jitter()
		if n == maxAttempts || c.now().Add(wait).After(start.Add(requestDeadline)) {
			e.Kind = KindRetriesExhausted
			c.tripped, c.tripErr = true, e
			return e
		}
		fmt.Fprintf(c.log, "pdab: %s; waiting %ds before attempt %d/%d: GET %s\n",
			reason(a), int(base/time.Second), n+1, maxAttempts, path)
		if err := c.sleep(ctx, wait); err != nil {
			return ctx.Err()
		}
		waited += wait
		c.stats.Backoff += wait
		*cause++
	}
}

// send makes one HTTP attempt and reads the whole body.
func (c *Client) send(ctx context.Context, rawURL string) attempt {
	c.stats.Attempts++
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return attempt{netErr: err}
	}
	req.Header.Set("Authorization", "Token token="+c.key)
	req.Header.Set("Accept", "application/vnd.pagerduty+json;version=2")

	resp, err := c.http.Do(req)
	if err != nil {
		// Unwrap *url.Error so the message never contains the URL.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return attempt{netErr: err}
	}
	defer resp.Body.Close()
	a := attempt{status: resp.StatusCode, header: resp.Header}
	a.body, err = io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	switch {
	case err != nil:
		a.netErr = err // a timeout or reset while reading the body
	case len(a.body) > maxBody:
		a.tooBig = true
	}
	return a
}

// decode parses a 2xx body into out, keeping large integers exact.
func decode(body []byte, out any) error {
	if out == nil {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if err := d.Decode(out); err != nil {
		return err
	}
	if v, ok := out.(validator); ok {
		return v.validate()
	}
	return nil
}

// fillPDError copies PD's error code and message into e, or keeps a short
// snippet of the body when it isn't PD's JSON error envelope.
func fillPDError(e *APIError, body []byte) {
	var env struct {
		Error *struct {
			Message string `json:"message"`
			Code    int    `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &env) == nil && env.Error != nil {
		e.PDCode, e.PDMessage = env.Error.Code, env.Error.Message
		return
	}
	s := body
	if len(s) > 200 {
		s = s[:200]
	}
	e.Snippet = cleanText(strings.TrimSpace(string(s)))
}

// parseReset returns the wait PD asked for: ratelimit-reset if it is an
// integer, else Retry-After if it is an integer, clamped to [resetMin,
// resetMax]. ok is false when neither header holds an integer.
func parseReset(h http.Header) (time.Duration, bool) {
	for _, name := range []string{"Ratelimit-Reset", "Retry-After"} {
		v, err := strconv.Atoi(strings.TrimSpace(h.Get(name)))
		if err != nil {
			continue
		}
		d := time.Duration(v) * time.Second
		return min(max(d, resetMin), resetMax), true
	}
	return 0, false
}

// reason is the cause shown in a wait line.
func reason(a attempt) string {
	switch {
	case a.netErr != nil:
		return "network error"
	case a.status == 429:
		return "rate limited (HTTP 429)"
	default:
		return fmt.Sprintf("server error (HTTP %d)", a.status)
	}
}

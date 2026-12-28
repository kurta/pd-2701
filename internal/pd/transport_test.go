package pd

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"pdab/internal/pd/pdtest"
)

func getTeams(t *testing.T, c *Client) error {
	t.Helper()
	var out map[string]any
	return c.get(context.Background(), "/teams/PTEAM01", nil, &out)
}

func TestRetryWaits(t *testing.T) {
	retryAfter := func(v string) pdtest.Response {
		r := r429("")
		r.Header.Set("Retry-After", v)
		return r
	}
	both := r429("abc")
	both.Header.Set("Retry-After", "7")
	cases := []struct {
		name      string
		script    []pdtest.Response
		wantWaits []time.Duration
		wantLog   string
	}{
		{"reset 20", []pdtest.Response{r429("20")}, secs(20.1),
			"pdab: rate limited (HTTP 429); waiting 20s before attempt 2/5: GET /teams/PTEAM01\n"},
		{"no headers or body", []pdtest.Response{{Status: 429}}, secs(1.1), ""},
		{"reset abc falls back to backoff", []pdtest.Response{r429("abc")}, secs(1.1), ""},
		{"reset abc then Retry-After", []pdtest.Response{both}, secs(7.1), ""},
		{"reset 0", []pdtest.Response{r429("0")}, secs(1.1), ""},
		{"reset -5", []pdtest.Response{r429("-5")}, secs(1.1), ""},
		{"reset 9999 clamped", []pdtest.Response{r429("9999")}, secs(60.1),
			"pdab: rate limited (HTTP 429); waiting 60s before attempt 2/5: GET /teams/PTEAM01\n"},
		{"Retry-After only", []pdtest.Response{retryAfter("7")}, secs(7.1), ""},
		{"502", []pdtest.Response{{Status: 502}}, secs(1.1),
			"pdab: server error (HTTP 502); waiting 1s before attempt 2/5: GET /teams/PTEAM01\n"},
		{"503 twice", []pdtest.Response{{Status: 503}, {Status: 503}}, secs(1.1, 2.1), ""},
		{"504", []pdtest.Response{{Status: 504}}, secs(1.1), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := pdtest.New(t, nil, pdtest.Teams())
			srv.Script("/teams/", tc.script...)
			c, clock, log := newTestClient(t, srv)
			if err := getTeams(t, c); err != nil {
				t.Fatalf("get: %v", err)
			}
			if got := clock.Waits(); !slices.Equal(got, tc.wantWaits) {
				t.Errorf("waits = %v, want %v", got, tc.wantWaits)
			}
			if tc.wantLog != "" && log.String() != tc.wantLog {
				t.Errorf("log = %q, want %q", log.String(), tc.wantLog)
			}
		})
	}
}

func TestRetriesExhausted(t *testing.T) {
	srv := pdtest.New(t, nil, pdtest.Teams())
	srv.Script("/teams/", pdtest.Repeat(pdtest.Response{Status: 429}))
	c, clock, log := newTestClient(t, srv)
	err := getTeams(t, c)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Kind != KindRetriesExhausted || ae.Attempts != 5 {
		t.Fatalf("err = %#v, want RetriesExhausted after 5 attempts", err)
	}
	if got, want := clock.Waits(), secs(1.1, 2.1, 4.1, 8.1); !slices.Equal(got, want) {
		t.Errorf("waits = %v, want %v", got, want)
	}
	if got := strings.Count(log.String(), "\n"); got != 4 {
		t.Errorf("wait lines = %d, want 4", got)
	}
	if want := "gave up after 5 attempts in 15s; last: rate limited (HTTP 429)"; err.Error() != want {
		t.Errorf("Error() = %q, want %q", err.Error(), want)
	}
}

func TestDeadline(t *testing.T) {
	for _, tc := range []struct {
		reset    string
		attempts int
		waits    []time.Duration
	}{
		{"50", 3, secs(50.1, 50.1)}, // the third wait would end at 150.3 s
		{"60", 2, secs(60.1)},       // 60.1 + 60.1 > 120
	} {
		t.Run(tc.reset, func(t *testing.T) {
			srv := pdtest.New(t, nil, pdtest.Teams())
			srv.Script("/teams/", pdtest.Repeat(r429(tc.reset)))
			c, clock, _ := newTestClient(t, srv)
			err := getTeams(t, c)
			var ae *APIError
			if !errors.As(err, &ae) || ae.Kind != KindRetriesExhausted || ae.Attempts != tc.attempts {
				t.Fatalf("err = %v (attempts %d), want exhausted after %d", err, ae.Attempts, tc.attempts)
			}
			if got := clock.Waits(); !slices.Equal(got, tc.waits) {
				t.Errorf("waits = %v, want %v", got, tc.waits)
			}
		})
	}
}

func TestNonRetryableStatuses(t *testing.T) {
	cases := []struct {
		status int
		body   string
		kind   Kind
		want   string
	}{
		{401, `{"error":{"message":"Unauthorized","code":2006}}`, KindAuth,
			"API key rejected (HTTP 401, PD code 2006, request id rid-1); check PAGERDUTY_API_TOKEN"},
		{403, `{"error":{"message":"Forbidden","code":2010}}`, KindForbidden,
			"API key lacks permission (HTTP 403, PD code 2010, request id rid-1)"},
		{404, `{"error":{"message":"Not Found","code":2100}}`, KindNotFound,
			"not found (HTTP 404, PD code 2100, request id rid-1)"},
		{500, `{"error":{"message":"Internal Server Error","code":2001}}`, KindUnexpectedStatus,
			"unexpected response (HTTP 500, PD code 2001, request id rid-1): Internal Server Error"},
		{500, "<html><body>oops</body></html>\n", KindUnexpectedStatus,
			"unexpected response (HTTP 500, request id rid-1): <html><body>oops</body></html>"},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			srv := pdtest.New(t, nil, pdtest.Teams())
			srv.Script("/teams/", pdtest.Response{Status: tc.status, Body: tc.body,
				Header: http.Header{"X-Request-Id": {"rid-1"}}})
			c, clock, _ := newTestClient(t, srv)
			err := getTeams(t, c)
			var ae *APIError
			if !errors.As(err, &ae) || ae.Kind != tc.kind {
				t.Fatalf("err = %v, want kind %v", err, tc.kind)
			}
			if err.Error() != tc.want {
				t.Errorf("Error() = %q\n want %q", err.Error(), tc.want)
			}
			if len(clock.Waits()) != 0 {
				t.Errorf("waited %v; want no retry", clock.Waits())
			}
			if c.tripped {
				t.Error("breaker tripped by a non-retryable status")
			}
			if strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), "Authorization") {
				t.Error("error text leaks the key")
			}
		})
	}
}

func TestSnippetLimitsAndCleansBody(t *testing.T) {
	srv := pdtest.New(t, nil, pdtest.Teams())
	srv.Script("/teams/", pdtest.Response{Status: 500, Body: "line1\nline2\t" + strings.Repeat("x", 500)})
	c, _, _ := newTestClient(t, srv)
	var ae *APIError
	if err := getTeams(t, c); !errors.As(err, &ae) {
		t.Fatal(err)
	}
	if len(ae.Snippet) != 200 || strings.ContainsAny(ae.Snippet, "\n\t") {
		t.Errorf("snippet len %d, %q", len(ae.Snippet), ae.Snippet[:20])
	}
}

func TestDecodeErrors(t *testing.T) {
	t.Run("invalid JSON", func(t *testing.T) {
		srv := pdtest.New(t, nil, pdtest.Teams())
		srv.Script("/teams/", pdtest.Response{Status: 200, Body: "{not json"})
		c, _, _ := newTestClient(t, srv)
		if err := getTeams(t, c); !errors.Is(err, ErrDecode) {
			t.Fatalf("err = %v, want ErrDecode", err)
		}
	})
	t.Run("body over 10 MiB", func(t *testing.T) {
		srv := pdtest.New(t, nil, pdtest.Teams())
		srv.Script("/teams/", pdtest.Response{Status: 200, Body: strings.Repeat(" ", maxBody+1)})
		c, _, _ := newTestClient(t, srv)
		err := getTeams(t, c)
		if !errors.Is(err, ErrDecode) || !strings.HasSuffix(err.Error(), "body over 10 MiB") {
			t.Fatalf("err = %v, want ErrDecode body over 10 MiB", err)
		}
	})
}

func TestNetworkErrors(t *testing.T) {
	t.Run("timeout retries", func(t *testing.T) {
		srv := pdtest.New(t, nil, pdtest.Teams())
		srv.Script("/teams/", pdtest.Response{Delay: time.Second})
		c, clock, log := newTestClient(t, srv)
		c.http.Timeout = 50 * time.Millisecond
		if err := getTeams(t, c); err != nil {
			t.Fatalf("get: %v", err)
		}
		if len(clock.Waits()) != 1 || !strings.HasPrefix(log.String(), "pdab: network error; waiting 1s") {
			t.Errorf("waits %v, log %q", clock.Waits(), log.String())
		}
	})
	t.Run("connection refused is exhausted, no URL in text", func(t *testing.T) {
		srv := pdtest.New(t, nil, pdtest.Teams())
		c, _, _ := newTestClient(t, srv)
		srv.Close()
		err := getTeams(t, c)
		if !errors.Is(err, ErrRetriesExhausted) {
			t.Fatalf("err = %v, want exhausted", err)
		}
		if !strings.Contains(err.Error(), "last: network error: ") || strings.Contains(err.Error(), "http://") {
			t.Errorf("Error() = %q", err.Error())
		}
	})
}

func TestCircuitBreaker(t *testing.T) {
	srv := pdtest.New(t, nil, pdtest.Teams())
	srv.Script("/teams/", pdtest.Repeat(pdtest.Response{Status: 503}))
	c, clock, _ := newTestClient(t, srv)
	_ = getTeams(t, c)
	before, waits := len(srv.Requests()), len(clock.Waits())

	err := getTeams(t, c)
	if !errors.Is(err, ErrCircuitOpen) || !errors.Is(err, ErrRetriesExhausted) {
		t.Fatalf("err = %v, want circuit open wrapping retries exhausted", err)
	}
	if len(srv.Requests()) != before || len(clock.Waits()) != waits {
		t.Error("open circuit sent a request or waited")
	}
	if !strings.HasPrefix(err.Error(), "not sent: an earlier request gave up (gave up after 5 attempts") {
		t.Errorf("Error() = %q", err.Error())
	}
}

func TestBreakerNotTrippedBy404OrCancel(t *testing.T) {
	srv := pdtest.New(t, nil, pdtest.Teams())
	srv.Script("/teams/", pdtest.Response{Status: 404})
	c, clock, _ := newTestClient(t, srv)
	if err := getTeams(t, c); !errors.Is(err, ErrNotFound) {
		t.Fatalf("first: %v", err)
	}
	if err := getTeams(t, c); err != nil {
		t.Fatalf("after 404: %v", err)
	}

	srv.Script("/teams/", pdtest.Response{Status: 503})
	ctx, cancel := context.WithCancel(context.Background())
	clock.OnSleep(cancel)
	var out map[string]any
	if err := c.get(ctx, "/teams/PTEAM01", nil, &out); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if c.tripped {
		t.Error("cancellation tripped the breaker")
	}
}

func TestHeadersOnEveryRequest(t *testing.T) {
	srv := pdtest.New(t, nil, pdtest.Teams())
	srv.Script("/teams/", pdtest.Response{Status: 503})
	c, _, _ := newTestClient(t, srv)
	_ = getTeams(t, c)
	reqs := srv.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	for _, r := range reqs {
		if r.Header.Get("Authorization") != "Token token="+testKey ||
			r.Header.Get("Accept") != "application/vnd.pagerduty+json;version=2" {
			t.Errorf("headers = %v", r.Header)
		}
	}
}

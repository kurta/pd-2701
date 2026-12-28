package pd

import (
	"slices"
	"testing"
	"time"

	"pdab/internal/pd/pdtest"
)

func TestSummaryFormat(t *testing.T) {
	ms := time.Millisecond
	s := Stats{Requests: 6, Attempts: 7, OK: 6, Retried429: 1,
		OKLatencies: []time.Duration{240 * ms, 212 * ms, 611 * ms, 250 * ms, 230 * ms, 300 * ms},
		Backoff:     21300 * ms}
	want := []string{
		"stats: requests=6 attempts=7 ok=6 retried=1 (429=1, 5xx=0, network=0)",
		"stats: ok latency min=212ms median=245ms max=611ms",
		"stats: backoff total=21.3s",
	}
	if got := s.Summary(); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	s.OKLatencies = s.OKLatencies[:3] // odd count: 212, 240, 611
	if got := s.Summary()[1]; got != "stats: ok latency min=212ms median=240ms max=611ms" {
		t.Errorf("odd median: %q", got)
	}
}

func TestSummaryNoSuccess(t *testing.T) {
	if got := (Stats{}).Summary(); got[1] != "stats: ok latency n/a" || got[2] != "stats: backoff total=0.0s" {
		t.Errorf("got %q", got)
	}
}

// Five 503s: only attempts followed by a wait count as retried.
func TestStatsFiveFailures(t *testing.T) {
	srv := pdtest.New(t, nil, pdtest.Teams())
	srv.Script("/teams/", pdtest.Repeat(pdtest.Response{Status: 503}))
	c, _, _ := newTestClient(t, srv)
	_ = getTeams(t, c)
	want := []string{
		"stats: requests=1 attempts=5 ok=0 retried=4 (429=0, 5xx=4, network=0)",
		"stats: ok latency n/a",
		"stats: backoff total=15.4s",
	}
	if got := c.Stats().Summary(); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

package pd

import (
	"bytes"
	"math"
	"net/http"
	"testing"
	"time"

	"pdab/internal/pd/pdtest"
)

const testKey = "test-key-SECRET"

// testJitter is the fixed jitter every test uses, so waits are exact.
const testJitter = 100 * time.Millisecond

// newTestClient builds a client pointed at srv, with a fake clock, a fixed
// 100 ms jitter, and a buffer that captures wait lines.
func newTestClient(t *testing.T, srv *pdtest.Server) (*Client, *pdtest.Clock, *bytes.Buffer) {
	t.Helper()
	clock := pdtest.NewClock()
	log := &bytes.Buffer{}
	c := New(testKey, log, Hooks{
		BaseURL: srv.URL(),
		HTTP:    &http.Client{Timeout: 2 * time.Second},
		Sleep:   clock.Sleep,
		Jitter:  func() time.Duration { return testJitter },
		Now:     clock.Now,
	})
	return c, clock, log
}

func r429(reset string) pdtest.Response {
	h := http.Header{}
	if reset != "" {
		h.Set("Ratelimit-Reset", reset)
	}
	return pdtest.Response{Status: 429, Header: h, Body: `{"error":{"message":"Rate Limit Exceeded","code":2020}}`}
}

func secs(fs ...float64) []time.Duration {
	out := make([]time.Duration, len(fs))
	for i, f := range fs {
		out[i] = time.Duration(math.Round(f*1000)) * time.Millisecond
	}
	return out
}

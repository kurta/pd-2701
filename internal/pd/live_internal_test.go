//go:build live

package pd

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
)

// TestLivePaging checks real offset paging against the live account at a
// small page size. Run with:
//
//	PAGERDUTY_API_TOKEN=$(op read …) go test -tags live ./internal/pd
func TestLivePaging(t *testing.T) {
	key := strings.TrimSpace(os.Getenv("PAGERDUTY_API_TOKEN"))
	if key == "" {
		t.Skip("PAGERDUTY_API_TOKEN not set")
	}
	ctx := context.Background()

	// The total comes from a second client, so it doesn't count against the
	// paging client's request total.
	var tot struct {
		Total int `json:"total"`
	}
	t2 := New(key, nil, Hooks{})
	if err := t2.get(ctx, "/users", url.Values{"limit": {"1"}, "total": {"true"}}, &tot); err != nil {
		t.Fatal(err)
	}

	const size = 7
	c := New(key, nil, Hooks{})
	seen := map[string]bool{}
	err := c.ListUsers(ctx, ListFilter{}, size, func() error { return nil }, func(us []User) error {
		for _, u := range us {
			seen[u.ID] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wantPages := (tot.Total + size - 1) / size
	if len(seen) != tot.Total {
		t.Errorf("unique users = %d, total = %d", len(seen), tot.Total)
	}
	if got := c.Stats().Requests; got != wantPages || got < 2 {
		t.Errorf("requests = %d, want ceil(%d/%d) = %d (and more than 1)", got, tot.Total, size, wantPages)
	}
	t.Logf("total=%d pages=%d", tot.Total, c.Stats().Requests)
}

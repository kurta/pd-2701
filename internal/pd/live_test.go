//go:build live

package pd_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"pdab/internal/output"
	"pdab/internal/pd"
)

var errStop = errors.New("stop after one page")

// TestLiveGetUserIncludes fetches one real user and checks that the includes
// return full records and that no calendar URL survives flattening. It
// prints no personal data.
func TestLiveGetUserIncludes(t *testing.T) {
	key := strings.TrimSpace(os.Getenv("PAGERDUTY_API_TOKEN"))
	if key == "" {
		t.Skip("PAGERDUTY_API_TOKEN not set")
	}
	ctx := context.Background()
	c := pd.New(key, nil, pd.Hooks{})

	var id string
	err := c.ListUsers(ctx, pd.ListFilter{}, 1, func() error { return nil }, func(us []pd.User) error {
		id = us[0].ID
		return errStop
	})
	if !errors.Is(err, errStop) {
		t.Fatalf("listing first user: %v", err)
	}
	u, err := c.GetUser(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	cms, _ := u["contact_methods"].([]any)
	for _, e := range cms {
		if m, _ := e.(map[string]any); strings.HasSuffix(m["type"].(string), "_reference") {
			t.Errorf("contact method came back as a reference: %v", m["type"])
		}
	}
	rows, warnings := output.FlattenUser(u)
	if len(warnings) != 0 {
		t.Errorf("reference warnings: %v", warnings)
	}
	for _, r := range rows {
		if strings.Contains(r.Field, "cal_url") || strings.Contains(r.Field, "calendar_urls") {
			t.Errorf("calendar field in output: %s", r.Field)
		}
	}
	t.Logf("rows=%d", len(rows))
}

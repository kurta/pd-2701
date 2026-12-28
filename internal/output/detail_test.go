package output

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"pdab/internal/pd/pdtest"
)

func fields(rows []Row) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Field
	}
	return out
}

func value(rows []Row, field string) (string, bool) {
	for _, r := range rows {
		if r.Field == field {
			return r.Value, true
		}
	}
	return "", false
}

func TestFlattenOrderAndGrouping(t *testing.T) {
	rows, warn := FlattenUser(pdtest.UserFull())
	f := fields(rows)
	if !slices.Equal(f[:3], []string{"id", "name", "login_email"}) {
		t.Fatalf("first fields = %v", f[:3])
	}
	if len(warn) != 0 {
		t.Errorf("warnings = %v", warn)
	}
	// Contact groups come next, in group order, before any other field.
	var groups []string
	for _, x := range f[3:] {
		g := strings.SplitN(strings.SplitN(x, "[", 2)[0], ".", 2)[0]
		if len(groups) == 0 || groups[len(groups)-1] != g {
			groups = append(groups, g)
		}
	}
	if !slices.Equal(groups[:4], []string{"contact_email", "phone", "sms", "push"}) {
		t.Errorf("group order = %v", groups)
	}
	if v, _ := value(rows, "login_email"); v != "fixture@example.com" {
		t.Errorf("login_email = %q", v)
	}
	if v, _ := value(rows, "contact_email[0].address"); v != "fixture.home@example.com" {
		t.Errorf("contact email = %q", v)
	}
	if _, ok := value(rows, "phone[1].address"); !ok {
		t.Error("second phone missing")
	}
	if v, _ := value(rows, "billing_ref"); v != "123456789012345678" {
		t.Errorf("large integer = %q", v)
	}
	if v, ok := value(rows, "coordinated_incidents"); !ok || v != "[]" {
		t.Errorf("empty list = %q %v", v, ok)
	}
	if v, ok := value(rows, "teams[0].description"); !ok || v != "" {
		t.Errorf("null = %q %v", v, ok)
	}
	if v, _ := value(rows, "billed"); v != "true" {
		t.Errorf("bool = %q", v)
	}
}

func TestFlattenRemovesCalendarFields(t *testing.T) {
	u := pdtest.UserOwner()
	if _, ok := u["http_cal_url"]; !ok {
		t.Fatal("fixture lost its calendar fields")
	}
	u["teams"] = []any{map[string]any{"id": "T", "web_cal_url": "webcal://x", "calendar_urls": map[string]any{"a": "b"}}}
	rows, _ := FlattenUser(u)
	for _, r := range rows {
		if strings.Contains(r.Field, "cal_url") || strings.Contains(r.Field, "calendar_urls") ||
			strings.Contains(r.Value, "feed-secret") {
			t.Errorf("calendar data leaked: %v", r)
		}
	}
}

func TestFlattenReferencesAndUnknownTypes(t *testing.T) {
	u := map[string]any{"id": "PX", "name": "X", "email": "x@example.com", "contact_methods": []any{
		map[string]any{"id": "C1", "type": "email_contact_method_reference"},
		map[string]any{"id": "C2", "type": "whatsapp_contact_method"},
	}}
	rows, warn := FlattenUser(u)
	if !slices.Equal(warn, []string{"contact_methods"}) {
		t.Errorf("warnings = %v", warn)
	}
	if v, _ := value(rows, "contact_email[0].id"); v != "C1" {
		t.Errorf("reference not grouped as base type: %v", fields(rows))
	}
	if v, _ := value(rows, "contact_method.whatsapp_contact_method[0].id"); v != "C2" {
		t.Errorf("unknown type: %v", fields(rows))
	}
}

func TestNumericIndexOrder(t *testing.T) {
	teams := make([]any, 11)
	for i := range teams {
		teams[i] = map[string]any{"id": json.Number("1")}
	}
	rows, _ := FlattenUser(map[string]any{"id": "P", "teams": teams})
	f := fields(rows)
	i2, i10 := slices.Index(f, "teams[2].id"), slices.Index(f, "teams[10].id")
	if i2 < 0 || i10 < 0 || i2 > i10 {
		t.Errorf("teams[2] at %d, teams[10] at %d", i2, i10)
	}
}

func TestFlattenDeterministic(t *testing.T) {
	first, _ := FlattenUser(pdtest.UserFull())
	for range 100 {
		again, _ := FlattenUser(pdtest.UserFull())
		if !slices.Equal(first, again) {
			t.Fatal("order changed between runs")
		}
	}
}

func writeDetail(t *testing.T, format string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := NewDetailWriter(format, &b)
	if err := w.Begin(); err != nil {
		t.Fatal(err)
	}
	for _, u := range []map[string]any{pdtest.UserFull(), pdtest.UserOwner()} {
		rows, _ := FlattenUser(u)
		if err := w.User(rows); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestDetailGolden(t *testing.T) {
	golden(t, "detail_table.golden", writeDetail(t, "table"))
	golden(t, "detail_csv.golden", writeDetail(t, "csv"))
}

func TestDetailCSVHeaderWithNoUsers(t *testing.T) {
	var b bytes.Buffer
	w := NewDetailWriter("csv", &b)
	_ = w.Begin()
	_ = w.Flush()
	if b.String() != "user_id,field,value\n" {
		t.Errorf("got %q", b.String())
	}
}

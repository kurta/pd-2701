package output

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pdab/internal/pd"
	"pdab/internal/pd/pdtest"
)

// update rewrites the golden files. It is declared once, here; detail_test.go
// uses it too. Run: go test ./internal/output -update
var update = flag.Bool("update", false, "rewrite golden files")

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from golden file:\n--- got ---\n%s", name, got)
	}
}

func fixtureUsers(t *testing.T) []pd.User {
	t.Helper()
	var us []pd.User
	if err := pdtest.ToUsers(pdtest.Users49(), &us); err != nil {
		t.Fatal(err)
	}
	return us
}

func writeList(t *testing.T, format string, us []pd.User) string {
	t.Helper()
	var b bytes.Buffer
	w := NewListWriter(format, &b)
	if err := w.Header(); err != nil {
		t.Fatal(err)
	}
	if err := w.Rows(us); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestListGolden(t *testing.T) {
	us := fixtureUsers(t)
	golden(t, "list_table.golden", []byte(writeList(t, "table", us)))
	golden(t, "list_csv.golden", []byte(writeList(t, "csv", us)))
}

func TestTableTruncationAndPadding(t *testing.T) {
	long := strings.Repeat("n", 30)
	out := writeList(t, "table", []pd.User{{ID: "PABCDEFGH", Name: long}, {ID: "P1", Name: "é"}})
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if !strings.HasPrefix(lines[0], "id       name") {
		t.Errorf("header = %q", lines[0])
	}
	if want := "PABCDEFGH  " + strings.Repeat("n", 23) + ">  -"; !strings.HasPrefix(lines[1], want) {
		t.Errorf("long row = %q, want prefix %q", lines[1], want)
	}
	// é counts as one rune: the next column starts at the same place.
	if want := "P1       é" + strings.Repeat(" ", 23) + "  -"; !strings.HasPrefix(lines[2], want) {
		t.Errorf("rune row = %q", lines[2])
	}
	for _, l := range lines {
		if strings.HasSuffix(l, " ") {
			t.Errorf("trailing space: %q", l)
		}
	}
	// A value exactly at the width is unchanged.
	if got := fit(strings.Repeat("x", 24), 24); got != strings.Repeat("x", 24) {
		t.Errorf("fit at width = %q", got)
	}
}

func TestCSVEmptyCellsAndQuoting(t *testing.T) {
	u := pd.User{ID: "P1", Name: `Name, "Quoted"`, ContactMethods: []pd.ContactMethod{
		{Type: "email_contact_method", Label: "a,b", Address: "x@example.com"}}}
	out := writeList(t, "csv", []pd.User{u})
	want := "id,name,login_email,phone,sms,contact_email\n" +
		`P1,"Name, ""Quoted""",,,,"a,b:x@example.com"` + "\n"
	if out != want {
		t.Errorf("got  %q\nwant %q", out, want)
	}
}

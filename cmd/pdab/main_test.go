package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"pdab/internal/pd"
	"pdab/internal/pd/pdtest"
)

type cli struct {
	t      *testing.T
	srv    *pdtest.Server
	clock  *pdtest.Clock
	env    map[string]string
	files  map[string]string
	stdin  string
	stdout io.Writer
	out    bytes.Buffer
	errb   bytes.Buffer
	ctx    context.Context
}

func newCLI(t *testing.T, users []map[string]any) *cli {
	srv := pdtest.New(t, users, pdtest.Teams())
	return &cli{t: t, srv: srv, clock: pdtest.NewClock(), ctx: context.Background(),
		env: map[string]string{"PAGERDUTY_API_TOKEN": "key\n"}, files: map[string]string{}}
}

func detailUsers() []map[string]any {
	users := pdtest.ServerUsers49()
	return append(users, pdtest.ServerUserFull(), pdtest.ServerUserOwner())
}

func (c *cli) run(args ...string) int {
	c.out.Reset()
	c.errb.Reset()
	var stdout io.Writer = &c.out
	if c.stdout != nil {
		stdout = c.stdout
	}
	return run(c.ctx, runEnv{
		Args:   args,
		Getenv: func(k string) string { return c.env[k] },
		Open: func(p string) (io.ReadCloser, error) {
			s, ok := c.files[p]
			if !ok {
				return nil, os.ErrNotExist
			}
			return io.NopCloser(strings.NewReader(s)), nil
		},
		Stdin:  strings.NewReader(c.stdin),
		Stdout: stdout,
		Stderr: &c.errb,
		Hooks: pd.Hooks{
			BaseURL: c.srv.URL(),
			HTTP:    &http.Client{Timeout: 2 * time.Second},
			Sleep:   c.clock.Sleep,
			Jitter:  func() time.Duration { return 100 * time.Millisecond },
			Now:     c.clock.Now,
		},
	})
}

func (c *cli) expect(code, want int) {
	c.t.Helper()
	if code != want {
		c.t.Fatalf("exit = %d, want %d\nstdout:\n%s\nstderr:\n%s", code, want, c.out.String(), c.errb.String())
	}
}

func (c *cli) stderrIs(lines ...string) {
	c.t.Helper()
	want := strings.Join(lines, "\n") + "\n"
	if len(lines) == 0 {
		want = ""
	}
	if c.errb.String() != want {
		c.t.Errorf("stderr =\n%s\nwant\n%s", c.errb.String(), want)
	}
}

func (c *cli) stderrStarts(prefix string) {
	c.t.Helper()
	if !strings.HasPrefix(c.errb.String(), prefix) {
		c.t.Errorf("stderr = %q, want prefix %q", c.errb.String(), prefix)
	}
}

func (c *cli) lines() []string {
	return strings.Split(strings.TrimSuffix(c.out.String(), "\n"), "\n")
}

func (c *cli) userRequests() []string {
	var out []string
	for _, r := range c.srv.Requests() {
		if strings.HasPrefix(r.Path, "/users/") {
			out = append(out, r.Path)
		}
	}
	return out
}

func r429(reset int) pdtest.Response {
	return pdtest.Response{Status: 429, Header: http.Header{"Ratelimit-Reset": {fmt.Sprint(reset)}},
		Body: `{"error":{"message":"Rate Limit Exceeded","code":2020}}`}
}

// CUJ 1: list everyone.
func TestCUJ1ListEveryone(t *testing.T) {
	c := newCLI(t, pdtest.ServerUsers49())
	c.expect(c.run("list"), 0)
	if n := len(c.lines()); n != 50 {
		t.Errorf("lines = %d, want header + 49", n)
	}
	c.stderrIs()
}

// CUJ 2: details for two users, one of whom owns the key.
func TestCUJ2Detail(t *testing.T) {
	c := newCLI(t, detailUsers())
	c.expect(c.run("detail", "--id-list", "PFULL01,POWNER1", "--format", "csv"), 0)
	out := c.out.String()
	if !strings.HasPrefix(out, "user_id,field,value\nPFULL01,id,PFULL01\n") || !strings.Contains(out, "POWNER1,phone[0].address,") {
		t.Errorf("stdout =\n%s", out)
	}
	if strings.Contains(out, "cal_url") || strings.Contains(out, "feed-secret") {
		t.Error("calendar URL printed")
	}
	c.stderrIs()
}

// CUJ 3: one wrong ID among three.
func TestCUJ3OneBadID(t *testing.T) {
	c := newCLI(t, detailUsers())
	c.expect(c.run("detail", "--id-list", "PU00001,PBAD,PU00002"), 1)
	c.stderrIs(
		"pdab: detail PBAD: not found (HTTP 404, PD code 2100, request id fake-2)",
		"pdab: detail: 1 of 3 IDs failed")
	if !strings.Contains(c.out.String(), "PU00001  id") || !strings.Contains(c.out.String(), "PU00002  id") {
		t.Error("good IDs missing from output")
	}
}

// CUJ 4: rate limited once, then the listing completes.
func TestCUJ4RateLimit(t *testing.T) {
	c := newCLI(t, pdtest.ServerUsers49())
	c.srv.Script("/users", r429(20))
	c.expect(c.run("list"), 0)
	c.stderrIs("pdab: rate limited (HTTP 429); waiting 20s before attempt 2/5: GET /users")
	if w := c.clock.Waits(); len(w) != 1 || w[0] != 20100*time.Millisecond {
		t.Errorf("waits = %v", w)
	}
}

// CUJ 5: page 3 fails on every attempt.
func TestCUJ5FailsPartway(t *testing.T) {
	c := newCLI(t, pdtest.ServerUsers49())
	c.srv.Script("/users", pdtest.Pass, pdtest.Pass, pdtest.Repeat(pdtest.Response{Status: 503}))
	c.expect(c.run("list", "--page-size", "10", "--format", "csv"), 3)
	if n := len(c.lines()); n != 21 {
		t.Errorf("stdout lines = %d, want header + 20", n)
	}
	c.stderrIs(
		"pdab: server error (HTTP 503); waiting 1s before attempt 2/5: GET /users",
		"pdab: server error (HTTP 503); waiting 2s before attempt 3/5: GET /users",
		"pdab: server error (HTTP 503); waiting 4s before attempt 4/5: GET /users",
		"pdab: server error (HTTP 503); waiting 8s before attempt 5/5: GET /users",
		"pdab: list incomplete: printed 20 users before error: gave up after 5 attempts in 15s; last: server error (HTTP 503)")
}

// CUJ 6: missing and revoked keys.
func TestCUJ6Keys(t *testing.T) {
	c := newCLI(t, pdtest.ServerUsers49())
	c.env = map[string]string{"PAGERDUTY_API_TOKEN": "  \n"}
	c.expect(c.run("list"), 2)
	c.stderrStarts("pdab: no API key: set PAGERDUTY_API_TOKEN\n\nUsage:")
	if n := len(c.srv.Requests()); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}

	c = newCLI(t, pdtest.ServerUsers49())
	c.srv.Script("/users", pdtest.Response{Status: 401, Body: `{"error":{"message":"Unauthorized","code":2006}}`})
	c.expect(c.run("list"), 3)
	c.stderrIs("pdab: list: API key rejected (HTTP 401, PD code 2006); check PAGERDUTY_API_TOKEN")
	if c.out.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", c.out.String())
	}
}

// CUJ 7: team filter.
func TestCUJ7Team(t *testing.T) {
	c := newCLI(t, pdtest.ServerUsers49())
	c.expect(c.run("list", "--team-id", "PTEAM01"), 0)
	if n := len(c.lines()); n != 14 {
		t.Errorf("lines = %d, want header + 13", n)
	}

	c.expect(c.run("list", "--team-id", "PTEAMO1"), 2)
	c.stderrIs("pdab: list: team not found: PTEAMO1 (HTTP 404, PD code 6001, request id fake-3)")
	if c.out.Len() != 0 {
		t.Error("printed rows for a missing team")
	}

	before := len(c.srv.Requests())
	c.expect(c.run("list", "--team-id", "PTEAM-01"), 2)
	c.stderrStarts(`pdab: invalid team ID "PTEAM-01": IDs may contain only letters and digits` + "\n")
	if len(c.srv.Requests()) != before {
		t.Error("invalid team ID made a request")
	}
}

// CUJ 8: stray separators and path-like IDs.
func TestCUJ8IDList(t *testing.T) {
	c := newCLI(t, detailUsers())
	c.expect(c.run("detail", "--id-list", "PU00001,,PU00002,"), 0)
	if got := c.userRequests(); len(got) != 2 {
		t.Errorf("user requests = %v", got)
	}
	for _, r := range c.srv.Requests() {
		if r.Path == "/users/" || r.Path == "/users" {
			t.Errorf("list endpoint requested: %v", r.Path)
		}
	}
	c.expect(c.run("detail", "--id-list", ","), 2)
	c.stderrStarts("pdab: no IDs given\n")

	before := len(c.srv.Requests())
	c.expect(c.run("detail", "--id-list", "PU00001,.."), 2)
	c.stderrStarts(`pdab: invalid user ID "..": IDs may contain only letters and digits` + "\n")
	if len(c.srv.Requests()) != before {
		t.Error("invalid ID made a request")
	}
}

// CUJ 9: the key is blocked from the third ID on; the breaker stops the run.
func TestCUJ9CircuitBreaker(t *testing.T) {
	c := newCLI(t, detailUsers())
	var ids []string
	for i := 1; i <= 10; i++ {
		ids = append(ids, fmt.Sprintf("PU%05d", i))
	}
	c.files["ids.txt"] = "# ten users\n" + strings.Join(ids, "\n") + "\n"
	c.srv.Script("/users/PU00003", pdtest.Repeat(r429(16)))
	c.expect(c.run("detail", "--file", "ids.txt"), 3)
	wait := func(n int) string {
		return fmt.Sprintf("pdab: rate limited (HTTP 429); waiting 16s before attempt %d/5: GET /users/PU00003", n)
	}
	c.stderrIs(wait(2), wait(3), wait(4), wait(5),
		"pdab: detail PU00003: gave up after 5 attempts in 1m4s; last: rate limited (HTTP 429, PD code 2020)",
		"pdab: detail: stopped after PU00003 gave up; skipped 7 remaining IDs")
	for _, p := range c.userRequests() {
		if p != "/users/PU00001" && p != "/users/PU00002" && p != "/users/PU00003" {
			t.Errorf("requested %s after the breaker tripped", p)
		}
	}
	if strings.Count(c.out.String(), "  id  ") != 2 {
		t.Errorf("want two blocks:\n%s", c.out.String())
	}
}

func TestZeroUsersPrintsHeader(t *testing.T) {
	c := newCLI(t, nil)
	c.expect(c.run("list"), 0)
	if lines := c.lines(); len(lines) != 1 || !strings.HasPrefix(lines[0], "id ") {
		t.Errorf("stdout = %q", c.out.String())
	}
}

func TestStalledFirstPage(t *testing.T) {
	c := newCLI(t, nil)
	c.srv.Script("/users", pdtest.Response{Status: 200, Body: `{"users":[],"more":true}`})
	c.expect(c.run("list", "--format", "csv"), 3)
	c.stderrIs("pdab: list incomplete: printed 0 users before error: PagerDuty reported more users but sent an empty page at offset 0")
	if c.out.String() != "id,name,login_email,phone,sms,contact_email\n" {
		t.Errorf("stdout = %q", c.out.String())
	}
}

func TestUsageErrors(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{}, "pdab: no command given"},
		{[]string{"bogus"}, `pdab: unknown command "bogus"`},
		{[]string{"list", "extra"}, `pdab: unexpected argument "extra"`},
		{[]string{"detail", "PU00001"}, `pdab: unexpected argument "PU00001"; IDs go in --id-list`},
		{[]string{"list", "-x"}, "pdab: flag provided but not defined: -x"},
		{[]string{"detail", "--id-list", "PA", "--file", "f"}, "pdab: use exactly one of --id-list or --file"},
		{[]string{"detail"}, "pdab: use exactly one of --id-list or --file"},
		{[]string{"detail", "--id-list", ""}, "pdab: no IDs given"},
		{[]string{"list", "--team-id", ""}, "pdab: --team-id is empty"},
		{[]string{"list", "--page-size", "0"}, "pdab: --page-size must be 1-100, got 0"},
		{[]string{"list", "--page-size", "101"}, "pdab: --page-size must be 1-100, got 101"},
		{[]string{"list", "--format", "json"}, `pdab: --format must be table or csv, got "json"`},
		{[]string{"detail", "--file", "missing.txt"}, `pdab: cannot read --file "missing.txt": file does not exist`},
	}
	for _, tc := range cases {
		c := newCLI(t, nil)
		c.expect(c.run(tc.args...), 2)
		c.stderrStarts(tc.want + "\n\n")
		if len(c.srv.Requests()) != 0 {
			t.Errorf("%v made a request", tc.args)
		}
	}
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"-h"}, {"--help"}, {"list", "-h"}, {"detail", "--help"}} {
		c := newCLI(t, nil)
		c.expect(c.run(args...), 0)
		if !strings.Contains(c.out.String(), "Usage") || c.errb.Len() != 0 {
			t.Errorf("%v: stdout %q stderr %q", args, c.out.String(), c.errb.String())
		}
	}
}

func TestFileFromStdin(t *testing.T) {
	c := newCLI(t, detailUsers())
	c.stdin = "PU00001 PU00002\n\n#comment\nPU00001\r\n"
	c.expect(c.run("detail", "--file", "-", "--format", "csv"), 0)
	if got := c.userRequests(); len(got) != 2 {
		t.Errorf("requests = %v", got)
	}
}

// failingWriter fails on the nth call to Write.
type failingWriter struct {
	n, calls int
	buf      bytes.Buffer
}

func (w *failingWriter) Write(p []byte) (int, error) {
	w.calls++
	if w.calls >= w.n {
		return 0, errors.New("disk full")
	}
	return w.buf.Write(p)
}

func TestStdoutWriteErrors(t *testing.T) {
	c := newCLI(t, pdtest.ServerUsers49())
	c.stdout = &failingWriter{n: 3} // header, page 1, then page 2 fails
	c.expect(c.run("list", "--page-size", "10", "--format", "csv"), 3)
	c.stderrIs("pdab: list incomplete: printed 10 users before error: disk full")

	c = newCLI(t, detailUsers())
	c.stdout = &failingWriter{n: 1}
	c.expect(c.run("detail", "--id-list", "PU00001,PU00002"), 3)
	c.stderrIs("pdab: detail: disk full")
}

func TestReferenceWarning(t *testing.T) {
	c := newCLI(t, detailUsers())
	c.srv.Script("/users/PU00002", pdtest.Response{Status: 200, Body: `{"user":{"id":"PU00002","name":"User 02",
		"contact_methods":[{"id":"C1","type":"email_contact_method_reference"}]}}`})
	c.expect(c.run("detail", "--id-list", "PU00002"), 0)
	c.stderrIs("pdab: detail PU00002: contact_methods came back as references; details may be incomplete")
}

func TestRejectedStopsDetail(t *testing.T) {
	c := newCLI(t, detailUsers())
	c.srv.Script("/users/PU00002", pdtest.Response{Status: 401})
	c.expect(c.run("detail", "--id-list", "PU00001,PU00002,PU00003"), 3)
	c.stderrIs(
		"pdab: detail PU00002: API key rejected (HTTP 401); check PAGERDUTY_API_TOKEN",
		"pdab: detail: stopped after PU00002 was rejected; skipped 1 remaining IDs")
}

func TestTeamCheckRetriesExhausted(t *testing.T) {
	c := newCLI(t, pdtest.ServerUsers49())
	c.srv.Script("/teams/", pdtest.Repeat(pdtest.Response{Status: 503}))
	c.expect(c.run("list", "--team-id", "PTEAM01"), 3)
	if !strings.HasSuffix(c.errb.String(),
		"pdab: list: gave up after 5 attempts in 15s; last: server error (HTTP 503)\n") {
		t.Errorf("stderr = %q", c.errb.String())
	}
}

func TestAllIDsFail(t *testing.T) {
	c := newCLI(t, nil)
	c.expect(c.run("detail", "--id-list", "PA,PB,PC", "--format", "csv"), 1)
	if c.out.String() != "user_id,field,value\n" {
		t.Errorf("stdout = %q", c.out.String())
	}
	if !strings.HasSuffix(c.errb.String(), "pdab: detail: 3 of 3 IDs failed\n") {
		t.Errorf("stderr = %q", c.errb.String())
	}
}

func TestInterruptDuringWait(t *testing.T) {
	c := newCLI(t, pdtest.ServerUsers49())
	ctx, cancel := context.WithCancel(context.Background())
	c.ctx = ctx
	c.clock.OnSleep(cancel)
	c.srv.Script("/users", r429(20))
	c.expect(c.run("list"), 130)
	c.stderrIs(
		"pdab: rate limited (HTTP 429); waiting 20s before attempt 2/5: GET /users",
		"pdab: interrupted")
}

func TestInterruptStopsDetail(t *testing.T) {
	c := newCLI(t, detailUsers())
	ctx, cancel := context.WithCancel(context.Background())
	c.ctx = ctx
	c.clock.OnSleep(cancel)
	c.srv.Script("/users/PU00002", pdtest.Response{Status: 503})
	c.expect(c.run("detail", "--id-list", "PU00001,PU00002,PU00003"), 130)
	for _, p := range c.userRequests() {
		if p == "/users/PU00003" {
			t.Error("requested an ID after Ctrl-C")
		}
	}
	if strings.Contains(c.errb.String(), "detail PU00002") {
		t.Errorf("per-ID line printed for an interrupt: %q", c.errb.String())
	}
}

func TestStatsAfterFailure(t *testing.T) {
	c := newCLI(t, pdtest.ServerUsers49())
	c.srv.Script("/users", pdtest.Repeat(pdtest.Response{Status: 503}))
	c.expect(c.run("list", "--stats"), 3)
	lines := strings.Split(strings.TrimSuffix(c.errb.String(), "\n"), "\n")
	tail := lines[len(lines)-4:]
	if !strings.HasPrefix(tail[0], "pdab: list: gave up") ||
		tail[1] != "stats: requests=1 attempts=5 ok=0 retried=4 (429=0, 5xx=4, network=0)" ||
		tail[2] != "stats: ok latency n/a" || tail[3] != "stats: backoff total=15.4s" {
		t.Errorf("stderr tail = %q", tail)
	}
}

func TestExitCodeTable(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{nil, 0},
		{context.Canceled, 130},
		{fmt.Errorf("wrapped: %w", context.Canceled), 130},
		{usagef("x"), 2},
		{pd.ErrInvalidID, 2},
		{&pd.TeamNotFoundError{ID: "P", API: &pd.APIError{Kind: pd.KindNotFound}}, 2},
		{errDetailPartial, 1},
		{pd.ErrCircuitOpen, 3},
		{errors.New("other"), 3},
	}
	for _, tc := range cases {
		if got := exitCode(tc.err); got != tc.want {
			t.Errorf("exitCode(%v) = %d, want %d", tc.err, got, tc.want)
		}
	}
}

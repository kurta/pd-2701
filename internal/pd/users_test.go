package pd

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"pdab/internal/pd/pdtest"
)

type pageLog struct {
	first int
	pages [][]User
}

func (p *pageLog) list(t *testing.T, c *Client, f ListFilter, size int) error {
	t.Helper()
	return c.ListUsers(context.Background(), f, size,
		func() error { p.first++; return nil },
		func(us []User) error { p.pages = append(p.pages, us); return nil })
}

func (p *pageLog) ids() []string {
	var out []string
	for _, pg := range p.pages {
		for _, u := range pg {
			out = append(out, u.ID)
		}
	}
	return out
}

func TestListUsersPaging(t *testing.T) {
	srv := pdtest.New(t, pdtest.ServerUsers49(), nil)
	c, _, _ := newTestClient(t, srv)
	var p pageLog
	if err := p.list(t, c, ListFilter{}, 7); err != nil {
		t.Fatal(err)
	}
	ids := p.ids()
	if len(p.pages) != 7 || len(ids) != 49 || ids[0] != "PU00001" || ids[48] != "PU00049" || p.first != 1 {
		t.Fatalf("pages=%d users=%d first=%d", len(p.pages), len(ids), p.first)
	}
	reqs := srv.Requests()
	last := reqs[len(reqs)-1].Query
	if last.Get("offset") != "42" || last.Get("include[]") != "contact_methods" {
		t.Errorf("last query = %v", last)
	}
	// Contact methods decode into the typed struct (the json tag matters).
	if u := p.pages[0][0]; len(u.ContactMethods) != 3 || u.ContactMethods[1].CountryCode != 1 {
		t.Errorf("contact methods = %+v", u.ContactMethods)
	}
}

func TestListUsersOneRequestAtPageSize100(t *testing.T) {
	srv := pdtest.New(t, pdtest.ServerUsers49(), nil)
	c, _, _ := newTestClient(t, srv)
	var p pageLog
	if err := p.list(t, c, ListFilter{}, 100); err != nil || len(srv.Requests()) != 1 {
		t.Fatalf("err %v, requests %d", err, len(srv.Requests()))
	}
}

func TestListUsersDuplicateAcrossPages(t *testing.T) {
	users := pdtest.ServerUsers49()[:10]
	srv := pdtest.New(t, users, nil)
	c, _, _ := newTestClient(t, srv)
	var p pageLog
	err := c.ListUsers(context.Background(), ListFilter{}, 5, func() error { return nil },
		func(us []User) error {
			p.pages = append(p.pages, us)
			// A user is added at the front, shifting everyone down by one:
			// the next page repeats user 5.
			srv.SetUsers(append([]map[string]any{{"id": "PNEW001", "name": "New"}}, users...))
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	ids := p.ids()
	seen := map[string]int{}
	for _, id := range ids {
		seen[id]++
	}
	for id, n := range seen {
		if n > 1 {
			t.Errorf("%s delivered %d times", id, n)
		}
	}
}

func TestListUsersAllDuplicatePageSkipsOnPage(t *testing.T) {
	users := pdtest.ServerUsers49()[:4]
	srv := pdtest.New(t, users, nil)
	c, _, _ := newTestClient(t, srv)
	calls := 0
	_ = c.ListUsers(context.Background(), ListFilter{}, 2, func() error { return nil },
		func(us []User) error {
			calls++
			// After page 1, the data shifts by two, so page 2 repeats page 1.
			srv.SetUsers(append(append([]map[string]any{}, users[:2]...), users...))
			return nil
		})
	if calls != 2 { // page 1, then page 3; page 2 was all duplicates
		t.Errorf("onPage calls = %d, want 2", calls)
	}
}

func TestListUsersEmptyFirstPage(t *testing.T) {
	srv := pdtest.New(t, nil, nil)
	c, _, _ := newTestClient(t, srv)
	var p pageLog
	if err := p.list(t, c, ListFilter{}, 10); err != nil || p.first != 1 || len(p.pages) != 0 {
		t.Fatalf("err %v first %d pages %d", err, p.first, len(p.pages))
	}
}

func TestListUsersStalled(t *testing.T) {
	srv := pdtest.New(t, nil, nil)
	srv.Script("/users", pdtest.Response{Status: 200, Body: `{"users":[],"more":true}`})
	c, _, _ := newTestClient(t, srv)
	var p pageLog
	err := p.list(t, c, ListFilter{}, 10)
	if !errors.Is(err, ErrPagingStalled) || err.Error() != "PagerDuty reported more users but sent an empty page at offset 0" {
		t.Fatalf("err = %v", err)
	}
}

func TestListUsersCap(t *testing.T) {
	users := make([]map[string]any, 10050)
	for i := range users {
		users[i] = map[string]any{"id": fmt.Sprintf("P%06d", i), "name": "u"}
	}
	srv := pdtest.New(t, users, nil)
	c, _, _ := newTestClient(t, srv)
	var p pageLog
	if err := p.list(t, c, ListFilter{}, 100); !errors.Is(err, ErrPagingCap) {
		t.Fatalf("err = %v, want ErrPagingCap", err)
	}
	reqs := srv.Requests()
	last := reqs[len(reqs)-1].Query
	if len(reqs) != 100 || last.Get("offset") != "9900" || last.Get("limit") != "100" {
		t.Errorf("requests %d, last %v", len(reqs), last)
	}
}

func TestListUsersCallbackError(t *testing.T) {
	srv := pdtest.New(t, pdtest.ServerUsers49(), nil)
	c, _, _ := newTestClient(t, srv)
	stop := errors.New("disk full")
	err := c.ListUsers(context.Background(), ListFilter{}, 10, func() error { return nil },
		func([]User) error { return stop })
	if err != stop || len(srv.Requests()) != 1 {
		t.Fatalf("err %v, requests %d", err, len(srv.Requests()))
	}
}

func TestListUsersFilters(t *testing.T) {
	srv := pdtest.New(t, pdtest.ServerUsers49(), pdtest.Teams())
	c, _, _ := newTestClient(t, srv)
	var p pageLog
	if err := p.list(t, c, ListFilter{Query: "User 1", TeamID: "PTEAM01"}, 100); err != nil {
		t.Fatal(err)
	}
	q := srv.Requests()[0].Query
	if q.Get("query") != "User 1" || q.Get("team_ids[]") != "PTEAM01" {
		t.Errorf("query = %v", q)
	}
	if n := len(p.ids()); n != 7 { // users 13–19 are on PTEAM01 and match "User 1"
		t.Errorf("users = %d, want 7", n)
	}
}

func TestGetUser(t *testing.T) {
	srv := pdtest.New(t, []map[string]any{pdtest.ServerUserFull()}, nil)
	c, _, _ := newTestClient(t, srv)
	u, err := c.GetUser(context.Background(), "PFULL01")
	if err != nil {
		t.Fatal(err)
	}
	if u["billed"] != true || u["locale"] != "en-US" || fmt.Sprint(u["billing_ref"]) != "123456789012345678" {
		t.Errorf("fields: billed=%v locale=%v billing_ref=%v", u["billed"], u["locale"], u["billing_ref"])
	}
	if got := srv.Requests()[0].Query["include[]"]; len(got) != 3 {
		t.Errorf("includes = %v", got)
	}
}

func TestGetUserInvalidIDsMakeNoRequest(t *testing.T) {
	srv := pdtest.New(t, nil, nil)
	c, _, _ := newTestClient(t, srv)
	for _, id := range []string{"bad id!", "..", ".", "", "PA/../x", "P\x00A"} {
		if _, err := c.GetUser(context.Background(), id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("%q: err = %v", id, err)
		}
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
}

func TestGetUserMissingUserObject(t *testing.T) {
	srv := pdtest.New(t, nil, nil)
	srv.Script("/users/", pdtest.Response{Status: 200, Body: `{"users":[]}`,
		Header: map[string][]string{"X-Request-Id": {"rid-9"}}})
	c, _, _ := newTestClient(t, srv)
	_, err := c.GetUser(context.Background(), "PA")
	want := `bad response from PagerDuty (HTTP 200, request id rid-9): no "user" object`
	if !errors.Is(err, ErrDecode) || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
}

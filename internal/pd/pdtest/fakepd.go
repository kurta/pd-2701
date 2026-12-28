// Package pdtest provides a fake PagerDuty API server, a fake clock, and
// hand-written fixtures for tests. It speaks only HTTP and does not import
// the pd package, so both internal/pd and cmd/pdab tests can use it.
package pdtest

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

//go:embed testdata/*.json
var fixtures embed.FS

type respKind int

const (
	kindNormal respKind = iota
	kindPass
	kindRepeat
)

// Response is a forced answer for Script. A Delay longer than the client's
// timeout causes a network timeout.
type Response struct {
	Status int
	Header http.Header
	Body   string
	Delay  time.Duration
	kind   respKind
}

// Pass uses one script slot with the server's normal behavior.
var Pass = Response{kind: kindPass}

// Repeat returns r marked to answer every later matching request once it is
// reached.
func Repeat(r Response) Response {
	r.kind = kindRepeat
	return r
}

// Request is one logged request.
type Request struct {
	Method string
	Path   string
	Query  url.Values
	Header http.Header
}

type script struct {
	prefix string
	queue  []Response
}

// Server is a fake PD API. Paths are parsed by hand, so /users/ with an empty
// ID is handled explicitly (it returns the list, as the live API does).
type Server struct {
	srv *httptest.Server

	mu      sync.Mutex
	users   []map[string]any
	teams   []map[string]any
	scripts []*script
	reqs    []Request
	count   int
	closed  bool
}

// New starts a fake server holding users and teams. It is closed by
// t.Cleanup.
func New(t testing.TB, users, teams []map[string]any) *Server {
	s := &Server{users: users, teams: teams}
	s.srv = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.Close)
	return s
}

// URL returns the server's base URL.
func (s *Server) URL() string { return s.srv.URL }

// Close stops the server. It is safe to call more than once.
func (s *Server) Close() {
	s.mu.Lock()
	done := s.closed
	s.closed = true
	s.mu.Unlock()
	if !done {
		s.srv.Close()
	}
}

// SetUsers replaces the user set, to test offset drift between pages.
func (s *Server) SetUsers(users []map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users = users
}

// Script queues forced responses for requests whose path starts with
// pathPrefix. Once the queue is used up, normal behavior resumes.
func (s *Server) Script(pathPrefix string, rs ...Response) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scripts = append(s.scripts, &script{prefix: pathPrefix, queue: rs})
}

// Requests returns every request received so far.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.reqs...)
}

// nextScripted returns the forced response for path, if any.
func (s *Server) nextScripted(path string) (Response, bool) {
	for _, sc := range s.scripts {
		if !strings.HasPrefix(path, sc.prefix) || len(sc.queue) == 0 {
			continue
		}
		r := sc.queue[0]
		if r.kind != kindRepeat {
			sc.queue = sc.queue[1:]
		}
		if r.kind == kindPass {
			return Response{}, false
		}
		return r, true
	}
	return Response{}, false
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.count++
	n := s.count
	s.reqs = append(s.reqs, Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Header: r.Header.Clone()})
	forced, ok := s.nextScripted(r.URL.Path)
	users, teams := s.users, s.teams
	s.mu.Unlock()

	if ok {
		if forced.Delay > 0 {
			select {
			case <-time.After(forced.Delay):
			case <-r.Context().Done():
				return
			}
		}
		for k, vs := range forced.Header {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		status := forced.Status
		if status == 0 {
			status = http.StatusOK
		}
		w.WriteHeader(status)
		fmt.Fprint(w, forced.Body)
		return
	}

	w.Header().Set("X-Request-Id", "fake-"+strconv.Itoa(n))
	w.Header().Set("Content-Type", "application/json")
	q := r.URL.Query()
	path := r.URL.Path
	switch {
	case path == "/users" || path == "/users/":
		s.listUsers(w, q, users)
	case strings.HasPrefix(path, "/users/"):
		id := strings.TrimPrefix(path, "/users/")
		for _, u := range users {
			if u["id"] == id {
				writeJSON(w, 200, map[string]any{"user": serveUser(u, q["include[]"])})
				return
			}
		}
		writeError(w, 404, "Not Found", 2100)
	case strings.HasPrefix(path, "/teams/"):
		id := strings.TrimPrefix(path, "/teams/")
		for _, t := range teams {
			if t["id"] == id {
				writeJSON(w, 200, map[string]any{"team": t})
				return
			}
		}
		writeError(w, 404, "Team Not Found", 6001)
	default:
		writeError(w, 404, "Not Found", 2100)
	}
}

func (s *Server) listUsers(w http.ResponseWriter, q url.Values, users []map[string]any) {
	limit, offset := 25, 0
	if v, err := strconv.Atoi(q.Get("limit")); err == nil {
		limit = v
	}
	if v, err := strconv.Atoi(q.Get("offset")); err == nil {
		offset = v
	}
	if offset+limit > 10000 {
		writeError(w, 400, "Invalid Input Provided", 2001)
		return
	}
	var match []map[string]any
	query := strings.ToLower(q.Get("query"))
	teamIDs := q["team_ids[]"]
	for _, u := range users {
		if query != "" && !strings.Contains(strings.ToLower(fmt.Sprint(u["name"])), query) {
			continue
		}
		if len(teamIDs) > 0 && !onTeam(u, teamIDs) {
			continue
		}
		match = append(match, u)
	}
	page := []map[string]any{}
	for i := offset; i < len(match) && i < offset+limit; i++ {
		page = append(page, serveUser(match[i], q["include[]"]))
	}
	body := map[string]any{
		"users":  page,
		"limit":  limit,
		"offset": offset,
		"more":   offset+len(page) < len(match),
		"total":  nil,
	}
	if q.Get("total") == "true" {
		body["total"] = len(match)
	}
	writeJSON(w, 200, body)
}

func onTeam(u map[string]any, ids []string) bool {
	teams, _ := u["teams"].([]any)
	for _, t := range teams {
		tm, _ := t.(map[string]any)
		for _, id := range ids {
			if tm["id"] == id {
				return true
			}
		}
	}
	return false
}

// serveUser returns a copy of u shaped as PD would send it for the given
// includes: full entries for each included field, *_reference stubs
// otherwise, and no calendar URLs unless asked for or the user owns the key.
func serveUser(u map[string]any, includes []string) map[string]any {
	out := deepCopy(u)
	inc := map[string]bool{}
	for _, i := range includes {
		inc[i] = true
	}
	owner, _ := out["_owner"].(bool)
	delete(out, "_owner")
	if !inc["calendar_urls"] && !owner {
		delete(out, "http_cal_url")
		delete(out, "web_cal_url")
	}
	for _, field := range []string{"contact_methods", "teams", "notification_rules"} {
		list, ok := out[field].([]any)
		if !ok || inc[field] {
			continue
		}
		stubs := make([]any, 0, len(list))
		for _, e := range list {
			m, _ := e.(map[string]any)
			stub := map[string]any{"type": fmt.Sprint(m["type"]) + "_reference"}
			for _, k := range []string{"id", "summary", "self"} {
				if v, ok := m[k]; ok {
					stub[k] = v
				}
			}
			stubs = append(stubs, stub)
		}
		out[field] = stubs
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string, code int) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"message": msg, "code": code}})
}

// decodeJSON decodes with UseNumber so large integers keep every digit.
func decodeJSON(b []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return d.Decode(out)
}

func deepCopy(m map[string]any) map[string]any {
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	var out map[string]any
	if err := decodeJSON(b, &out); err != nil {
		panic(err)
	}
	return out
}

// load reads one fixture file. Records keep their "_owner" flag, which only
// the server uses.
func load(name string, out any) {
	b, err := fixtures.ReadFile("testdata/" + name)
	if err != nil {
		panic(err)
	}
	if err := decodeJSON(b, out); err != nil {
		panic(fmt.Sprintf("pdtest: %s: %v", name, err))
	}
}

// ServerUsers49 returns the 49 list fixtures in the form New expects.
func ServerUsers49() []map[string]any {
	var u []map[string]any
	load("users_49.json", &u)
	return u
}

// ServerUserFull and ServerUserOwner return single-user fixtures for New.
// ServerUserOwner keeps its "_owner" flag, so the server returns its
// calendar URLs as PD does for the key's own user.
func ServerUserFull() map[string]any { var u map[string]any; load("user_full.json", &u); return u }

// ServerUserOwner: see ServerUserFull.
func ServerUserOwner() map[string]any { var u map[string]any; load("user_owner.json", &u); return u }

// Teams returns the team fixtures.
func Teams() []map[string]any { var t []map[string]any; load("teams.json", &t); return t }

// Users49 returns the 49 list fixtures as a client would receive them, with
// "_owner" removed. Each call returns a fresh copy.
func Users49() []map[string]any {
	u := ServerUsers49()
	for _, m := range u {
		delete(m, "_owner")
	}
	return u
}

// UserFull returns the full single-user fixture, as a client would receive it.
func UserFull() map[string]any { u := ServerUserFull(); delete(u, "_owner"); return u }

// UserOwner returns the owner fixture with its top-level calendar URLs, as
// PD returns them unasked for the key's own user. "_owner" is removed.
func UserOwner() map[string]any { u := ServerUserOwner(); delete(u, "_owner"); return u }

// ToUsers converts fixture maps to typed values (such as []pd.User) by JSON
// marshal, then unmarshal.
func ToUsers(ms []map[string]any, out any) error {
	b, err := json.Marshal(ms)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

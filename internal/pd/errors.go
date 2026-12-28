package pd

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Kind classifies an APIError.
type Kind int

// The kinds of APIError. Each has a sentinel below for use with errors.Is.
const (
	KindUnknown Kind = iota
	KindAuth
	KindForbidden
	KindNotFound
	KindRetriesExhausted
	KindCircuitOpen
	KindUnexpectedStatus
	KindDecode
)

// APIError describes a failed request. Its Error text is the "<cause>" text
// defined in the design's "Messages on STDERR" section. It never contains the
// API key or any request header.
type APIError struct {
	Kind      Kind
	Method    string
	Path      string // without the query string
	Status    int    // HTTP status of the last response; 0 if none arrived
	PDCode    int    // PD error code from the body, if any
	PDMessage string // PD error message from the body, if any
	RequestID string // x-request-id of the last response, if any
	Attempts  int
	Waited    time.Duration // total time slept between attempts
	Snippet   string        // up to 200 bytes of a non-PD body
	NetErr    error         // the network error of the last attempt, if any
	Detail    string        // for KindDecode
	Cause     error         // for KindCircuitOpen: the error that tripped the breaker
}

// Sentinels. Each is an *APIError with only Kind set; errors.Is matches any
// *APIError of the same Kind.
var (
	ErrAuth             = &APIError{Kind: KindAuth}
	ErrForbidden        = &APIError{Kind: KindForbidden}
	ErrNotFound         = &APIError{Kind: KindNotFound}
	ErrRetriesExhausted = &APIError{Kind: KindRetriesExhausted}
	ErrCircuitOpen      = &APIError{Kind: KindCircuitOpen}
	ErrUnexpectedStatus = &APIError{Kind: KindUnexpectedStatus}
	ErrDecode           = &APIError{Kind: KindDecode}
)

// Is reports whether target is an *APIError of the same Kind.
func (e *APIError) Is(target error) bool {
	t, ok := target.(*APIError)
	return ok && t.Kind == e.Kind
}

// Unwrap returns the tripping error for KindCircuitOpen, so that
// errors.Is(err, ErrRetriesExhausted) is also true for an open circuit.
func (e *APIError) Unwrap() error { return e.Cause }

// meta returns ", PD code <c>" and ", request id <rid>" for the parts present.
func (e *APIError) meta() string {
	var b strings.Builder
	if e.PDCode != 0 {
		fmt.Fprintf(&b, ", PD code %d", e.PDCode)
	}
	if e.RequestID != "" {
		fmt.Fprintf(&b, ", request id %s", e.RequestID)
	}
	return b.String()
}

func (e *APIError) Error() string {
	switch e.Kind {
	case KindAuth:
		return fmt.Sprintf("API key rejected (HTTP %d%s); check PAGERDUTY_API_TOKEN", e.Status, e.meta())
	case KindForbidden:
		return fmt.Sprintf("API key lacks permission (HTTP %d%s)", e.Status, e.meta())
	case KindNotFound:
		return fmt.Sprintf("not found (HTTP %d%s)", e.Status, e.meta())
	case KindRetriesExhausted:
		return fmt.Sprintf("gave up after %d attempts in %s; last: %s",
			e.Attempts, e.Waited.Round(time.Second), e.lastOutcome())
	case KindCircuitOpen:
		cause := "unknown error"
		if e.Cause != nil {
			cause = e.Cause.Error()
		}
		return fmt.Sprintf("not sent: an earlier request gave up (%s)", cause)
	case KindUnexpectedStatus:
		s := fmt.Sprintf("unexpected response (HTTP %d%s)", e.Status, e.meta())
		text := e.PDMessage
		if text == "" {
			text = e.Snippet
		}
		if text = cleanText(text); text != "" {
			s += ": " + text
		}
		return s
	case KindDecode:
		return fmt.Sprintf("bad response from PagerDuty (HTTP %d%s): %s", e.Status, e.meta(), cleanText(e.Detail))
	}
	return "unknown PagerDuty error"
}

// lastOutcome describes the final attempt of an exhausted request.
func (e *APIError) lastOutcome() string {
	switch {
	case e.NetErr != nil:
		return "network error: " + cleanText(e.NetErr.Error())
	case e.Status == 429:
		return fmt.Sprintf("rate limited (HTTP 429%s)", e.meta())
	default:
		return fmt.Sprintf("server error (HTTP %d%s)", e.Status, e.meta())
	}
}

// cleanText replaces every control character with a space, so that text taken
// from a response body can't break a terminal line.
func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// ErrInvalidID is returned, wrapped with the ID, when an ID contains a
// character outside [A-Za-z0-9]. No request is made.
var ErrInvalidID = errors.New("invalid ID")

func invalidID(id string) error { return fmt.Errorf("%w %q", ErrInvalidID, id) }

// ErrPagingCap means the listing reached PD's 10,000-record offset limit.
var ErrPagingCap = errors.New("truncated at 10,000 users; narrow with --query or --team-id")

// ErrPagingStalled is matched by *PagingStalledError.
var ErrPagingStalled = errors.New("paging stalled")

// PagingStalledError means PD said more=true but sent an empty page.
type PagingStalledError struct{ Offset int }

func (e *PagingStalledError) Error() string {
	return fmt.Sprintf("PagerDuty reported more users but sent an empty page at offset %d", e.Offset)
}

// Is matches ErrPagingStalled.
func (e *PagingStalledError) Is(target error) bool { return target == ErrPagingStalled }

// ErrTeamNotFound is matched by *TeamNotFoundError.
var ErrTeamNotFound = errors.New("team not found")

// TeamNotFoundError is returned by GetTeam for a 404.
type TeamNotFoundError struct {
	ID  string
	API *APIError
}

func (e *TeamNotFoundError) Error() string {
	return fmt.Sprintf("team not found: %s (HTTP %d%s)", e.ID, e.API.Status, e.API.meta())
}

// Is matches ErrTeamNotFound.
func (e *TeamNotFoundError) Is(target error) bool { return target == ErrTeamNotFound }

// Unwrap returns the underlying 404, so errors.Is(err, ErrNotFound) holds.
func (e *TeamNotFoundError) Unwrap() error { return e.API }
